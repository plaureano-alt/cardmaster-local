package ws

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// Client is a minimal WebSocket client used by this package's tests. It speaks
// the client side of the protocol: an unmasked server read direction and a
// masked client write direction. It is not intended for production use.
type Client struct {
	nc net.Conn
	br *bufio.Reader
}

// Dial performs the client handshake over plain TCP and returns a client that
// sends masked frames, as RFC 6455 requires of clients. Only ws:// URLs are
// supported.
func Dial(rawURL string) (*Client, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("ws: parse url: %w", err)
	}
	// httptest servers hand out http:// URLs, so accept both spellings.
	switch u.Scheme {
	case "ws", "http":
	case "wss", "https":
		return nil, errors.New("ws: TLS connections are not supported")
	default:
		return nil, fmt.Errorf("ws: unsupported scheme %q", u.Scheme)
	}
	host := u.Host
	if !strings.Contains(host, ":") {
		host += ":80"
	}
	nc, err := net.Dial("tcp", host)
	if err != nil {
		return nil, fmt.Errorf("ws: dial: %w", err)
	}

	key, err := newKey()
	if err != nil {
		nc.Close()
		return nil, err
	}
	path := u.RequestURI()
	req := "GET " + path + " HTTP/1.1\r\n" +
		"Host: " + u.Host + "\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err = io.WriteString(nc, req); err != nil {
		nc.Close()
		return nil, fmt.Errorf("ws: handshake write: %w", err)
	}

	br := bufio.NewReader(nc)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet, URL: u})
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("ws: handshake response: %w", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		nc.Close()
		return nil, fmt.Errorf("ws: handshake status %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Sec-WebSocket-Accept"); got != AcceptKey(key) {
		nc.Close()
		return nil, errors.New("ws: bad Sec-WebSocket-Accept")
	}
	return &Client{nc: nc, br: br}, nil
}

// newKey returns a random base64-encoded 16-byte Sec-WebSocket-Key.
func newKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("ws: key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(b[:]), nil
}

// WriteText sends a masked text frame.
func (c *Client) WriteText(data []byte) error { return c.writeFrame(true, OpText, data) }

// WriteBinary sends a masked binary frame.
func (c *Client) WriteBinary(data []byte) error { return c.writeFrame(true, OpBinary, data) }

// WriteClose sends a masked close frame carrying code.
func (c *Client) WriteClose(code uint16) error {
	return c.writeFrame(true, OpClose, []byte{byte(code >> 8), byte(code)})
}

// WriteFragment sends one raw frame, letting tests exercise continuation
// frames and other hand-crafted sequences.
func (c *Client) WriteFragment(fin bool, opcode int, data []byte) error {
	return c.writeFrame(fin, opcode, data)
}

// WriteRaw sends bytes verbatim on the socket, for tests that need frames the
// codec would refuse to build (for example an unmasked client frame).
func (c *Client) WriteRaw(b []byte) error {
	_, err := c.nc.Write(b)
	return err
}

// ReadMessage returns the next message from the server, reassembling
// FIN-fragmented messages and answering server pings with masked pongs.
func (c *Client) ReadMessage() (int, []byte, error) {
	var (
		buf    []byte
		msgOp  int
		inFrag bool
	)
	for {
		fin, opcode, payload, err := readFrame(c.br, false)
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
			// Ignore.
		case OpClose:
			return OpClose, payload, nil
		default:
			return 0, nil, fmt.Errorf("ws: unknown opcode 0x%x", opcode)
		}
	}
}

// ReadRaw reads one frame header and payload verbatim, without any protocol
// handling, for tests that assert on exact server frames.
func (c *Client) ReadRaw() (fin bool, opcode int, payload []byte, err error) {
	return readFrame(c.br, false)
}

// Close closes the client TCP connection.
func (c *Client) Close() error { return c.nc.Close() }

// writeFrame sends one masked client frame.
func (c *Client) writeFrame(fin bool, opcode int, payload []byte) error {
	if len(payload) > MaxFramePayload {
		return fmt.Errorf("ws: frame payload %d bytes exceeds limit %d", len(payload), MaxFramePayload)
	}
	key := make([]byte, 4)
	if _, err := rand.Read(key); err != nil {
		return fmt.Errorf("ws: mask key: %w", err)
	}
	_, err := c.nc.Write(encodeFrame(fin, opcode, payload, key))
	return err
}
