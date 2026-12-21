// Lei da saída (Lei A) pins for the live session: after the auction closes the
// table must be re-pointed at the seat the law names, and the first card of the
// hand must be played by that seat.
//
// Clockwise, the left of X is (X+1) % Seats.  A sold contract (or a bought
// nulos) opens on the buyer's left; a beneficiado retake - nulos or cartear - opens on
// the beneficiado's left. A contract sold SEM trunfo opens on the buyer himself
// (Gitea #54), without adding a protocol choice.
package live

import (
	"testing"

	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// auctionResultOf rebuilds the plugin's close from the recorded event, so the
// pin compares the table against the law and not against itself.
func auctionResultOf(t *testing.T, closed protocol.AuctionClosed) king.AuctionResult {
	t.Helper()
	if closed.Owner == nil {
		t.Fatal("auction_closed carries no owner")
	}
	return king.AuctionResult{Owner: *closed.Owner, Buyer: closed.Buyer}
}

// lawResult is a close built by hand: owner, buyer (nil = beneficiado retake).
func lawResult(owner int, buyer *int) king.AuctionResult {
	return king.AuctionResult{Owner: owner, Buyer: buyer}
}

// driveToPlaying steps bots one move at a time until the auction has closed.
// It returns the session in PhasePlaying: the table freshly re-pointed at its
// opening leader, no card played yet.
func driveToPlaying(t *testing.T) *Session {
	t.Helper()
	s := beginAtAuctionHand(t) // the close being pinned is an auction event
	for steps := 0; s.Phase() == PhaseAuction || s.Phase() == "declaration"; steps++ {
		if steps > 64 {
			t.Fatal("the auction never closed")
		}
		if err := s.Step(); err != nil {
			t.Fatalf("Step: %v", err)
		}
	}
	if s.Phase() != PhasePlaying {
		t.Fatalf("phase after the auction = %s, want %s", s.Phase(), PhasePlaying)
	}
	return s
}

// TestCloseRePointsLeaderToLawALeader is the Lei da saída pin: the moment the
// auction closes, table.Leader (and therefore TurnSeat) must be the law's
// opening seat - buyer on a sem-trunfo sale, buyer+1 on other sales,
// beneficiado+1 on a retake - and the first card of trick 1 must come from that seat.
func TestCloseRePointsLeaderToLawALeader(t *testing.T) {
	s := driveToPlaying(t)

	var closed protocol.AuctionClosed
	decode(t, eventsOfType(s, protocol.TAuctionClosed)[0].Payload, &closed)
	result := auctionResultOf(t, closed)
	result.FirstLeader = s.table.AuctionResult.FirstLeader
	want := lawALeader(result, s.table.Contract)
	if s.table.Leader != want {
		t.Fatalf("table.Leader = %d after the close, Lei A wants %d (owner %d, buyer %v)",
			s.table.Leader, want, *closed.Owner, closed.Buyer)
	}
	if got := s.table.TurnSeat(); got != want {
		t.Fatalf("TurnSeat() = %d after the close, Lei A wants %d", got, want)
	}

	// The first played card proves the table really leads from that seat.
	if err := s.Step(); err != nil {
		t.Fatalf("Step (first card): %v", err)
	}
	var first protocol.TrickPlayed
	decode(t, eventsOfType(s, protocol.TTrickPlayed)[0].Payload, &first)
	if first.Seat != want {
		t.Fatalf("trick 1 opened by seat %d, Lei A wants %d", first.Seat, want)
	}
}

// TestLawALeaderFormula pins the law itself, seat by seat: sold with trump or
// bought nulos -> buyer+1; beneficiado retake -> beneficiado+1. Sem trunfo -> buyer himself.
func TestLawALeaderFormula(t *testing.T) {
	buyer := 2
	left := 3
	suited := lawResult(3, &buyer)
	suited.FirstLeader = &left
	if got := lawALeader(suited, king.FestaUp); got != 3 {
		t.Fatalf("sold to seat %d: leader %d, want buyer+1 = 3", buyer, got)
	}
	noTrump := lawResult(3, &buyer)
	noTrump.FirstLeader = &buyer
	if got := lawALeader(noTrump, king.FestaNoTrump); got != buyer {
		t.Fatalf("sold sem trunfo to seat %d: leader %d, want buyer himself", buyer, got)
	}
	around := 3
	if got := lawALeader(lawResult(0, &around), king.FestaDown); got != 0 {
		t.Fatalf("bought nulos by seat %d: leader %d, want (buyer+1)%%4 = 0", around, got)
	}
	if got := lawALeader(lawResult(1, nil), king.FestaDown); got != 2 {
		t.Fatalf("dono retake by seat 1: leader %d, want dono+1 = 2", got)
	}
	if got := lawALeader(lawResult(3, nil), king.FestaDown); got != 0 {
		t.Fatalf("dono retake by seat 3: leader %d, want dono+1 = 0", got)
	}
}
