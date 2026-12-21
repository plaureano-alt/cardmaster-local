package ws

import (
	"strings"
	"testing"
	"time"
)

// TestServerPingAndPongTimestamp verifies control frames stay transparent.
func TestServerPingAndPongTimestamp(t *testing.T) {
	result := make(chan error, 1)
	srv := startServer(t, func(c *Conn) {
		initial := c.LastPong()
		if initial.IsZero() || time.Since(initial) > time.Second {
			t.Error("LastPong must start at connect time")
		}
		if err := c.WritePing(); err != nil {
			result <- err
			return
		}
		op, data, err := c.ReadMessage()
		if err == nil && (op != OpText || string(data) != "after pong" || !c.LastPong().After(initial)) {
			t.Errorf("pong not tracked transparently: op=%d data=%q last=%v initial=%v", op, data, c.LastPong(), initial)
		}
		result <- err
	})
	defer srv.Close()
	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	fin, op, payload, err := cl.ReadRaw()
	if err != nil || !fin || op != OpPing || len(payload) != 0 {
		t.Fatalf("server ping: fin=%v op=%d data=%q err=%v", fin, op, payload, err)
	}
	if err := cl.WriteFragment(true, OpPong, payload); err != nil {
		t.Fatal(err)
	}
	if err := cl.WriteText([]byte("after pong")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not consume pong and following text")
	}
}

// TestBinaryMessageRoundTrip covers the OpBinary read path and a payload that
// needs the 16-bit extended length field on the way back.
func TestBinaryMessageRoundTrip(t *testing.T) {
	payload := []byte(strings.Repeat("z", 300))
	srv := startServer(t, func(c *Conn) {
		op, data, err := c.ReadMessage()
		if err != nil {
			t.Errorf("ReadMessage: %v", err)
			return
		}
		if op != OpBinary {
			t.Errorf("opcode = %d, want OpBinary", op)
		}
		if err := c.WriteBinary(data); err != nil {
			t.Errorf("WriteBinary: %v", err)
		}
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.WriteBinary(payload); err != nil {
		t.Fatalf("WriteBinary: %v", err)
	}
	op, data, err := cl.ReadMessage()
	if err != nil {
		t.Fatalf("client ReadMessage: %v", err)
	}
	if op != OpBinary || string(data) != string(payload) {
		t.Fatalf("got op=%d len=%d, want binary echo of %d bytes", op, len(data), len(payload))
	}
}

// TestServerWriteClose checks that WriteClose sends an unmasked close frame
// carrying the status code and then tears down the TCP connection.
func TestServerWriteClose(t *testing.T) {
	srv := startServer(t, func(c *Conn) {
		if err := c.WriteClose(1001); err != nil {
			t.Errorf("WriteClose: %v", err)
		}
		if err := c.WriteText([]byte("late")); err == nil {
			t.Error("WriteText after Close should fail")
		}
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	fin, op, payload, err := cl.ReadRaw()
	if err != nil {
		t.Fatalf("ReadRaw: %v", err)
	}
	if !fin || op != OpClose || len(payload) != 2 || payload[0] != 0x03 || payload[1] != 0xe9 {
		t.Fatalf("got fin=%v op=%d payload=%v, want close with code 1001", fin, op, payload)
	}
	if _, _, _, err := cl.ReadRaw(); err == nil {
		t.Fatal("expected the server to close the TCP connection")
	}
}
