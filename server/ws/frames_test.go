package ws

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// startErrorServer upgrades and returns a channel that receives the error (or
// nil) produced by the handler's single ReadMessage call.
func startErrorServer(t *testing.T) (*httptest.Server, chan error) {
	t.Helper()
	errc := make(chan error, 1)
	srv := startServer(t, func(c *Conn) {
		_, _, err := c.ReadMessage()
		errc <- err
	})
	return srv, errc
}

// TestStrayContinuationRejected sends a continuation frame with no preceding
// fragmented data frame.
func TestStrayContinuationRejected(t *testing.T) {
	srv, errc := startErrorServer(t)
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.WriteFragment(true, OpContinuation, []byte("orphan")); err != nil {
		t.Fatalf("WriteFragment: %v", err)
	}
	got := waitErr(t, errc)
	if got == nil || !strings.Contains(got.Error(), "continuation") {
		t.Fatalf("ReadMessage error = %v, want a stray-continuation error", got)
	}
}

// TestDataFrameInsideFragmentedMessageRejected starts a second data message
// before the first one has been terminated by a FIN.
func TestDataFrameInsideFragmentedMessageRejected(t *testing.T) {
	srv, errc := startErrorServer(t)
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.WriteFragment(false, OpText, []byte("part")); err != nil {
		t.Fatalf("first fragment: %v", err)
	}
	if err := cl.WriteFragment(true, OpText, []byte("rude")); err != nil {
		t.Fatalf("second fragment: %v", err)
	}
	got := waitErr(t, errc)
	if got == nil || !strings.Contains(got.Error(), "inside fragmented") {
		t.Fatalf("ReadMessage error = %v, want a fragmented-message error", got)
	}
}

// TestFragmentedControlFrameRejected sends a ping without FIN set.
func TestFragmentedControlFrameRejected(t *testing.T) {
	srv, errc := startErrorServer(t)
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.WriteFragment(false, OpPing, []byte("nope")); err != nil {
		t.Fatalf("WriteFragment: %v", err)
	}
	got := waitErr(t, errc)
	if got == nil || !strings.Contains(got.Error(), "control frame") {
		t.Fatalf("ReadMessage error = %v, want a control-frame error", got)
	}
}

// TestReservedBitsRejected sends a frame header with an RSV bit set.
func TestReservedBitsRejected(t *testing.T) {
	srv, errc := startErrorServer(t)
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	frame := encodeFrame(true, OpText, []byte("rsv"), []byte{1, 2, 3, 4})
	frame[0] |= 0x40 // RSV1
	if err := cl.WriteRaw(frame); err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	got := waitErr(t, errc)
	if got == nil || !strings.Contains(got.Error(), "reserved bits") {
		t.Fatalf("ReadMessage error = %v, want a reserved-bits error", got)
	}
}

// TestControlFramePayloadTooLargeRejected advertises a control payload above
// the 125-byte limit.
func TestControlFramePayloadTooLargeRejected(t *testing.T) {
	srv, errc := startErrorServer(t)
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	// Hand-build a masked ping with a 126/uint16 length header, which the
	// client codec would refuse to produce.
	var hdr []byte
	hdr = append(hdr, 0x89, 0xfe|0x80)
	hdr = append(hdr, 0x00, 0x7e) // 126 bytes
	hdr = append(hdr, 1, 2, 3, 4)
	body := make([]byte, 126)
	copy(body, "ping")
	maskXOR(body, []byte{1, 2, 3, 4})
	if err := cl.WriteRaw(append(hdr, body...)); err != nil {
		t.Fatalf("WriteRaw: %v", err)
	}
	got := waitErr(t, errc)
	if got == nil || !strings.Contains(got.Error(), "longer than 125") {
		t.Fatalf("ReadMessage error = %v, want a control-length error", got)
	}
}

// TestControlFramesInsideFragmentedMessage: pings arriving between fragments
// are answered with pongs and do not disturb the reassembly.
func TestControlFramesInsideFragmentedMessage(t *testing.T) {
	got := make(chan string, 1)
	srv := startServer(t, func(c *Conn) {
		op, data, err := c.ReadMessage()
		if err != nil {
			t.Errorf("ReadMessage: %v", err)
			got <- ""
			return
		}
		if op != OpText {
			t.Errorf("opcode = %d, want OpText", op)
		}
		got <- string(data)
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.WriteFragment(false, OpText, []byte("alpha")); err != nil {
		t.Fatalf("fragment 1: %v", err)
	}
	if err := cl.writeFrame(true, OpPing, []byte("beat")); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := cl.WriteFragment(true, OpContinuation, []byte("omega")); err != nil {
		t.Fatalf("fragment 2: %v", err)
	}

	fin, op, payload, err := cl.ReadRaw()
	if err != nil {
		t.Fatalf("ReadRaw pong: %v", err)
	}
	if !fin || op != OpPong || string(payload) != "beat" {
		t.Fatalf("got fin=%v op=%d payload=%q, want pong %q", fin, op, payload, "beat")
	}
	if msg := <-got; msg != "alphaomega" {
		t.Fatalf("reassembled message = %q, want %q", msg, "alphaomega")
	}
}

// TestThreeWayLengthEncodingsRead exercises the 0..125, 126/uint16 and
// 127/uint64 payload length paths on the read side.
func TestThreeWayLengthEncodingsRead(t *testing.T) {
	sizes := []int{0, 1, 125, 126, 65535, 66000}
	srv := startServer(t, func(c *Conn) {
		for i, n := range sizes {
			op, data, err := c.ReadMessage()
			if err != nil {
				t.Errorf("ReadMessage %d: %v", i, err)
				return
			}
			if op != OpBinary || len(data) != n {
				t.Errorf("frame %d: op=%d len=%d, want binary of %d bytes", i, op, len(data), n)
				return
			}
			if err := c.WriteText(data); err != nil {
				t.Errorf("WriteText %d: %v", i, err)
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
	for i, n := range sizes {
		payload := make([]byte, n)
		for j := range payload {
			payload[j] = byte('a' + (j % 26))
		}
		if err := cl.WriteBinary(payload); err != nil {
			t.Fatalf("WriteBinary %d: %v", i, err)
		}
		op, data, err := cl.ReadMessage()
		if err != nil {
			t.Fatalf("ReadMessage %d: %v", i, err)
		}
		if op != OpText || string(data) != string(payload) {
			t.Fatalf("echo %d: op=%d len=%d, want text of %d bytes", i, op, len(data), n)
		}
	}
}

// TestWriteRejectsOversizePayload checks the server-side frame size limit.
func TestWriteRejectsOversizePayload(t *testing.T) {
	errc := make(chan error, 1)
	srv := startServer(t, func(c *Conn) {
		errc <- c.WriteText(make([]byte, MaxFramePayload+1))
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.WriteText([]byte("hi")); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	got := waitErr(t, errc)
	if got == nil || !strings.Contains(got.Error(), "exceeds limit") {
		t.Fatalf("WriteText error = %v, want an oversize error", got)
	}
}

// TestDialVerifiesAcceptKey checks that the test client rejects a server that
// returns a 101 with a wrong Sec-WebSocket-Accept.
func TestDialVerifiesAcceptKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nc, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer nc.Close()
		_, _ = io.WriteString(rw, "HTTP/1.1 101 Switching Protocols\r\n"+
			"Upgrade: websocket\r\nConnection: Upgrade\r\n"+
			"Sec-WebSocket-Accept: not-the-right-answer\r\n\r\n")
		_ = rw.Flush()
	}))
	defer srv.Close()

	_, err := Dial(srv.URL)
	if err == nil || !strings.Contains(err.Error(), "Sec-WebSocket-Accept") {
		t.Fatalf("Dial error = %v, want an accept-key mismatch", err)
	}
}

// TestDialRejectsNonSwitchingStatus checks that a plain HTTP reply is not
// treated as an upgrade.
func TestDialRejectsNonSwitchingStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no websocket here", http.StatusNotFound)
	}))
	defer srv.Close()

	if _, err := Dial(srv.URL); err == nil {
		t.Fatal("Dial should fail when the server does not switch protocols")
	}
}

// TestDialRejectsTLSScheme checks the documented client limitation.
func TestDialRejectsTLSScheme(t *testing.T) {
	if _, err := Dial("wss://example.invalid/socket"); err == nil {
		t.Fatal("Dial(wss://) should report that TLS is unsupported")
	}
	if _, err := Dial("ftp://example.invalid/socket"); err == nil {
		t.Fatal("Dial(ftp://) should reject the scheme")
	}
}

// TestCloseWithoutPayload: a bare close frame is echoed back with no status
// code and still tears down the connection.
func TestCloseWithoutPayload(t *testing.T) {
	seen := make(chan int, 1)
	srv := startServer(t, func(c *Conn) {
		op, payload, err := c.ReadMessage()
		if err != nil {
			t.Errorf("ReadMessage: %v", err)
			seen <- -1
			return
		}
		if op != OpClose {
			t.Errorf("opcode = %d, want OpClose", op)
		}
		seen <- len(payload)
	})
	defer srv.Close()

	cl, err := Dial(srv.URL)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer cl.Close()
	if err := cl.writeFrame(true, OpClose, nil); err != nil {
		t.Fatalf("close: %v", err)
	}
	if n := <-seen; n != 0 {
		t.Fatalf("server saw a close payload of %d bytes, want 0", n)
	}
	_, echoOp, payload, err := cl.ReadRaw()
	if err != nil {
		t.Fatalf("ReadRaw: %v", err)
	}
	if echoOp != OpClose || len(payload) != 0 {
		t.Fatalf("echo = op %d payload %v, want an empty close", echoOp, payload)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, _, err := cl.ReadRaw(); err != nil {
			return
		}
	}
	t.Fatal("expected the server to close the TCP connection")
}
