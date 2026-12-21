package live

import (
	"reflect"
	"testing"

	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// silentPrice drives real live actions, stopping before the beneficiado answers.
func silentPrice(t *testing.T, code string) *Session {
	t.Helper()
	s := beginAtAuctionHand(t)
	if err := s.applyBidLocked(s.table.Auction.Current(), code); err != nil {
		t.Fatal(err)
	}
	for !s.table.Auction.Closed() {
		if err := s.applyPassLocked(s.table.Auction.Current()); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func TestBeneficiadoHasVoiceAtEveryStandingBid(t *testing.T) {
	for _, bid := range king.Ladder {
		t.Run(bid.String(), func(t *testing.T) {
			s := silentPrice(t, bid.String())
			if s.declarer != s.beneficiado || s.phase != PhaseAuction || s.table.Auction.Settled() || s.table.AuctionClosed {
				t.Fatalf("silent ladder auto-settled %s", bid)
			}
			if !CanBeFrustrated(&bid) || len(eventsOfType(s, protocol.TAuctionClosed)) != 0 {
				t.Fatal("standing price removed the beneficiado's voice")
			}
			legal, err := s.buildBotLegal(s.beneficiado)
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"accept", "curto"}
			if !s.table.Auction.EightPlusOffered {
				want = append(want, "eight_or_nulos")
			}
			if got := beneficiadoVoices(s.table.Auction); !reflect.DeepEqual(got, want) {
				t.Fatalf("standing %s permits premature play: %v", bid, got)
			}
			for _, voice := range []string{"accept", "curto"} {
				if _, err := s.validateBotMove(s.beneficiado, map[string]any{"auction_decision": voice}, legal); err != nil {
					t.Fatalf("missing %s at %s: %v", voice, bid, err)
				}
			}
		})
	}
}

func TestEightPlusForbidsNulosNotRefusal(t *testing.T) {
	for _, choice := range []string{"accept", "curto", "frustrado", "nulos", "cartear"} {
		t.Run(choice, func(t *testing.T) {
			s := silentPrice(t, "8+")
			// Refusing still allows positive play, but only after the bidder passes.
			if choice != "accept" && choice != "curto" {
				exhaustLiveOffers(t, s)
			}
			err := s.applyAuctionDecisionLocked(s.beneficiado, choice)
			if choice == "nulos" {
				if err == nil || s.declarer != s.beneficiado || s.table.Auction.Settled() {
					t.Fatal("8+ permitted nulos or consumed the refused decision")
				}
				return
			}
			if err != nil {
				t.Fatalf("8+ removed legal voice %s: %v", choice, err)
			}
			if choice == "cartear" {
				// Ruling 2026-11-24 (#86 G1/G2): refusing opens the owner's
				// declaration instead of settling on the spot, even at 8+.
				if s.phase != "declaration" || s.declarer != s.beneficiado || s.table.AuctionClosed {
					t.Fatalf("refusing 8+ did not open the declaration: phase=%s", s.phase)
				}
				return
			}
			if choice != "curto" && !s.table.Auction.Settled() {
				t.Fatal("final choice did not settle")
			}
		})
	}
}

func TestFrustradoAtAnyBidScoresHundredAndSeventyFive(t *testing.T) {
	for _, bid := range king.Ladder {
		t.Run(bid.String(), func(t *testing.T) {
			s := silentPrice(t, bid.String())
			exhaustLiveOffers(t, s)
			if err := s.applyAuctionDecisionLocked(s.beneficiado, "frustrado"); err != nil {
				t.Fatal(err)
			}
			want := []int{75, 75, 75, 75}
			want[s.beneficiado] = 100
			if s.table.Contract != king.Frustrado || s.phase != PhaseHandEnd || !reflect.DeepEqual(s.table.Scores(), want) {
				t.Fatalf("frustrado: contract=%s phase=%s scores=%v", s.table.Contract, s.phase, s.table.Scores())
			}
			if len(eventsOfType(s, protocol.TTrickPlayed)) != 0 || len(s.table.Tricks) != 0 || len(s.table.Plays) != 0 || s.table.AuctionResult.Buyer != nil || s.table.AuctionResult.Bid != nil {
				t.Fatal("marked hand played cards or charged a buyer")
			}
			var closed protocol.AuctionClosed
			decode(t, eventsOfType(s, protocol.TAuctionClosed)[0].Payload, &closed)
			if !closed.Frustrated || closed.Contract != string(king.Frustrado) || closed.BeneficiadoChoice != "frustrado" || closed.Buyer != nil {
				t.Fatalf("settled contract not observable: %+v", closed)
			}
			if err := s.applyAuctionDecisionLocked(s.beneficiado, "curto"); err == nil {
				t.Fatal("settled hand reopened")
			}
		})
	}
}
