package hub

import (
	"errors"
	"testing"
	"time"

	"cardmaster-local/server/protocol"
)

func TestGraceReservesRescuedSeatUntilExpiry(t *testing.T) {
	h := NewHub(NewGrace(80 * time.Millisecond))
	r, _ := h.Create(protocol.GameKing)
	t.Cleanup(func() { _ = h.Delete(r.Code) })
	socks := newSockets(t, 1)
	a, token, err := r.Join(1, socks.serverConns[0])
	if err != nil {
		t.Fatal(err)
	}
	r.Detach(a)
	// An early bot takeover must not turn an owner's grace into a cold join.
	r.rescue(a, RescueTimeout)
	if _, _, err := r.Join(1); !errors.Is(err, ErrRoomFull) {
		t.Fatalf("stranger took reserved seat: %v", err)
	}
	if r.SeatToken(a.Index) != token {
		t.Fatal("stranger overwrote token")
	}
	time.Sleep(r.Grace() + 10*time.Millisecond)
	b, next, err := r.Join(1)
	if err != nil || b.Index != a.Index || next == token {
		t.Fatalf("expired reservation was not collectable: %v", err)
	}
}

func TestStaleConnectionCannotDetachOrAct(t *testing.T) {
	h := NewHub()
	r, _ := h.Create(protocol.GameKing)
	t.Cleanup(func() { _ = h.Delete(r.Code) })
	socks := newSockets(t, 2)
	a, token, _ := r.Join(1, socks.serverConns[0])
	if _, err := r.Resume(token, socks.serverConns[1]); err != nil {
		t.Fatal(err)
	}
	r.DetachConnection(a, socks.serverConns[0])
	acted := false
	if r.UseConnection(a, socks.serverConns[0], func() { acted = true }) || acted {
		t.Fatal("old connection acted as the returned owner")
	}
	if r.SeatState(a.Index) != SeatConnected || a.gracePending() {
		t.Fatal("old connection detached the new session")
	}
	if !r.UseConnection(a, socks.serverConns[1], func() { acted = true }) || !acted {
		t.Fatal("current connection was fenced")
	}
	r.DetachConnection(a, socks.serverConns[1])
	if r.SeatState(a.Index) != SeatDisconnected {
		t.Fatal("current detach was ignored")
	}
}
