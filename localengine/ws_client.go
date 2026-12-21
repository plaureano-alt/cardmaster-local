package localengine

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

func upstreamBoard(ctx context.Context, rawURL, game string, roots *x509.CertPool) (protocol.Leaderboard, error) {
	var board protocol.Leaderboard
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") || u.Hostname() == "" || u.User != nil {
		return board, errors.New("invalid upstream URL")
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "wss" {
			port = "443"
		}
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return board, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if u.Scheme == "wss" {
		secure := tls.Client(conn, &tls.Config{ServerName: u.Hostname(), MinVersion: tls.VersionTLS12, RootCAs: roots})
		if err := secure.HandshakeContext(ctx); err != nil {
			return board, err
		}
		conn = secure
	}
	var keyBytes [16]byte
	if _, err = rand.Read(keyBytes[:]); err != nil {
		return board, err
	}
	key := base64.StdEncoding.EncodeToString(keyBytes[:])
	path := u.RequestURI()
	if path == "" {
		path = "/"
	}
	req := "GET " + path + " HTTP/1.1\r\nHost: " + u.Host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: " + key + "\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if _, err = io.WriteString(conn, req); err != nil {
		return board, err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet, URL: u})
	if err != nil {
		return board, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Sec-WebSocket-Accept") != ws.AcceptKey(key) || !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") {
		return board, errors.New("upstream handshake rejected")
	}
	message, err := protocol.Encode(protocol.ReqLeaderboard{Game: game, Anonymous: true})
	if err != nil {
		return board, err
	}
	if err = writeClientFrame(conn, ws.OpText, message); err != nil {
		return board, err
	}
	var fragmented []byte
	for {
		fin, op, payload, err := readServerFrame(reader)
		if err != nil {
			return board, err
		}
		if op == ws.OpPing {
			if err := writeClientFrame(conn, ws.OpPong, payload); err != nil {
				return board, err
			}
			continue
		}
		if op == ws.OpPong {
			continue
		}
		if op == ws.OpClose {
			return board, io.EOF
		}
		if op == ws.OpText || op == ws.OpContinuation {
			fragmented = append(fragmented, payload...)
			if len(fragmented) > ws.MaxFramePayload {
				return board, errors.New("upstream message too large")
			}
			if !fin {
				continue
			}
			var envelope protocol.Envelope
			if json.Unmarshal(fragmented, &envelope) == nil && envelope.T == protocol.TLeaderboard {
				if err := json.Unmarshal(fragmented, &board); err != nil || board.Game != game {
					return board, errors.New("invalid upstream board")
				}
				if len(board.Rows) > 10 {
					board.Rows = board.Rows[:10]
				}
				board.Me = ""
				board.Window = nil
				return board, nil
			}
			fragmented = nil
		}
	}
}

func writeClientFrame(w io.Writer, op byte, data []byte) error {
	if len(data) > ws.MaxFramePayload {
		return errors.New("message too large")
	}
	header := []byte{0x80 | op}
	switch {
	case len(data) < 126:
		header = append(header, 0x80|byte(len(data)))
	case len(data) <= 65535:
		header = append(header, 0x80|126, byte(len(data)>>8), byte(len(data)))
	default:
		header = append(header, 0x80|127)
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(data)))
		header = append(header, size[:]...)
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	header = append(header, mask[:]...)
	frame := make([]byte, len(header)+len(data))
	copy(frame, header)
	for i := range data {
		frame[len(header)+i] = data[i] ^ mask[i%4]
	}
	for len(frame) > 0 {
		n, err := w.Write(frame)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		frame = frame[n:]
	}
	return nil
}

func readServerFrame(r io.Reader) (bool, byte, []byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return false, 0, nil, err
	}
	if header[0]&0x70 != 0 || header[1]&0x80 != 0 {
		return false, 0, nil, errors.New("invalid frame")
	}
	n := uint64(header[1] & 127)
	if n == 126 {
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return false, 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	} else if n == 127 {
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return false, 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if n > ws.MaxFramePayload {
		return false, 0, nil, fmt.Errorf("frame too large")
	}
	payload := make([]byte, int(n))
	_, err := io.ReadFull(r, payload)
	return header[0]&0x80 != 0, header[0] & 0x0f, payload, err
}

type topCall struct {
	done  chan struct{}
	board protocol.Leaderboard
	err   error
}

func (s *Server) startTopRefresh(game string) *topCall {
	s.topMu.Lock()
	defer s.topMu.Unlock()
	if call := s.topFlights[game]; call != nil {
		return call
	}
	if s.topFlights == nil {
		s.topFlights = map[string]*topCall{}
	}
	call := &topCall{done: make(chan struct{})}
	s.topFlights[game] = call
	if !s.launch(func() {
		board, err := s.refreshTop(game)
		s.topMu.Lock()
		call.board, call.err = board, err
		delete(s.topFlights, game)
		close(call.done)
		s.topMu.Unlock()
	}) {
		call.err = context.Canceled
		delete(s.topFlights, game)
		close(call.done)
	}
	return call
}

func (s *Server) refreshTop(game string) (protocol.Leaderboard, error) {
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
	defer cancel()
	board, err := upstreamBoard(ctx, s.cfg.UpstreamWS, game, nil)
	if err != nil {
		return board, err
	}
	board.CachedAt = time.Now().UTC().Format(time.RFC3339)
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if s.ctx.Err() != nil {
		return board, s.ctx.Err()
	}
	next := s.cache
	next.Top10 = make(map[string]protocol.Leaderboard, len(s.cache.Top10)+1)
	for k, v := range s.cache.Top10 {
		next.Top10[k] = v
	}
	next.Top10[game] = board
	cacheFilesMu.Lock()
	unlock, lockErr := acquireCacheLock(s.cfg.CacheDir)
	if lockErr == nil {
		disk, exists, readErr := readCacheFile(s.cfg.CacheDir)
		if readErr == nil {
			if !exists {
				disk = s.cache
			} else {
				next.HomeEN, next.HomePT = disk.HomeEN, disk.HomePT
				next.AssetMap, next.CachedAt = disk.AssetMap, disk.CachedAt
				for key, value := range disk.Top10 {
					if _, found := next.Top10[key]; !found {
						next.Top10[key] = value
					}
				}
			}
			previous := disk.Top10
			disk.Top10 = make(map[string]protocol.Leaderboard, len(previous)+1)
			for key, value := range previous {
				disk.Top10[key] = value
			}
			disk.Top10[game] = board
			if raw, err := json.Marshal(disk); err == nil && s.ctx.Err() == nil {
				_ = atomicWriteLocked(filepath.Join(s.cfg.CacheDir, "cache.json"), raw)
			}
		}
		unlock()
	}
	cacheFilesMu.Unlock()
	s.cache = next
	return board, nil
}
