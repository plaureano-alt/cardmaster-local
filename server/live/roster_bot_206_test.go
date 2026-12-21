package live

import (
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
)

// #206: a legacy auto-start table runs engine bots; the public roster must say
// bot for them from the moment the hand starts, and vacant before that.
func TestLegacyAutoStartRosterSaysBotWhenHandStarts(t *testing.T) {
	for _, game := range []string{protocol.GameKing, protocol.GameSueca, protocol.GameBridge} {
		room, err := hub.NewHub().Create(game)
		if err != nil {
			t.Fatal(err)
		}
		sess := New(room)
		seat, _, err := room.Join(4)
		if err != nil {
			t.Fatal(err)
		}
		if err := sess.ClaimSeat(seat.Index); err != nil {
			t.Fatal(err)
		}
		for _, row := range room.Seats()[1:] {
			if row.Conn != protocol.ConnGone {
				t.Fatalf("%s: before start seat %d conn=%s, want gone", game, row.I, row.Conn)
			}
		}
		if err := sess.Begin(); err != nil {
			t.Fatal(err)
		}
		for _, row := range room.Seats()[1:] {
			if row.Conn != protocol.ConnBot || sess.Actor(row.I) != protocol.ConnBot {
				t.Fatalf("%s: seat %d conn=%s actor=%s, want bot/bot", game, row.I, row.Conn, sess.Actor(row.I))
			}
		}
		if got := room.Seats()[0].Conn; got != protocol.ConnDisconnected {
			t.Fatalf("%s: human seat conn=%s", game, got)
		}
	}
}

// An explicit waiting lobby keeps vacant seats vacant until the host starts.
func TestWaitingLobbySeatsStayVacantWithoutHand(t *testing.T) {
	room, err := hub.NewHub().Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	if err := room.ConfigureLobby(4, "t", false, 0); err != nil {
		t.Fatal(err)
	}
	room.SetHand(0, true)
	for _, row := range room.Seats() {
		if row.Conn != protocol.ConnGone {
			t.Fatalf("seat %d conn=%s, want gone", row.I, row.Conn)
		}
	}
}
