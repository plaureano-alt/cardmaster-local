package live

import (
	"fmt"
	"strings"
	"testing"

	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// TestLawALeaderContractShape distinguishes declared no-trump choices from
// fixed left leads. Both sale and cartear carry the same explicit choice.
func TestLawALeaderContractShape(t *testing.T) {
	for seat := 0; seat < Seats; seat++ {
		for _, tc := range []struct {
			name     string
			contract king.Contract
			sold     bool
			want     int
		}{
			{"suit_sale", king.FestaUp, true, (seat + 1) % Seats},
			{"no_trump_sale_self", king.FestaNoTrump, true, seat},
			{"no_trump_sale_left", king.FestaNoTrump, true, (seat + 1) % Seats},
			{"cartear_no_trump_self", king.FestaNoTrump, false, seat},
			{"cartear_no_trump_left", king.FestaNoTrump, false, (seat + 1) % Seats},
			{"frustrated", king.Frustrado, false, (seat + 1) % Seats},
			{"nulos_sale", king.FestaDown, true, (seat + 1) % Seats},
			{"nulos_retake", king.FestaDown, false, (seat + 1) % Seats},
			{"cartear_retake", king.FestaUp, false, (seat + 1) % Seats},
		} {
			t.Run(fmt.Sprintf("seat%d/%s", seat, tc.name), func(t *testing.T) {
				result := king.AuctionResult{Owner: seat}
				if tc.sold {
					result.Buyer = &seat
				}
				if tc.contract == king.FestaNoTrump || tc.contract == king.FestaUp {
					leader := tc.want
					result.FirstLeader = &leader
				}
				if got := lawALeader(result, tc.contract); got != tc.want {
					t.Fatalf("leader = %d, want %d", got, tc.want)
				}
			})
		}
	}
}

// TestAuctionCloseLeaderContractShape pins the actual SetTrump/playing path,
// not just the formula, for every buyer and every beneficiado retake seat.
func TestAuctionCloseLeaderContractShape(t *testing.T) {
	for seat := 0; seat < Seats; seat++ {
		for _, tc := range []struct {
			name     string
			hand     string
			bid      string
			contract king.Contract
			trump    bool
		}{
			{"suit_sale", "AC KC QC JC 10C 9C 8C AD KD QD AH KH QH", "8+", king.FestaUp, true},
			{"no_trump_sale", "AC KC QC JC AD KD QD JD AH KH QH JH AS", "8+", king.FestaNoTrump, false},
			{"nulos_sale", "AC KC QC JC AD KD QD JD AH KH QH JH AS", "2-", king.FestaDown, false},
			{"nulos_retake", "", "", king.FestaDown, false},
		} {
			t.Run(fmt.Sprintf("seat%d/%s", seat, tc.name), func(t *testing.T) {
				s := beginAtAuctionHand(t)
				// Rebuild a real auction with this seat first to speak. The
				// remaining seats pass, then the normal live close runs.
				s.beneficiado = (seat + Seats - 1) % Seats
				s.table.Beneficiado = s.beneficiado
				s.table.Auction = king.NewAuction(s.beneficiado)
				if tc.bid == "" {
					s.beneficiado = seat
					s.table.Beneficiado = seat
					s.table.Auction = king.NewAuction(seat)
				} else {
					hand := []king.Card{}
					for _, token := range strings.Fields(tc.hand) {
						card, err := king.ParseCard(token)
						if err != nil {
							t.Fatal(err)
						}
						hand = append(hand, card)
					}
					s.table.Hands[seat] = hand
					bid, err := king.ParseBid(tc.bid)
					if err != nil {
						t.Fatal(err)
					}
					if err := s.table.Auction.Place(seat, bid); err != nil {
						t.Fatal(err)
					}
				}
				for !s.table.Auction.Closed() {
					if err := s.table.Auction.PassBid(s.table.Auction.Current()); err != nil {
						t.Fatal(err)
					}
				}
				if err := s.settleLocked(tc.bid != ""); err != nil {
					t.Fatal(err)
				}
				if tc.contract == king.FestaUp || tc.contract == king.FestaNoTrump {
					if s.phase != "declaration" || s.table.TrumpDeclared {
						t.Fatal("positive contract started before its declaration")
					}
					declaration := king.TrumpDeclaration{FirstLeader: "self"}
					if tc.trump {
						suit := "C"
						declaration = king.TrumpDeclaration{Trump: &suit}
					}
					if err := s.applyTrumpLocked(seat, declaration); err != nil {
						t.Fatal(err)
					}
				}
				want := (seat + 1) % Seats
				if tc.contract == king.FestaNoTrump {
					want = seat
				}
				if s.phase != PhasePlaying || s.table.Contract != tc.contract ||
					!s.table.TrumpDeclared || (s.table.Trump != nil) != tc.trump {
					t.Fatalf("close shape: phase=%s contract=%s declared=%v trump=%v", s.phase, s.table.Contract, s.table.TrumpDeclared, s.table.Trump)
				}
				if s.table.Leader != want || s.table.TurnSeat() != want {
					t.Fatalf("leader/turn = %d/%d, want %d", s.table.Leader, s.table.TurnSeat(), want)
				}
				card := s.table.Hands[want][0].String()
				if err := s.applyPlayLocked(want, card); err != nil {
					t.Fatal(err)
				}
				var first protocol.TrickPlayed
				decode(t, eventsOfType(s, protocol.TTrickPlayed)[0].Payload, &first)
				if first.Seat != want {
					t.Fatalf("first play = %d, want %d", first.Seat, want)
				}
			})
		}
	}
}
