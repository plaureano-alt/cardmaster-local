// Package ws implements the minimal RFC 6455 WebSocket support required by
// docs/protocol-v0.md section 1: a server-side upgrade handshake, reading
// masked client frames (text, binary, close, ping with automatic pong, pong
// and FIN-fragmented continuation frames) and writing unmasked server frames.
//
// It is deliberately small and depends only on the Go standard library.
package ws

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// GUID is the RFC 6455 handshake GUID appended to the client key before the
// SHA-1 digest that becomes Sec-WebSocket-Accept.
const GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// Frame opcodes used by protocol v0.
const (
	OpContinuation = 0x0
	OpText         = 0x1
	OpBinary       = 0x2
	OpClose        = 0x8
	OpPing         = 0x9
	OpPong         = 0xa
)

// MaxFramePayload is the largest payload accepted in a single frame (1 MiB).
const MaxFramePayload = 1 << 20

// WriteTimeout bounds each frame write, including a stalled peer's flush.
// On any transport write failure the stream is closed: a partially written
// WebSocket frame cannot safely be retried. Clients may reconnect/resume.
const WriteTimeout = 2 * time.Second

// ErrClosed is returned by writes on an already closed connection.
var ErrClosed = errors.New("ws: connection closed")

// AcceptKey computes the Sec-WebSocket-Accept value for a Sec-WebSocket-Key.
func AcceptKey(key string) string {
	sum := sha1.Sum([]byte(key + GUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// Conn is a server-side WebSocket connection. One goroutine may call
// ReadMessage while another calls the Write* methods.
type Conn struct {
	nc        net.Conn
	br        *bufio.Reader
	bw        *bufio.Writer
	mu        sync.Mutex // guards writes and the closed flag
	closed    bool
	closeOnce sync.Once
	pongMu    sync.RWMutex // independent of potentially blocked socket writes
	lastPong  time.Time
}

// Upgrade validates a WebSocket handshake request and, on success, replies with
// 101 Switching Protocols and returns the connection to speak WebSocket on.
// On rejection an HTTP error status has already been written and a non-nil
// error is returned.
func Upgrade(w http.ResponseWriter, r *http.Request) (*Conn, error) {
	if r.Method != http.MethodGet {
		return nil, reject(w, http.StatusMethodNotAllowed, "websocket upgrade requires GET")
	}
	if !hasToken(r.Header.Get("Connection"), "upgrade") {
		return nil, reject(w, http.StatusBadRequest, "missing Connection: upgrade")
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return nil, reject(w, http.StatusBadRequest, "missing Upgrade: websocket")
	}
	if strings.TrimSpace(r.Header.Get("Sec-WebSocket-Version")) != "13" {
		return nil, reject(w, http.StatusBadRequest, "Sec-WebSocket-Version must be 13")
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		return nil, reject(w, http.StatusBadRequest, "missing Sec-WebSocket-Key")
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, errors.New("ws: response writer does not support hijacking")
	}
	nc, rw, err := hj.Hijack()
	if err != nil {
		return nil, fmt.Errorf("ws: hijack: %w", err)
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + AcceptKey(key) + "\r\n\r\n"
	if _, err = io.WriteString(rw, resp); err != nil {
		nc.Close()
		return nil, fmt.Errorf("ws: handshake write: %w", err)
	}
	if err = rw.Flush(); err != nil {
		nc.Close()
		return nil, fmt.Errorf("ws: handshake flush: %w", err)
	}
	return &Conn{nc: nc, br: rw.Reader, bw: rw.Writer, lastPong: time.Now()}, nil
}

// reject writes an HTTP error for a malformed handshake.
func reject(w http.ResponseWriter, status int, msg string) error {
	http.Error(w, msg, status)
	return errors.New(msg)
}

// hasToken reports whether the comma-separated header value contains token.
func hasToken(value, token string) bool {
	for _, part := range strings.Split(value, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
	}
	return false
}

// ReadMessage returns the next data message from the client: its opcode
// (OpText or OpBinary) and the reassembled payload. Control frames are handled
// transparently: a ping is answered with a pong, a pong updates LastPong, and a
// close frame is echoed back before the TCP connection is closed, in which
// case ReadMessage returns (OpClose, payload, nil).
func (c *Conn) ReadMessage() (int, []byte, error) {
	var (
		buf    []byte
		msgOp  int
		inFrag bool
	)
	for {
		fin, opcode, payload, err := readFrame(c.br, true)
		if err != nil {
			return 0, nil, err
		}
		switch opcode {
		case OpText, OpBinary:
			if inFrag {
				return 0, nil, errors.New("ws: data frame inside fragmented message")
			}
			if fin {
				return opcode, payload, nil
			}
			inFrag, msgOp, buf = true, opcode, append(buf, payload...)
		case OpContinuation:
			if !inFrag {
				return 0, nil, errors.New("ws: unexpected continuation frame")
			}
			buf = append(buf, payload...)
			if fin {
				op, data := msgOp, buf
				inFrag, msgOp, buf = false, 0, nil
				return op, data, nil
			}
		case OpPing:
			if err := c.writeFrame(true, OpPong, payload); err != nil {
				return 0, nil, err
			}
		case OpPong:
			c.pongMu.Lock()
			c.lastPong = time.Now()
			c.pongMu.Unlock()
		case OpClose:
			echo := make([]byte, 0, 2)
			if len(payload) >= 2 {
				echo = append(echo, payload[:2]...)
			}
			_ = c.writeFrame(true, OpClose, echo)
			_ = c.Close()
			return OpClose, payload, nil
		default:
			return 0, nil, fmt.Errorf("ws: unknown opcode 0x%x", opcode)
		}
	}
}

// LastPong returns the last received pong time, initially the upgrade time.
func (c *Conn) LastPong() time.Time {
	c.pongMu.RLock()
	defer c.pongMu.RUnlock()
	return c.lastPong
}

// WritePing sends an empty WebSocket heartbeat control frame.
func (c *Conn) WritePing() error {
	return c.writeFrame(true, OpPing, nil)
}

// WriteText sends a single unmasked text frame.
func (c *Conn) WriteText(data []byte) error {
	return c.writeFrame(true, OpText, data)
}

// WriteBinary sends a single unmasked binary frame.
func (c *Conn) WriteBinary(data []byte) error {
	return c.writeFrame(true, OpBinary, data)
}

// WriteClose sends a close frame carrying code and then closes the TCP
// connection.
func (c *Conn) WriteClose(code uint16) error {
	payload := make([]byte, 2)
	binary.BigEndian.PutUint16(payload, code)
	err := c.writeFrame(true, OpClose, payload)
	closeErr := c.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// Close closes the underlying TCP connection. It is safe to call repeatedly.
func (c *Conn) Close() error {
	// Closing the socket first also unblocks a writer holding mu on a dead peer.
	var err error
	c.closeOnce.Do(func() { err = c.nc.Close() })
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	return err
}

// writeFrame serializes and flushes one unmasked server frame.
func (c *Conn) writeFrame(fin bool, opcode int, payload []byte) error {
	if len(payload) > MaxFramePayload {
		return fmt.Errorf("ws: frame payload %d bytes exceeds limit %d", len(payload), MaxFramePayload)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return ErrClosed
	}
	err := c.nc.SetWriteDeadline(time.Now().Add(WriteTimeout))
	if err == nil {
		_, err = c.bw.Write(encodeFrame(fin, opcode, payload, nil))
	}
	if err == nil {
		err = c.bw.Flush()
	}
	if err != nil {
		// mu is already held: do not recursively call Close. Closing the
		// transport also wakes ReadMessage so normal detach/resume applies.
		c.closed = true
		c.closeOnce.Do(func() { _ = c.nc.Close() })
	}
	return err
}
