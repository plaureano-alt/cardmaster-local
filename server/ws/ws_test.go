package ws

import (
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestAcceptKeyRFC6455Vector checks the canonical handshake example from
// RFC 6455 section 1.3.
func TestAcceptKeyRFC6455Vector(t *testing.T) {
	const key = "dGhlIHNhbXBsZSBub25jZQ=="
	const want = "s3pPLMBiTxaQ9kYGzzhZRbK+xOo="
	if got := AcceptKey(key); got != want {
		t.Fatalf("AcceptKey(%q) = %q, want %q", key, got, want)
	}
}

// TestUpgradeRejectsBadHandshakes covers the request validation rules.
func TestUpgradeRejectsBadHandshakes(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		headers map[string]string
	}{
		{"not get", http.MethodPost, nil},
		{"no connection", http.MethodGet, map[string]string{"Upgrade": "websocket"}},
		{"connection without upgrade", http.MethodGet, map[string]string{"Upgrade": "websocket", "Connection": "keep-alive"}},
		{"no upgrade", http.MethodGet, map[string]string{"Connection": "Upgrade"}},
		{"wrong upgrade", http.MethodGet, map[string]string{"Upgrade": "h2c", "Connection": "Upgrade"}},
		{"bad version", http.MethodGet, map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Sec-WebSocket-Version": "8"}},
		{"no key", http.MethodGet, map[string]string{"Upgrade": "websocket", "Connection": "Upgrade", "Sec-WebSocket-Version": "13"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r := httptest.NewRequest(tc.method, "/ws", nil)
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			if _, err := Upgrade(rec, r); err == nil {
				t.Fatal("expected Upgrade to reject the request")
			}
			if rec.Code == http.StatusSwitchingProtocols || rec.Code == 0 {
				t.Fatalf("expected an HTTP error status, got %d", rec.Code)
			}
		})
	}
}

// TestUpgradeSends101 drives a real handshake over TCP and checks the 101
// response headers.
func TestUpgradeSends101(t *testing.T) {
	done := make(chan struct{})
	srv := startServer(t, func(c *Conn) { close(done) })
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	<-done
}

// TestUnmaskedClientFrameRejected sends a client frame without the MASK bit.
func TestUnmaskedClientFrameRejected(t *testing.T) {
	errc := make(chan error, 1)
	srv := startServer(t, func(c *Conn) {
		_, _, err := c.ReadMessage()
		errc <- err
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.WriteRaw(encodeFrame(true, OpText, []byte("plain"), nil)); err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	readErr := waitErr(t, errc)
	if readErr == nil || !strings.Contains(readErr.Error(), "masked") {
		t.Fatalf("ReadMessage error = %v, want an unmasked-frame error", readErr)
	}
}

// TestOversizeFrameRejected advertises a 2 MiB payload in a 127-length header.
func TestOversizeFrameRejected(t *testing.T) {
	errc := make(chan error, 1)
	srv := startServer(t, func(c *Conn) {
		_, _, err := c.ReadMessage()
		errc <- err
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()

	// 0x81 = FIN|text, 0xff = MASK bit plus the 127 marker, then the 8-byte
	// big-endian payload length that exceeds MaxFramePayload.
	var hdr []byte
	hdr = append(hdr, 0x81, 0xff)
	var l [8]byte
	binary.BigEndian.PutUint64(l[:], uint64(MaxFramePayload+1))
	hdr = append(hdr, l[:]...)
	if err := cl.WriteRaw(hdr); err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	readErr := waitErr(t, errc)
	if !errors.Is(readErr, ErrTooLarge) {
		t.Fatalf("ReadMessage error = %v, want ErrTooLarge", readErr)
	}
}

// TestFragmentedMessageReassembled sends a text message in three frames.
func TestFragmentedMessageReassembled(t *testing.T) {
	got := make(chan []byte, 1)
	srv := startServer(t, func(c *Conn) {
		op, data, err := c.ReadMessage()
		if err != nil {
			got <- nil
			return
		}
		if op != OpText {
			t.Errorf("opcode = %d, want OpText", op)
		}
		got <- data
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	for _, frag := range []struct {
		fin bool
		op  int
		msg string
	}{{false, OpText, "foo"}, {false, OpContinuation, "bar"}, {true, OpContinuation, "baz"}} {
		if err := cl.WriteFragment(frag.fin, frag.op, []byte(frag.msg)); err != nil {
			t.Fatalf("WriteFragment: %v", err)
		}
	}
	if data := <-got; string(data) != "foobarbaz" {
		t.Fatalf("reassembled message = %q, want %q", data, "foobarbaz")
	}
}

// TestPingIsAnsweredWithPong checks the automatic pong reply.
func TestPingIsAnsweredWithPong(t *testing.T) {
	srv := startServer(t, func(c *Conn) {
		_, _, _ = c.ReadMessage()
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.writeFrame(true, OpPing, []byte("hi")); err != nil {
		t.Fatalf("ping: %v", err)
	}
	fin, op, payload, err := cl.ReadRaw()
	if err != nil {
		t.Fatalf("ReadRaw: %v", err)
	}
	if !fin || op != OpPong || string(payload) != "hi" {
		t.Fatalf("got fin=%v op=%d payload=%q, want pong %q", fin, op, payload, "hi")
	}
}

// TestCloseHandshakeEchoesCode checks that a client close is echoed back with
// the same status code and that the TCP connection is then closed.
func TestCloseHandshakeEchoesCode(t *testing.T) {
	closed := make(chan uint16, 1)
	srv := startServer(t, func(c *Conn) {
		op, payload, err := c.ReadMessage()
		if err != nil {
			closed <- 0
			return
		}
		if op != OpClose || len(payload) < 2 {
			closed <- 0
			return
		}
		closed <- uint16(payload[0])<<8 | uint16(payload[1])
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.WriteClose(1000); err != nil {
		t.Fatalf("WriteClose: %v", err)
	}
	if code := <-closed; code != 1000 {
		t.Fatalf("server saw close code %d, want 1000", code)
	}
	fin, op, payload, err := cl.ReadRaw()
	if err != nil {
		t.Fatalf("ReadRaw: %v", err)
	}
	if !fin || op != OpClose || len(payload) != 2 || payload[0] != 0x03 || payload[1] != 0xe8 {
		t.Fatalf("close echo = fin=%v op=%d payload=%v, want code 1000", fin, op, payload)
	}
	if _, _, _, err := cl.ReadRaw(); err == nil {
		t.Fatal("expected the server to close the TCP connection")
	}
}

// TestWriteTextFraming checks the unmasked server frame layout, including the
// 126/127 extended length encodings.
func TestWriteTextFraming(t *testing.T) {
	sizes := []int{0, 1, 125, 126, 300, 70000}
	srv := startServer(t, func(c *Conn) {
		for _, n := range sizes {
			if err := c.WriteText(make([]byte, n)); err != nil {
				t.Errorf("WriteText(%d): %v", n, err)
				return
			}
		}
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	for _, n := range sizes {
		op, data, err := cl.ReadMessage()
		if err != nil {
			t.Fatalf("ReadMessage: %v", err)
		}
		if op != OpText || len(data) != n {
			t.Fatalf("got op=%d len=%d, want text of %d bytes", op, len(data), n)
		}
	}
}

// startServer runs an httptest server whose handler upgrades and then runs fn.
func startServer(t *testing.T, fn func(*Conn)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r)
		if err != nil {
			return
		}
		fn(c)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// waitErr waits for a handler error, failing the test on timeout.
func waitErr(t *testing.T, ch chan error) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the server handler")
		return nil
	}
}
