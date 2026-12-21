package ws

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestUpgradeHandshakeOverTCP drives the handshake with raw bytes so the 101
// response can be asserted verbatim: the RFC 6455 section 1.3 key must come
// back as the canonical accept token, and the header matching must be
// case-insensitive with a Connection value that lists several tokens.
func TestUpgradeHandshakeOverTCP(t *testing.T) {
	upgraded := make(chan *Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			t.Errorf("Upgrade: %v", err)
			return
		}
		upgraded <- c
	}))
	defer srv.Close()

	nc, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer nc.Close()
	req := "GET /ws HTTP/1.1\r\n" +
		"Host: " + srv.Listener.Addr().String() + "\r\n" +
		"Upgrade: WebSocket\r\n" +
		"Connection: keep-alive, Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n" +
		"Sec-WebSocket-Version: 13\r\n\r\n"
	if _, err = io.WriteString(nc, req); err != nil {
		t.Fatalf("write request: %v", err)
	}

	br := bufio.NewReader(nc)
	line, err := br.ReadString('\n')
	if err != nil {
		t.Fatalf("read status line: %v", err)
	}
	if !strings.HasPrefix(line, "HTTP/1.1 101 ") {
		t.Fatalf("status line = %q, want 101 Switching Protocols", strings.TrimSpace(line))
	}
	headers := map[string]string{}
	for {
		kv, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("read headers: %v", err)
		}
		kv = strings.TrimRight(kv, "\r\n")
		if kv == "" {
			break
		}
		name, value, ok := strings.Cut(kv, ":")
		if !ok {
			t.Fatalf("malformed header line %q", kv)
		}
		headers[strings.ToLower(strings.TrimSpace(name))] = strings.TrimSpace(value)
	}
	if got := headers["sec-websocket-accept"]; got != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Errorf("Sec-WebSocket-Accept = %q, want the RFC 6455 vector", got)
	}
	if got := headers["upgrade"]; !strings.EqualFold(got, "websocket") {
		t.Errorf("Upgrade = %q, want websocket", got)
	}
	if got := headers["connection"]; !strings.EqualFold(got, "upgrade") {
		t.Errorf("Connection = %q, want Upgrade", got)
	}

	select {
	case c := <-upgraded:
		_ = c.Close()
	case <-time.After(5 * time.Second):
		t.Fatal("handler never upgraded")
	}
}

// TestUpgradeRejectsWrongMethodStatus checks that a non-GET request is refused
// with 405 rather than a generic bad-request error.
func TestUpgradeRejectsWrongMethodStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/ws", nil)
	r.Header.Set("Upgrade", "websocket")
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Sec-WebSocket-Version", "13")
	r.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	if _, err := Upgrade(rec, r); err == nil {
		t.Fatal("expected POST to be rejected")
	}
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}
}
