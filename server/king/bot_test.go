// Unit tests for the King bot policies (server/king/bot.go).
package king

import (
	"fmt"
	"strings"
	"testing"

	"cardmaster-local/server/plugin"
)

// TestBotFlatHandPasses pins the absence of a trump advantage for both tiers.
func TestBotFlatHandPasses(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		t.Run(tier, func(t *testing.T) {
			bot, _ := NewBotProvider().NewBot(tier, 1)
			view := map[string]any{
				"phase": "auction", "you": 1,
				"hand": []any{"2C", "3C", "4C", "5C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S", "4S"},
			}
			bids := make([]any, len(Ladder))
			for i, bid := range Ladder {
				bids[i] = bid.String()
			}
			move, err := bot.Decide(view, map[string]any{"bid": bids, "pass": true})
			if err != nil || move["pass"] != true {
				t.Fatalf("flat hand = %v, %v; want pass", move, err)
			}
		})
	}
}

// TestBotFiveCardFitStops pins the point ceiling, including expensive down bids.
func TestBotFiveCardFitStops(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		for _, tc := range []struct{ current, want string }{
			{"", ""}, {"1+", ""}, {"5+", ""}, {"6+", ""}, {"7+", ""}, {"8+", ""},
		} {
			t.Run(tier+"/"+tc.current, func(t *testing.T) {
				bot, _ := NewBotProvider().NewBot(tier, 1)
				view := map[string]any{
					"phase": "auction", "you": 1,
					"hand":    []any{"QC", "2C", "3C", "4C", "5C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S"},
					"auction": map[string]any{"current_bid": tc.current},
				}
				bids := make([]any, len(Ladder))
				for i, bid := range Ladder {
					bids[i] = bid.String()
				}
				move, err := bot.Decide(view, map[string]any{"bid": bids, "pass": true})
				if err != nil {
					t.Fatal(err)
				}
				if tc.want == "" {
					if move["pass"] != true {
						t.Fatalf("queen-only fit cannot cover tribute, current %s: %v, want pass", tc.current, move)
					}
				} else if move["bid"] != tc.want {
					t.Fatalf("move = %v, want %s", move, tc.want)
				}
			})
		}
	}
}

// TestBotMediocreAuctionTranscript pins two real, disjoint hands below 8+.
func TestBotMediocreAuctionTranscript(t *testing.T) {
	for _, tc := range []struct {
		tiers [2]string
		want  string
	}{
		{[2]string{"h0", "h0"}, "1:pass 2:1+ "},
		{[2]string{"h0", "h1"}, "1:pass 2:1+ "},
		{[2]string{"h1", "h0"}, "1:pass 2:1+ "},
		{[2]string{"h1", "h1"}, "1:pass 2:1+ "},
	} {
		t.Run(tc.tiers[0]+"/"+tc.tiers[1], func(t *testing.T) {
			hands := [2][]any{
				{"QC", "2C", "3C", "4C", "5C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S"},
				{"KD", "5D", "6D", "7D", "8D", "6C", "7C", "8C", "5H", "6H", "7H", "4S", "5S"},
			}
			a := NewAuction(0)
			if err := a.PassBid(3); err != nil {
				t.Fatal(err)
			}
			transcript := ""
			for steps := 0; !a.Closed(); steps++ {
				if steps >= 20 {
					t.Fatal("auction failed to close")
				}
				seat := a.Current()
				bot, _ := NewBotProvider().NewBot(tc.tiers[seat-1], 1)
				bids := []any{}
				for _, bid := range Ladder {
					if a.BidAccepted(seat, bid) {
						bids = append(bids, bid.String())
					}
				}
				view := map[string]any{"phase": "auction", "you": seat, "hand": hands[seat-1],
					"auction": map[string]any{"current_bid": bidToken(a.Best)}}
				move, err := bot.Decide(view, map[string]any{"bid": bids, "pass": true})
				if err != nil {
					t.Fatal(err)
				}
				if token, ok := move["bid"].(string); ok {
					bid, err := ParseBid(token)
					if err != nil {
						t.Fatal(err)
					}
					if err := a.Place(seat, bid); err != nil {
						t.Fatal(err)
					}
					transcript += fmt.Sprintf("%d:%s ", seat, token)
				} else {
					if move["pass"] != true {
						t.Fatalf("not a bid or pass: %v", move)
					}
					if err := a.PassBid(seat); err != nil {
						t.Fatal(err)
					}
					transcript += fmt.Sprintf("%d:pass ", seat)
				}
			}
			if transcript != tc.want || bidToken(a.Best) != "1+" || a.EightPlusOffered {
				t.Fatalf("transcript %q, final %s, 8+ %v; want %q, 1+, false", transcript, bidToken(a.Best), a.EightPlusOffered, tc.want)
			}
		})
	}
}

// TestBotBeneficiadoComparesTribute tests the nulos opportunity cost, not bid tricks.
func TestBotBeneficiadoComparesTribute(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		for _, tc := range []struct {
			name, bid string
			hand      []any
			accept    bool
		}{
			{"short_nulos_175", "7+", []any{"2C", "3C", "4C", "5C", "6C", "2D", "3D", "4D", "5D", "2H", "3H", "4H", "5H"}, false},
			{"honours_25", "1+", []any{"AC", "KC", "QC", "JC", "AD", "KD", "QD", "AH", "KH", "QH", "AS", "KS", "QS"}, true},
			{"balanced_175", "7+", []any{"2C", "3C", "4C", "5C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S", "4S"}, true},
			{"fit_25", "1+", []any{"AC", "KC", "QC", "2C", "3C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S"}, false},
		} {
			t.Run(tier+"/"+tc.name, func(t *testing.T) {
				bot, _ := NewBotProvider().NewBot(tier, 1)
				view := map[string]any{"phase": "auction", "you": 0, "declarer": 0,
					"hand": tc.hand, "auction": map[string]any{"current_bid": tc.bid}}
				move, err := bot.Decide(view, map[string]any{"bid": []any{tc.bid}, "pass": true})
				if err != nil || tc.accept && move["bid"] != tc.bid || !tc.accept && move["pass"] != true {
					t.Fatalf("move = %v, %v, want accept %v", move, err, tc.accept)
				}
			})
		}
	}
}

// TestBotBeneficiadoMustAcceptEightPlus keeps forced acceptance outside hand strength.
func TestBotBeneficiadoMustAcceptEightPlus(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		for _, bid := range []string{"8+", "9+", "13+"} {
			t.Run(tier+"/"+bid, func(t *testing.T) {
				bot, _ := NewBotProvider().NewBot(tier, 1)
				view := map[string]any{"phase": "auction", "you": 0, "declarer": 0,
					"hand":    []any{"2C", "3C", "4C", "5C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S", "4S"},
					"auction": map[string]any{"current_bid": bid}}
				move, err := bot.Decide(view, map[string]any{"bid": []any{bid}, "pass": false})
				if err != nil || move["bid"] != bid {
					t.Fatalf("forced %s = %v, %v", bid, move, err)
				}
			})
		}
	}
}

// TestBotAuctionStrengthRungs pins honours, suit ties and the thirteen cap.
func TestBotAuctionStrengthRungs(t *testing.T) {
	for _, tc := range []struct {
		name, cards, want string
	}{
		{"flat_honours", "AC KC QC JC AD KD QD AH KH QH AS KS QS", "4+"},
		{"five_low", "2C 3C 4C 5C 6C 2D 3D 4D 2H 3H 4H 2S 3S", ""},
		{"five_queen", "QC 2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S", ""},
		{"five_honours", "AC KC QC 2C 3C 2D 3D 4D 2H 3H 4H 2S 3S", "2+"},
		{"tied_length", "2C 3C 4C 5C 6C AD KD QD 2D 3D 2H 3H 2S", "2+"},
		{"all_clubs", "AC KC QC JC 10C 9C 8C 7C 6C 5C 4C 3C 2C", "6+"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cards := []Card{}
			for _, token := range strings.Fields(tc.cards) {
				card, err := ParseCard(token)
				if err != nil {
					t.Fatal(err)
				}
				cards = append(cards, card)
			}
			if len(cards) != 13 {
				t.Fatalf("hand has %d cards", len(cards))
			}
			if got := bidToken(supportedAuctionBid(auctionHand{Cards: cards})); got != tc.want {
				t.Fatalf("ceiling = %s, want %s", got, tc.want)
			}
		})
	}
}

// TestBotProviderTierContract checks the tier contract: h0/h1 succeed, unknown fails.
func TestBotProviderTierContract(t *testing.T) {
	provider := NewBotProvider()

	for _, tier := range []string{"h0", "h1", "bot_gptk"} {
		bot, err := provider.NewBot(tier, 42)
		if err != nil {
			t.Fatalf("NewBot(%q, 42) failed: %v", tier, err)
		}
		if bot == nil {
			t.Fatalf("NewBot(%q, 42) returned nil bot", tier)
		}
	}

	// Invalid tier
	_, err := provider.NewBot("nope", 42)
	if err != plugin.ErrUnknownTier {
		t.Fatalf("NewBot(\"nope\", 42) should return ErrUnknownTier, got %v", err)
	}
}

// TestBotBidsAffordableRung pins the highest profitable legal rung.
func TestBotBidsAffordableRung(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	view := map[string]any{
		"phase": "auction",
		"you":   1,
		"hand":  []any{"AC", "KC", "QC", "2C", "3C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S"},
		"auction": map[string]any{
			"current_bid": "1+",
		},
	}
	legal := map[string]any{
		"pass": true,
		"bid":  []any{"2+", "3+", "4+"},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	if bid, ok := move["bid"].(string); !ok || bid != "2+" {
		t.Errorf("expected bid \"2+\", got %v", move["bid"])
	}
}

// TestBotPassesWhenLadderExhausted tests that the bot passes when the ladder is exhausted.
func TestBotPassesWhenLadderExhausted(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	view := map[string]any{
		"phase": "auction",
		"you":   1,
		"auction": map[string]any{
			"current_bid": "8+",
		},
	}
	legal := map[string]any{
		"pass": true,
		"bid":  []any{},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	if pass, ok := move["pass"].(bool); !ok || !pass {
		t.Errorf("expected pass true, got %v", move["pass"])
	}
}

// TestBotBeneficiadoAcceptsWinningRung tests that the beneficiado accepts by repeating the winning rung.
func TestBotBeneficiadoAcceptsWinningRung(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	view := map[string]any{
		"phase":    "auction",
		"you":      1,
		"declarer": 1,
		"hand":     []any{"AC", "KC", "QC", "JC", "AD", "KD", "QD", "AH", "KH", "QH", "AS", "KS", "QS"},
		"auction": map[string]any{
			"current_bid": "3+",
		},
	}
	legal := map[string]any{
		"pass": true,
		"bid":  []any{"3+"},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	if bid, ok := move["bid"].(string); !ok || bid != "3+" {
		t.Errorf("expected bid \"3+\", got %v", move["bid"])
	}
}

// TestBotBeneficiadoAcceptsByRepeating tests that the beneficiado repeats view.auction.current_bid,
// not legal.bid[0]. This test separates the policy from a buggy implementation that
// would return legal.bid[0] instead of current_bid.
func TestBotBeneficiadoAcceptsByRepeating(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	// Declarer is seat 1, current_bid is "2+", but legal lists ["3+","4+"].
	// The bot must answer "2+" (repeating current_bid from view), NOT "3+" (legal.bid[0]).
	view := map[string]any{
		"phase":    "auction",
		"you":      1,
		"declarer": 1,
		"hand":     []any{"AC", "KC", "QC", "JC", "AD", "KD", "QD", "AH", "KH", "QH", "AS", "KS", "QS"},
		"auction": map[string]any{
			"current_bid": "2+",
		},
	}
	legal := map[string]any{
		"pass": true,
		"bid":  []any{"3+", "4+"},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	if bid, ok := move["bid"].(string); !ok || bid != "2+" {
		t.Errorf("expected bid \"2+\" (repeating current_bid), got %v", move["bid"])
	}
}

// TestBotBeneficiadoRefusesSilentAuction tests that the beneficiado passes when there's no winning bid.
func TestBotBeneficiadoRefusesSilentAuction(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	view := map[string]any{
		"phase":    "auction",
		"you":      1,
		"declarer": 1,
		"hand":     []any{"AC", "KC", "QC", "JC", "AD", "KD", "QD", "AH", "KH", "QH", "AS", "KS", "QS"},
		"auction": map[string]any{
			"current_bid": nil,
		},
	}
	legal := map[string]any{
		"pass": true,
		"bid":  []any{},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	if pass, ok := move["pass"].(bool); !ok || !pass {
		t.Errorf("expected pass true, got %v", move["pass"])
	}
}

// TestBotPlayPolicy pins live h0 (safe_lead) with leading/following states.
func TestBotPlayPolicy(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	tests := []struct {
		name     string
		view     map[string]any
		legal    map[string]any
		wantPlay string
	}{
		{
			name: "following - lowest of led suit",
			view: map[string]any{
				"phase": "playing",
				"you":   1,
				"trick": map[string]any{
					"lead": 0,
					"plays": []any{
						map[string]any{"seat": 0, "card": "5C"},
					},
				},
				"trump": "S",
			},
			legal: map[string]any{
				"play": []any{"2C", "7C", "KC", "AD", "QS"},
			},
			wantPlay: "2C",
		},
		{
			name: "void of led suit - prefers weakest loser over trump",
			view: map[string]any{
				"phase": "playing",
				"you":   1,
				"trick": map[string]any{
					"lead": 0,
					"plays": []any{
						map[string]any{"seat": 0, "card": "5C"},
					},
				},
				"trump": "S",
			},
			legal: map[string]any{
				"play": []any{"AD", "QD", "2S", "5S"},
			},
			wantPlay: "QD",
		},
		{
			name: "leading - safest lead",
			view: map[string]any{
				"phase": "playing",
				"you":   0,
				// No trick or lead == you means leading
			},
			legal: map[string]any{
				"play": []any{"AD", "2C", "KC", "QS"},
			},
			wantPlay: "QS",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			move, err := bot.Decide(tt.view, tt.legal)
			if err != nil {
				t.Fatalf("Decide failed: %v", err)
			}

			if play, ok := move["play"].(string); !ok || play != tt.wantPlay {
				t.Errorf("expected play %q, got %q", tt.wantPlay, play)
			}
		})
	}
}

// TestBotReadsGoIntsNotFloats tests that the bot correctly handles Go int values.
func TestBotReadsGoIntsNotFloats(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	// Build view with Go ints exactly like buildBotView does
	view := map[string]any{
		"phase": "playing",
		"you":   1, // Go int, not float64
		"trick": map[string]any{
			"lead": 0, // Go int, not float64
			"plays": []any{
				map[string]any{"seat": 0, "card": "5C"},
			},
		},
		"trump": "S",
	}
	legal := map[string]any{
		"play": []any{"2C", "7C", "KC", "AD", "QS"},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	// Seat 1 is following (lead is 0), should play lowest club
	if play, ok := move["play"].(string); !ok || play != "2C" {
		t.Errorf("expected play \"2C\" (following), got %q", play)
	}
}

// TestBotPlayVoidWithTrump tests live h0 (safe_lead) when void with trumps.
func TestBotPlayVoidWithTrump(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	view := map[string]any{
		"phase": "playing",
		"you":   1,
		"trick": map[string]any{
			"lead": 0,
			"plays": []any{
				map[string]any{"seat": 0, "card": "5C"},
			},
		},
		"trump": "H",
	}
	legal := map[string]any{
		"play": []any{"AD", "QD", "2H", "5H", "8H"},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	// Seat 1 is void of clubs; safe_lead sheds weakest non-winner before trumping.
	if play, ok := move["play"].(string); !ok || play != "QD" {
		t.Errorf("expected play \"QD\" (weakest loser), got %q", play)
	}
}

// TestBotPlayLeadingWithSortedCards tests leading with cards that need sorting.
func TestBotPlayLeadingWithSortedCards(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	view := map[string]any{
		"phase": "playing",
		"you":   0,
	}
	legal := map[string]any{
		"play": []any{"AD", "KC", "QS", "2D", "5H", "8S"},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	// Seat 0 is leading; safe_lead selects lowest card from the safest short suit.
	if play, ok := move["play"].(string); !ok || play != "5H" {
		t.Errorf("expected play \"5H\" (safest lead), got %q", play)
	}
}

// TestBotAuctionWithDeclarerNotYou tests that non-declarer seats bid normally.
func TestBotAuctionWithDeclarerNotYou(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("h0", 42)
	if err != nil {
		t.Fatalf("NewBot failed: %v", err)
	}

	view := map[string]any{
		"phase":    "auction",
		"you":      1,
		"declarer": 2, // Not us
		"hand":     []any{"AC", "KC", "QC", "JC", "AD", "KD", "QD", "AH", "KH", "QH", "AS", "KS", "QS"},
		"auction": map[string]any{
			"current_bid": "3+",
		},
	}
	legal := map[string]any{
		"pass": true,
		"bid":  []any{"4+", "5+"},
	}

	move, err := bot.Decide(view, legal)
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}

	// We're not the declarer, so we should bid the next rung
	if bid, ok := move["bid"].(string); !ok || bid != "4+" {
		t.Errorf("expected bid \"4+\", got %v", move["bid"])
	}
}

// TestBotAuctionNoBidNoPassIsError pins the gate #16 debt: when NEITHER a bid
// nor a pass is legal, decideAuction must report errNoLegalBid instead of
// returning the illegal {"pass":true} the host's validation used to swallow.
// The legal-bid case that used to live here (and duplicated
// TestBotAuctionWithDeclarerNotYou) is covered there.
func TestBotAuctionNoBidNoPassIsError(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		provider := NewBotProvider()
		bot, err := provider.NewBot(tier, 42)
		if err != nil {
			t.Fatalf("NewBot(%s) failed: %v", tier, err)
		}

		view := map[string]any{
			"phase": "auction",
			"you":   1,
			"auction": map[string]any{
				"current_bid": "7+",
			},
		}
		// No rung outranks 7+ and pass is not offered: no legal move at all.
		legal := map[string]any{
			"pass": false,
			"bid":  []any{"7+"},
		}

		move, err := bot.Decide(view, legal)
		if err == nil {
			t.Fatalf("tier %s: Decide returned %v with no legal bid and no pass, want an error", tier, move)
		}
		if err != errNoLegalBid {
			t.Fatalf("tier %s: Decide error = %v, want %v", tier, err, errNoLegalBid)
		}
	}
}
