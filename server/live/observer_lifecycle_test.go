package live

import (
	"encoding/json"
	"testing"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
)

// A pure observer has no seat: all three states must arrive through the live
// observer registry, not through the hub's seated-socket broadcast targets.
func TestPureObserverSocketReceivesConnectedDisconnectedAndBotSeatStates(t *testing.T) {
	h := hub.NewHub(hub.NewGrace(50 * time.Millisecond))
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Delete(room.Code) })
	s := New(room)
	sock := newSockets(t, 2)
	s.AddObserver(sock.serverConns[1])
	s.AddObserver(sock.serverConns[1]) // registration is idempotent

	seat, _, err := room.Join(Seats, sock.serverConns[0])
	if err != nil {
		t.Fatal(err)
	}
	// seat_assigned carries a private resume token and MUST NOT be forwarded.
	if got := nextSeatState(t, sock.clients[1]); got.Seat != seat.Index || got.State != protocol.SeatConnected {
		t.Fatalf("observer connected frame = %+v", got)
	}
	room.Detach(seat)
	if got := nextSeatState(t, sock.clients[1]); got.Seat != seat.Index || got.State != protocol.SeatDisconnected {
		t.Fatalf("observer disconnected frame = %+v", got)
	}
	if got := nextSeatState(t, sock.clients[1]); got.Seat != seat.Index || got.State != protocol.SeatBot {
		t.Fatalf("observer bot frame = %+v", got)
	}
	if got := nextSeatRescued(t, sock.clients[1]); got.Seat != seat.Index || got.Reason != protocol.RescueTimeout {
		t.Fatalf("observer rescue frame = %+v", got)
	}
	if room.SeatCount() != Seats || s.Observers() != 1 {
		t.Fatalf("observer changed membership: seats=%d observers=%d", room.SeatCount(), s.Observers())
	}
}

func TestNewObserverRosterNeverLabelsOrphanOrRescuedSeatHuman(t *testing.T) {
	for _, rescued := range []bool{false, true} {
		name, want, grace := "during_grace", protocol.ConnDisconnected, time.Hour
		if rescued {
			name, want, grace = "after_bot_rescue", protocol.ConnBot, 50*time.Millisecond
		}
		t.Run(name, func(t *testing.T) {
			h := hub.NewHub(hub.NewGrace(grace))
			room, err := h.Create(protocol.GameKing)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.Delete(room.Code) })
			s := New(room)
			sock := newSockets(t, 3)
			s.AddObserver(sock.serverConns[1])
			seat, _, err := room.Join(Seats, sock.serverConns[0])
			if err != nil {
				t.Fatal(err)
			}
			nextSeatState(t, sock.clients[1])
			room.Detach(seat)
			nextSeatState(t, sock.clients[1])
			if rescued {
				nextSeatState(t, sock.clients[1])
				nextSeatRescued(t, sock.clients[1])
			}

			// The newly registered socket never saw the lifecycle deltas. Its
			// first roster must tell the truth without reconstructing history.
			s.AddObserver(sock.serverConns[2])
			s.SendRoomToObservers()
			raw, env := nextFrame(t, sock.clients[2])
			if env.T != protocol.TRoom {
				t.Fatalf("new observer frame = %s", raw)
			}
			var info protocol.Room
			if err := json.Unmarshal(raw, &info); err != nil {
				t.Fatal(err)
			}
			if len(info.Seats) != Seats {
				t.Fatalf("roster seats = %d, want %d", len(info.Seats), Seats)
			}
			if got := info.Seats[seat.Index].Conn; got != want {
				t.Fatalf("orphan roster conn = %q, want %q (never human)", got, want)
			}
		})
	}
}

func TestSeatedObserverReceivesLifecycleBroadcastsOnlyOnce(t *testing.T) {
	h := hub.NewHub(hub.NewGrace(50 * time.Millisecond))
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Delete(room.Code) })
	s := New(room)
	sock := newSockets(t, 2)
	if _, _, err := room.Join(Seats, sock.serverConns[0]); err != nil {
		t.Fatal(err)
	}
	drain(t, sock.clients[0], 3)
	s.AddObserver(sock.serverConns[0])
	other, _, err := room.Join(Seats, sock.serverConns[1])
	if err != nil {
		t.Fatal(err)
	}
	if got := nextSeatState(t, sock.clients[0]); got.State != protocol.SeatConnected || got.Seat != other.Index {
		t.Fatalf("connected frame = %+v", got)
	}
	nextType(t, sock.clients[0], protocol.TRoom)
	room.Detach(other)
	if got := nextSeatState(t, sock.clients[0]); got.State != protocol.SeatDisconnected {
		t.Fatalf("disconnected frame = %+v", got)
	}
	nextType(t, sock.clients[0], protocol.TRoom)
	if got := nextSeatState(t, sock.clients[0]); got.State != protocol.SeatBot {
		t.Fatalf("bot frame = %+v", got)
	}
	nextSeatRescued(t, sock.clients[0])
	nextType(t, sock.clients[0], protocol.TRoom)
	// A following frame also detects a duplicate final roster/rescue frame.
	if err := s.SendRoom(); err != nil {
		t.Fatal(err)
	}
	nextType(t, sock.clients[0], protocol.TRoom)
	if err := s.broadcast(protocol.TSeatState, protocol.SeatState{Seat: other.Index, State: protocol.SeatBot}); err != nil {
		t.Fatal(err)
	}
	nextSeatState(t, sock.clients[0])
}
