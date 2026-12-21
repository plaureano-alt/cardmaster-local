package hub

import (
	"testing"
	"time"

	"cardmaster-local/server/protocol"
)

// checkTimeoutReclaims exercises actual grace timers and real resumed sockets.
func checkTimeoutReclaims(t *testing.T, cycles int) {
	t.Helper()
	rec := newRecorder()
	h := NewHub(NewGrace(10*time.Millisecond), NewListener(rec))
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Delete(room.Code) })
	socks := newSockets(t, cycles+1)
	seat, token, err := room.Join(4, socks.serverConns[0])
	if err != nil {
		t.Fatal(err)
	}
	for cycle := 0; cycle < cycles; cycle++ {
		room.Detach(seat)
		ev := rec.waitRescued(t, time.Second)
		if ev.Payload.(protocol.SeatRescued).Reason != RescueTimeout || room.SeatState(seat.Index) != SeatBot {
			t.Fatal("grace did not rescue the seat as a timeout bot")
		}
		// seat_rescued precedes the final room effect. Wait for that delivery
		// before resuming so this test does not interleave two transitions.
		deadline := time.Now().Add(time.Second)
		for {
			rooms := rec.of(protocol.TRoom)
			if rooms[len(rooms)-1].Payload.(protocol.Room).Seats[seat.Index].Conn == protocol.ConnBot {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("rescue did not emit bot room roster")
			}
			time.Sleep(time.Millisecond)
		}
		if room.SeatToken(seat.Index) != token {
			t.Fatal("timeout destroyed the credential")
		}
		if _, err := h.Room(room.Code); err != nil {
			t.Fatal("bot rescue deleted the room")
		}
		resumed, err := room.Resume(token, socks.serverConns[cycle+1])
		if err != nil {
			t.Fatalf("cycle %d: %v", cycle, err)
		}
		if resumed != seat || room.SeatState(seat.Index) != SeatConnected || seat.reclaimable || seat.gracePending() || seat.Conn != socks.serverConns[cycle+1] {
			t.Fatalf("cycle %d did not restore the connected human", cycle)
		}
		if room.Seats()[seat.Index].Conn != protocol.ConnHuman {
			t.Fatal("bot did not step aside in the roster")
		}
		nextType(t, socks.clients[cycle+1], protocol.TSeatAssigned)
		nextType(t, socks.clients[cycle+1], protocol.TSeatState)
		nextType(t, socks.clients[cycle+1], protocol.TRoom)
		states := rec.of(protocol.TSeatState)
		if states[len(states)-1].Payload.(protocol.SeatState).State != SeatConnected {
			t.Fatal("resume did not emit connected seat_state")
		}
		rooms := rec.of(protocol.TRoom)
		if rooms[len(rooms)-1].Payload.(protocol.Room).Seats[seat.Index].Conn != protocol.ConnHuman {
			t.Fatal("resume did not emit human room roster")
		}
	}
}

func TestTimeoutRescueReclaimsHumanSeat(t *testing.T) {
	checkTimeoutReclaims(t, 1)
}

func TestTimeoutRescueReclaimsSecondCycle(t *testing.T) {
	checkTimeoutReclaims(t, 2)
}

func TestLeftRescueNeverReclaimable(t *testing.T) {
	h := NewHub(NewGrace(time.Hour))
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Delete(room.Code) })
	seat, token, err := room.Join(4)
	if err != nil {
		t.Fatal(err)
	}
	// Direct rescue with left must not acquire the timeout-only privilege.
	room.rescue(seat, RescueLeft)
	if seat.reclaimable {
		t.Fatal("left rescue marked reclaimable")
	}
	if _, err := room.Resume(token); ErrorCode(err) != protocol.ErrCodeSeatTaken {
		t.Fatalf("left token resumed: %v", err)
	}
}

func TestExplicitLeaveAfterReclaimStillTerminal(t *testing.T) {
	h := NewHub(NewGrace(time.Hour))
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Delete(room.Code) })
	seat, token, err := room.Join(4)
	if err != nil {
		t.Fatal(err)
	}
	room.rescue(seat, RescueTimeout)
	if _, err := room.Resume(token); err != nil {
		t.Fatal(err)
	}
	room.SetHand(0, true)
	if err := room.Leave(seat); err != nil {
		t.Fatal(err)
	}
	if seat.reclaimable || room.SeatState(seat.Index) != SeatBot {
		t.Fatal("explicit leave was not terminal bot rescue")
	}
	if _, err := room.Resume(token); ErrorCode(err) != protocol.ErrCodeSeatTaken {
		t.Fatalf("explicitly left token resumed: %v", err)
	}
}
