package live

import (
	"encoding/json"
	"fmt"
	"testing"

	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// assertOpeningLeader checks the wire-shaped player snapshots and bot views.
// The opening seat is hand identity, not whichever seat leads the latest trick.
func assertOpeningLeader(t *testing.T, s *Session, want int) {
	t.Helper()
	if s.phase != PhasePlaying {
		t.Fatalf("phase = %s, want playing", s.phase)
	}
	for seat := 0; seat < Seats; seat++ {
		state := s.StateFor(seat)
		if state.FirstLeader == nil || *state.FirstLeader != want {
			t.Errorf("seat %d first_leader = %v, want %d", seat, state.FirstLeader, want)
		}
		view, err := s.buildBotView(seat)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := view["first_leader"].(int); !ok || got != want {
			t.Errorf("bot %d first_leader = %v, want %d", seat, view["first_leader"], want)
		}
	}
	if err := s.SendStates(); err != nil {
		t.Fatal(err)
	}
	frames := eventsOfType(s, protocol.TState)
	if len(frames) == 0 {
		t.Fatal("no player snapshot sent")
	}
	var state protocol.State
	raw, err := json.Marshal(frames[len(frames)-1].Payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	if state.FirstLeader == nil || *state.FirstLeader != want {
		t.Errorf("wire first_leader = %v, want %d", state.FirstLeader, want)
	}
}

func TestEveryFixedHandPublishesOpeningLeader(t *testing.T) {
	for hand := 0; hand < 6; hand++ {
		for base := 0; base < Seats; base++ {
			t.Run(fmt.Sprintf("hand%d/base%d", hand, base), func(t *testing.T) {
				s := newTestTable(t)
				s.hand = hand - 1
				if err := s.BeginAt(base); err != nil {
					t.Fatal(err)
				}
				want := (king.AuctionResult{Owner: s.beneficiado}).OpeningLeader(s.table.Contract)
				if s.table.Leader != want {
					t.Fatalf("engine opener = %d, want %d", s.table.Leader, want)
				}
				assertOpeningLeader(t, s, want)
				// Partial-trick and resumed snapshots must still name trick 1's leader.
				legal, err := s.table.LegalMoves(want)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.applyPlayLocked(want, legal[0].String()); err != nil {
					t.Fatal(err)
				}
				assertOpeningLeader(t, s, want)
			})
		}
	}
}

func TestAuctionPlayingStatesPublishOpeningLeader(t *testing.T) {
	changedLeader := false
	for _, mode := range []string{"sold_down", "nulos", "suited", "no_trump"} {
		t.Run(mode, func(t *testing.T) {
			var s *Session
			if mode == "suited" || mode == "no_trump" {
				s = pendingDeclaration(t, true)
				if got := s.StateFor(0).FirstLeader; got != nil {
					t.Fatal("pending declaration invented an opener")
				}
				declaration := king.TrumpDeclaration{FirstLeader: "self"}
				if mode == "suited" {
					suit := "H"
					declaration = king.TrumpDeclaration{Trump: &suit}
				}
				if err := s.applyTrumpLocked(s.declarer, declaration); err != nil {
					t.Fatal(err)
				}
			} else {
				s = beginAtAuctionHand(t)
				if mode == "sold_down" {
					bid, err := king.ParseBid("3-")
					if err != nil {
						t.Fatal(err)
					}
					if err := s.table.Auction.Place(s.table.Auction.Current(), bid); err != nil {
						t.Fatal(err)
					}
				}
				for !s.table.Auction.Closed() {
					if err := s.table.Auction.PassBid(s.table.Auction.Current()); err != nil {
						t.Fatal(err)
					}
				}
				choice := "nulos"
				if mode == "sold_down" {
					choice = "accept"
				}
				if err := s.settleChoiceLocked(choice); err != nil {
					t.Fatal(err)
				}
			}
			want := s.table.AuctionResult.OpeningLeader(s.table.Contract)
			if s.table.Leader != want {
				t.Fatalf("engine opener = %d, want %d", s.table.Leader, want)
			}
			assertOpeningLeader(t, s, want)
			for i := 0; i < Seats; i++ {
				seat := s.table.TurnSeat()
				legal, err := s.table.LegalMoves(seat)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.applyPlayLocked(seat, legal[0].String()); err != nil {
					t.Fatal(err)
				}
			}
			changedLeader = changedLeader || s.table.Leader != want
			assertOpeningLeader(t, s, want)
		})
	}
	if !changedLeader {
		t.Fatal("fixtures never changed the trick leader; opener persistence was not exercised")
	}
}
