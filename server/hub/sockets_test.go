package hub

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

// sockets is a set of live websocket pairs: the server-side *ws.Conn the hub
// writes through and the client side the test reads back.
type sockets struct {
	serverConns []*ws.Conn
	clients     []*ws.Client
}

// newSockets starts an upgrade-only test server and dials n clients to it, so
// delivery can be asserted on real frames.  Everything is closed on cleanup.
func newSockets(t *testing.T, count int) *sockets {
	t.Helper()
	conns := make(chan *ws.Conn, count)
	hold := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		conns <- conn
		<-hold // keep the handler (and the socket) alive
	}))
	t.Cleanup(func() {
		close(hold)
		srv.Close()
	})

	out := &sockets{}
	for i := 0; i < count; i++ {
		client, err := ws.Dial(srv.URL)
		if err != nil {
			t.Fatalf("ws.Dial %d: %v", i, err)
		}
		out.clients = append(out.clients, client)
		select {
		case conn := <-conns:
			out.serverConns = append(out.serverConns, conn)
		case <-time.After(2 * time.Second):
			t.Fatalf("server never accepted connection %d", i)
		}
	}
	t.Cleanup(func() {
		for _, c := range out.clients {
			_ = c.Close()
		}
		for _, c := range out.serverConns {
			_ = c.Close()
		}
	})
	return out
}

// nextFrame blocks (bounded) for one text frame from a client and returns its
// bytes plus the validated envelope.
func nextFrame(t *testing.T, c *ws.Client) ([]byte, protocol.Envelope) {
	t.Helper()
	type result struct {
		op   int
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		op, data, err := c.ReadMessage()
		done <- result{op, data, err}
	}()
	select {
	case res := <-done:
		if res.err != nil {
			t.Fatalf("client ReadMessage: %v", res.err)
		}
		if res.op != ws.OpText {
			t.Fatalf("opcode %d, want text", res.op)
		}
		env, err := protocol.DecodeType(res.data)
		if err != nil {
			t.Fatalf("frame is not a v0 envelope (%v): %s", err, res.data)
		}
		return res.data, env
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a frame")
		return nil, protocol.Envelope{}
	}
}

// nextType reads one frame and asserts its "t".
func nextType(t *testing.T, c *ws.Client, want string) {
	t.Helper()
	_, env := nextFrame(t, c)
	if env.T != want {
		t.Fatalf("frame type = %q, want %q", env.T, want)
	}
}

// drain reads n frames, ignoring their types.
func drain(t *testing.T, c *ws.Client, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		nextFrame(t, c)
	}
}
