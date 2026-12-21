// Tests for the protocol-v0 grace rescue surface (docs/protocol-v0.md §2, §4).
//
// These tests verify the seat_rescued event flow when a human seat disconnects
// mid-hand: the grace timer expiry produces both seat_state {seat,
// state:"bot"} and seat_rescued {seat, reason:"timeout"} — asserted both as
// session events (via an observer channel) and as frames on a live client
// socket — reconnecting within grace cancels the timer, and leaving mid-hand
// rescues immediately with reason "left".
package live

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

// TestGraceExpiryEmitsBothEventsWithReasonTimeout verifies that when a human
// seat disconnects with a hand in play, the grace timer expiry emits both
// seat_state {seat, state:"bot"} and seat_rescued {seat, reason:"timeout"}.
func TestGraceExpiryEmitsBothEventsWithReasonTimeout(t *testing.T) {
	const grace = 50 * time.Millisecond
	h := hub.NewHub(hub.NewGrace(grace))
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := New(room)
	rescued := rescueWatcher(s)

	// Join a human seat and start a hand
	sock := newSockets(t, 2)
	seat, _, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// A second socket joins AFTER FillBots ran (Begin is done), so its seat
	// stays bot-driven — never claimed, Drive() still acts on it — while the
	// socket serves as a wire witness for the broadcast frames.
	if _, _, err := room.Join(4, sock.serverConns[1]); err != nil {
		t.Fatalf("Join witness: %v", err)
	}
	drain(t, sock.clients[1], 3) // own seat_assigned + seat_state + room

	// Detach the human seat mid-hand
	room.Detach(seat)
	if room.SeatState(seat.Index) != protocol.SeatDisconnected {
		t.Fatalf("state after detach = %q, want %q", room.SeatState(seat.Index), protocol.SeatDisconnected)
	}

	// Wire: the detach broadcasts seat_state {disconnected} + room to the
	// remaining live socket before the grace timer is even armed.
	if ss := nextSeatState(t, sock.clients[1]); ss.Seat != seat.Index || ss.State != protocol.SeatDisconnected {
		t.Fatalf("detach wire frame = %+v, want seat %d disconnected", ss, seat.Index)
	}
	nextType(t, sock.clients[1], protocol.TRoom)

	// Wait for the hub grace timer to fire: the observer channel wakes on the
	// event itself, no polling.
	ev := nextRescue(t, rescued, 2*time.Second)
	rc, ok := ev.Payload.(protocol.SeatRescued)
	if !ok {
		t.Fatalf("payload %T", ev.Payload)
	}
	if rc.Seat != seat.Index {
		t.Fatalf("rescued seat %d, want %d", rc.Seat, seat.Index)
	}
	if rc.Reason != protocol.RescueTimeout {
		t.Fatalf("reason = %q, want %q", rc.Reason, protocol.RescueTimeout)
	}

	// Wire: the rescue itself emits BOTH frames, in effect order, on the
	// witness socket with decoded payloads.
	if ss := nextSeatState(t, sock.clients[1]); ss.Seat != seat.Index || ss.State != protocol.SeatBot {
		t.Fatalf("rescue seat_state wire frame = %+v, want seat %d bot", ss, seat.Index)
	}
	if sr := nextSeatRescued(t, sock.clients[1]); sr.Seat != seat.Index || sr.Reason != protocol.RescueTimeout {
		t.Fatalf("rescue seat_rescued wire frame = %+v, want seat %d timeout", sr, seat.Index)
	}
	nextType(t, sock.clients[1], protocol.TRoom)

	// Verify the seat state is now bot
	if room.SeatState(seat.Index) != protocol.SeatBot {
		t.Fatalf("state after rescue = %q, want %q", room.SeatState(seat.Index), protocol.SeatBot)
	}

	// Verify the bot completes the hand
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive after rescue: %v", err)
	}
	if s.Phase() != PhaseHandEnd {
		t.Fatalf("phase after drive = %s, want %s", s.Phase(), PhaseHandEnd)
	}
}

// TestReconnectWithinGraceCancelsTimer verifies that a seat reconnecting
// within the grace period cancels the timer and prevents the bot rescue.
func TestReconnectWithinGraceCancelsTimer(t *testing.T) {
	const grace = 200 * time.Millisecond
	h := hub.NewHub(hub.NewGrace(grace))
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := New(room)
	rescued := rescueWatcher(s)

	// Join a human seat and start a hand
	sock := newSockets(t, 2)
	seat, token, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// Detach the human seat
	room.Detach(seat)
	if room.SeatState(seat.Index) != protocol.SeatDisconnected {
		t.Fatalf("state after detach = %q", room.SeatState(seat.Index))
	}

	// Reconnect before the grace expires
	_, err = room.Resume(token, sock.serverConns[1])
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}

	// Let the grace window lapse while waiting on the observer channel: a
	// rescue delivery — and only that — wakes the select.
	select {
	case ev := <-rescued:
		t.Fatalf("rescue event fired despite reconnect: %+v", ev)
	case <-time.After(3 * grace):
	}

	// The seat should still be connected, not rescued as bot
	if room.SeatState(seat.Index) != protocol.SeatConnected {
		t.Fatalf("state after grace = %q, want %q", room.SeatState(seat.Index), protocol.SeatConnected)
	}

	// No rescue events should have been emitted
	rescueEvents := eventsOfType(s, protocol.TSeatRescued)
	if len(rescueEvents) != 0 {
		t.Fatalf("rescue events = %d, want 0", len(rescueEvents))
	}
}

// TestLeaveMidHandRescuesWithReasonLeft verifies that leaving while a hand
// is in play rescues immediately with reason "left".
func TestLeaveMidHandRescuesWithReasonLeft(t *testing.T) {
	h := hub.NewHub(hub.NewGrace(time.Hour)) // Long grace to avoid timing issues
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := New(room)
	rescued := rescueWatcher(s)

	// Join a human seat and start a hand
	seat, _, err := room.Join(4)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// Leave mid-hand
	if err := room.Leave(seat); err != nil {
		t.Fatalf("Leave: %v", err)
	}

	// The seat should be rescued as bot
	if room.SeatState(seat.Index) != protocol.SeatBot {
		t.Fatalf("state after leave = %q, want %q", room.SeatState(seat.Index), protocol.SeatBot)
	}

	// Verify the rescue event has reason "left" (Leave applies its effects
	// synchronously, so the channel already holds it).
	ev := nextRescue(t, rescued, time.Second)
	rc, ok := ev.Payload.(protocol.SeatRescued)
	if !ok {
		t.Fatalf("payload %T", ev.Payload)
	}
	if rc.Reason != protocol.RescueLeft {
		t.Fatalf("reason = %q, want %q", rc.Reason, protocol.RescueLeft)
	}
	if rc.Seat != seat.Index {
		t.Fatalf("seat = %d, want %d", rc.Seat, seat.Index)
	}
}

// TestAlreadyBotIsInert verifies that attempting to rescue a seat that is
// already a bot (or gone) is a no-op.
func TestAlreadyBotIsInert(t *testing.T) {
	h := hub.NewHub(hub.NewGrace(time.Hour)) // Long grace to avoid timing issues
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := New(room)
	rescued := rescueWatcher(s)

	// Join a human seat and start a hand
	seat, _, err := room.Join(4)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// Leave mid-hand to make it a bot
	if err := room.Leave(seat); err != nil {
		t.Fatalf("Leave: %v", err)
	}

	// Verify it's a bot
	if room.SeatState(seat.Index) != protocol.SeatBot {
		t.Fatalf("state after leave = %q", room.SeatState(seat.Index))
	}

	// Drain the leave rescue the channel already holds.
	nextRescue(t, rescued, time.Second)

	// Try to detach again (simulating a second disconnect)
	room.Detach(seat)

	// No additional rescue events should be emitted: silence on the observer
	// channel is the assertion.
	select {
	case ev := <-rescued:
		t.Fatalf("second rescue event after detach of a bot seat: %+v", ev)
	case <-time.After(200 * time.Millisecond):
	}
	rescueEvents := eventsOfType(s, protocol.TSeatRescued)
	if len(rescueEvents) != 1 {
		t.Fatalf("rescue events = %d, want 1 (only the first leave)", len(rescueEvents))
	}
}

// rescueWatcher installs a session observer that pushes every seat_rescued
// event to a buffered channel, so tests wait on the event itself instead of
// polling the event log or sleeping.  The observer must not block; cap 8 is
// ample for these tests, which always drain.
func rescueWatcher(s *Session) chan Event {
	ch := make(chan Event, 8)
	s.SetObserver(func(e Event) {
		if e.Type == protocol.TSeatRescued {
			ch <- e
		}
	})
	return ch
}

// nextRescue waits (bounded) for the next seat_rescued event.
func nextRescue(t *testing.T, ch <-chan Event, d time.Duration) Event {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(d):
		t.Fatalf("no seat_rescued event within %v", d)
		return Event{}
	}
}

// newSockets creates a set of live websocket pairs for testing.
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

// sockets is a set of live websocket pairs: the server-side *ws.Conn the hub
// writes through and the client side the test reads back.
type sockets struct {
	serverConns []*ws.Conn
	clients     []*ws.Client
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

// nextSeatState reads one frame, asserts it is seat_state and decodes the
// payload.
func nextSeatState(t *testing.T, c *ws.Client) protocol.SeatState {
	t.Helper()
	raw, env := nextFrame(t, c)
	if env.T != protocol.TSeatState {
		t.Fatalf("frame type = %q, want %q", env.T, protocol.TSeatState)
	}
	var ss protocol.SeatState
	if err := json.Unmarshal(raw, &ss); err != nil {
		t.Fatalf("seat_state payload (%v): %s", err, raw)
	}
	return ss
}

// nextSeatRescued reads one frame, asserts it is seat_rescued and decodes the
// payload.
func nextSeatRescued(t *testing.T, c *ws.Client) protocol.SeatRescued {
	t.Helper()
	raw, env := nextFrame(t, c)
	if env.T != protocol.TSeatRescued {
		t.Fatalf("frame type = %q, want %q", env.T, protocol.TSeatRescued)
	}
	var sr protocol.SeatRescued
	if err := json.Unmarshal(raw, &sr); err != nil {
		t.Fatalf("seat_rescued payload (%v): %s", err, raw)
	}
	return sr
}

// drain reads n frames, ignoring their types.
func drain(t *testing.T, c *ws.Client, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		nextFrame(t, c)
	}
}
