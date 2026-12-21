package ws

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestEndToEndEcho is the full in-process round trip: an httptest server that
// upgrades, a client that dials, three text messages (one of them 300 bytes,
// so it uses the 16-bit length field) and a close handshake.
func TestEndToEndEcho(t *testing.T) {
	handled := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			handled <- struct{}{}
			return
		}
		defer func() { _ = c.Close() }()
		for {
			op, data, err := c.ReadMessage()
			if err != nil {
				handled <- struct{}{}
				return
			}
			switch op {
			case OpClose:
				handled <- struct{}{}
				return
			case OpText:
				if err := c.WriteText([]byte("echo:" + string(data))); err != nil {
					handled <- struct{}{}
					return
				}
			default:
				handled <- struct{}{}
				return
			}
		}
	}))
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	messages := []string{"hello", strings.Repeat("x", 300), "bye"}
	for _, msg := range messages {
		if err := cl.WriteText([]byte(msg)); err != nil {
			t.Fatalf("WriteText: %v", err)
		}
		op, data, err := cl.ReadMessage()
		if err != nil {
			t.Fatalf("ReadMessage: %v", err)
		}
		if op != OpText {
			t.Fatalf("opcode = %d, want OpText", op)
		}
		if want := "echo:" + msg; string(data) != want {
			t.Fatalf("echo = %q, want %q", data, want)
		}
	}

	if err := cl.WriteClose(1000); err != nil {
		t.Fatalf("WriteClose: %v", err)
	}
	op, payload, err := cl.ReadMessage()
	if err != nil {
		t.Fatalf("reading close: %v", err)
	}
	if op != OpClose || len(payload) != 2 || payload[0] != 0x03 || payload[1] != 0xe8 {
		t.Fatalf("close = op %d payload %v, want code 1000", op, payload)
	}
	select {
	case <-handled:
	case <-time.After(5 * time.Second):
		t.Fatal("server handler never finished")
	}
	if _, _, err := cl.ReadMessage(); err == nil {
		t.Fatal("expected the connection to be closed after the close handshake")
	}
}
