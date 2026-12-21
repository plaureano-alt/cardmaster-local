package live

import (
	"fmt"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/king"
)

// TestBotViewHistoryUsesOpeningLeader is the regression test for the bug behind
// Paulo's question «is there ANY occasion where the bot fails to choose a move
// based on card history?» (2026-11-23).  The bot view rebuilds the public trick
// record, and it used to assume trick 1 was opened by the seat left of the beneficiado.
// The Lei da saída re-points that seat when the auction sells (lawALeader, Gitea
// #54), so on a sold hand the view put trick 1's four cards on the wrong seats.
// A reasoning bot then infers voids for seats that never discarded, and can no
// longer sample a single deal consistent with its own record: BotGPTK said so in
// 14 of 40 lab games and the host answered with a card off the legal list.
func TestBotViewHistoryUsesOpeningLeader(t *testing.T) {
	for buyer := 0; buyer < Seats; buyer++ {
		t.Run(fmt.Sprintf("buyer%d", buyer), func(t *testing.T) {
			// Put the beneficiado one seat after the buyer, so beneficiado+1 and the Lei da
			// saída leader are different seats and the view cannot pass by
			// accident.
			beneficiado := (buyer + 1) % Seats
			s := beginAtAuctionHand(t)
			s.beneficiado = beneficiado
			s.table.Beneficiado = beneficiado
			s.table.Auction = king.NewAuction(beneficiado)

			bid, err := king.ParseBid("8+")
			if err != nil {
				t.Fatal(err)
			}
			if err := s.table.Auction.Place(buyer, bid); err != nil {
				t.Fatal(err)
			}
			for !s.table.Auction.Closed() {
				if err := s.table.Auction.PassBid(s.table.Auction.Current()); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.settleLocked(true); err != nil {
				t.Fatal(err)
			}
			if err := s.applyTrumpLocked(buyer, king.TrumpDeclaration{FirstLeader: "self"}); err != nil {
				t.Fatal(err)
			}
			want := s.table.Leader
			if s.firstLeader != want {
				t.Fatalf("opening leader: session recorded %d, engine says %d", s.firstLeader, want)
			}
			if got := (beneficiado + 1) % Seats; got == want {
				t.Fatalf("case does not separate beneficiado+1 from the Lei da saída leader")
			}

			// Play the whole first trick from the real opening leader.
			for i := 0; i < Seats; i++ {
				seat := (want + i) % Seats
				legal, err := s.table.LegalMoves(seat)
				if err != nil {
					t.Fatalf("legal moves for seat %d: %v", seat, err)
				}
				if len(legal) == 0 {
					t.Fatalf("seat %d has no legal play", seat)
				}
				if err := s.applyPlayLocked(seat, legal[0].String()); err != nil {
					t.Fatalf("play by seat %d: %v", seat, err)
				}
			}
			if len(s.table.Tricks) != 1 {
				t.Fatalf("tricks = %d, want 1", len(s.table.Tricks))
			}

			// And now check the record a bot is asked to reason from.
			asSeat := func(v any) int {
				switch n := v.(type) {
				case int:
					return n
				case float64:
					return int(n)
				default:
					return -99
				}
			}
			for seat := 0; seat < Seats; seat++ {
				view, err := s.buildBotView(seat)
				if err != nil {
					t.Fatal(err)
				}
				history, ok := view["history"].([]any)
				if !ok || len(history) != 1 {
					t.Fatalf("seat %d history = %v", seat, view["history"])
				}
				trick := history[0].(map[string]any)
				if got := asSeat(trick["lead"]); got != want {
					t.Fatalf("seat %d sees trick 1 led by %d, want %d (beneficiado+1 would be %d)",
						seat, got, want, (beneficiado+1)%Seats)
				}
				plays, ok := trick["plays"].([]any)
				if !ok || len(plays) != Seats {
					t.Fatalf("seat %d trick 1 plays = %v", seat, trick["plays"])
				}
				for i, raw := range plays {
					play, ok := raw.(map[string]any)
					if !ok {
						t.Fatalf("trick 1 play %d is %T", i, raw)
					}
					wantSeat := (want + i) % Seats
					if got := asSeat(play["seat"]); got != wantSeat {
						t.Fatalf("trick 1 play %d attributed to seat %d, want %d",
							i, got, wantSeat)
					}
				}
			}
		})
	}
}

// TestBotViewHistoryFixedRoundUsesSetupLeader covers the fixed negative rounds,
// which never pass through the auction close: their opening leader is the one the
// setup payload names (the seat left of the beneficiado), and the view must use it.
func TestBotViewHistoryFixedRoundUsesSetupLeader(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("hub.Create: %v", err)
	}
	s := New(room)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if s.phase != PhasePlaying {
		t.Fatalf("hand 1 is a fixed contract and should be playing, phase=%s", s.phase)
	}
	if s.firstLeader != s.table.Leader {
		t.Fatalf("firstLeader = %d, table leader = %d", s.firstLeader, s.table.Leader)
	}
	if want := (s.beneficiado + 1) % Seats; s.firstLeader != want {
		t.Fatalf("fixed round leader = %d, want dono+1 = %d", s.firstLeader, want)
	}
}
