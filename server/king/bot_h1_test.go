package king

import (
	"testing"

	"cardmaster-local/server/plugin"
)

func newLiveBot(t *testing.T, tier string) plugin.BotPlayer {
	t.Helper()
	bot, err := NewBotProvider().NewBot(tier, 42)
	if err != nil {
		t.Fatalf("NewBot(%q) failed: %v", tier, err)
	}
	return bot
}

// TestH1ProviderTierContract checks the live tier contract and unknown-tier rejection.
func TestH1ProviderTierContract(t *testing.T) {
	provider := NewBotProvider()
	for _, tier := range []string{"h0", "h1"} {
		bot, err := provider.NewBot(tier, 42)
		if err != nil {
			t.Fatalf("NewBot(%q, 42) failed: %v", tier, err)
		}
		if bot == nil {
			t.Fatalf("NewBot(%q, 42) returned nil bot", tier)
		}
	}
	_, err := provider.NewBot("nope", 42)
	if err != plugin.ErrUnknownTier {
		t.Fatalf("NewBot(\"nope\", 42) should return ErrUnknownTier, got %v", err)
	}
}

// TestH1BidsHighestRungItSupports tests that live tiers bid the highest rung they support.
func TestH1BidsHighestRungItSupports(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		t.Run(tier, func(t *testing.T) {
			bot := newLiveBot(t, tier)
			view := map[string]any{
				"phase": "auction",
				"you":   1,
				"hand":  []any{"AC", "KC", "QC", "2C", "3C"},
				"auction": map[string]any{
					"current_bid": "",
				},
			}
			legal := map[string]any{"pass": true, "bid": []any{"1+"}}
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("Decide failed: %v", err)
			}
			if bid, ok := move["bid"].(string); !ok || bid != "1+" {
				t.Errorf("expected bid \"1+\", got %q", bid)
			}
		})
	}
}

// TestH1BidsPassWhenEstimateTooLow tests that live tiers pass when estimate is too low.
func TestH1BidsPassWhenEstimateTooLow(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		t.Run(tier, func(t *testing.T) {
			bot := newLiveBot(t, tier)
			view := map[string]any{
				"phase": "auction",
				"you":   1,
				"hand":  []any{"AC", "KC", "QC", "2C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S", "4S"},
				"auction": map[string]any{
					"current_bid": "1+",
				},
			}
			legal := map[string]any{"pass": true, "bid": []any{"2+", "3+"}}
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("Decide failed: %v", err)
			}
			if pass, ok := move["pass"].(bool); !ok || !pass {
				t.Errorf("expected pass true, got %v", move["pass"])
			}
		})
	}
}

// TestH1BeneficiadoAcceptsWithinEstimate tests donor acceptance for live tiers.
func TestH1BeneficiadoAcceptsWithinEstimate(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		t.Run(tier, func(t *testing.T) {
			bot := newLiveBot(t, tier)
			view := map[string]any{
				"phase":    "auction",
				"you":      1,
				"declarer": 1,
				"hand":     []any{"AC", "KC", "QC", "JC", "AD", "KD", "QD", "AH", "KH", "QH", "AS", "KS", "QS"},
				"auction": map[string]any{
					"current_bid": "2+",
				},
			}
			legal := map[string]any{"pass": true, "bid": []any{"2+"}}
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("Decide failed: %v", err)
			}
			if bid, ok := move["bid"].(string); !ok || bid != "2+" {
				t.Errorf("expected bid \"2+\" (repeating current_bid), got %v", move["bid"])
			}
		})
	}
}

// TestH1BeneficiadoRefusesAboveEstimate tests donor refusal for live tiers.
func TestH1BeneficiadoRefusesAboveEstimate(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		t.Run(tier, func(t *testing.T) {
			bot := newLiveBot(t, tier)
			view := map[string]any{
				"phase":    "auction",
				"you":      1,
				"declarer": 1,
				"hand":     []any{"2C", "3C", "4C", "5C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S", "4S"},
				"auction": map[string]any{
					"current_bid": "3+",
				},
			}
			legal := map[string]any{"pass": true, "bid": []any{"3+"}}
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("Decide failed: %v", err)
			}
			if pass, ok := move["pass"].(bool); !ok || !pass {
				t.Errorf("expected pass true, got %v", move["pass"])
			}
		})
	}
}

// TestH1EvaluatesDownTribute tests down-rung tribute choice for live tiers.
func TestH1EvaluatesDownTribute(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		t.Run(tier, func(t *testing.T) {
			bot := newLiveBot(t, tier)
			view := map[string]any{
				"phase": "auction",
				"you":   1,
				"hand":  []any{"AC", "KC", "QC", "2C", "3C", "4C", "5C", "6C", "7C", "8C", "9C", "10C", "JC"},
				"auction": map[string]any{
					"current_bid": "1+",
				},
			}
			legal := map[string]any{"pass": true, "bid": []any{"2+", "1-", "2-"}}
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("Decide failed: %v", err)
			}
			if bid, ok := move["bid"].(string); !ok || bid != "2-" {
				t.Errorf("expected bid \"2-\" (affordable nulos), got %q", bid)
			}
		})
	}
}

// TestH1EstimateTricks is a table-driven test for the estimateTricks formula.
func TestH1EstimateTricks(t *testing.T) {
	tests := []struct {
		hand   []any
		expect int
	}{
		{[]any{"AC", "KC", "QC", "2C", "3C"}, 1},
		{[]any{"AC", "KC", "2C", "3C", "4C", "5C"}, 2},
		{[]any{"AC", "KC", "9C", "8C"}, 0},
		{[]any{"2C", "3C", "4C", "5D", "6H"}, 0},
		{[]any{"AC", "KC", "QC", "2C", "3C", "4C", "2D", "3H"}, 4},
		{[]any{"AC", "KC", "9C", "2D", "3D", "4D", "5H", "6H"}, 1},
	}

	for _, tt := range tests {
		view := map[string]any{"hand": tt.hand}
		got := estimateTricks(view)
		if got != tt.expect {
			t.Errorf("hand %v: expected estimate %d, got %d", tt.hand, tt.expect, got)
		}
	}
}

// TestLiveTiersShareAuctionPolicy pins the new contract: live h0 and h1 auction decisions are identical.
func TestLiveTiersShareAuctionPolicy(t *testing.T) {
	view := map[string]any{
		"phase": "auction",
		"you":   1,
		"hand":  []any{"AC", "KC", "QC", "2C", "3C", "2D", "3D", "4D", "2H", "3H", "4H", "2S", "3S"},
		"auction": map[string]any{
			"current_bid": "1+",
		},
	}
	legal := map[string]any{"pass": true, "bid": []any{"2+", "3+", "4+"}}
	h0 := newLiveBot(t, "h0")
	h1 := newLiveBot(t, "h1")
	move0, err0 := h0.Decide(view, legal)
	move1, err1 := h1.Decide(view, legal)
	if err0 != nil || err1 != nil {
		t.Fatalf("auction errors h0=%v h1=%v", err0, err1)
	}
	if move0["bid"] != move1["bid"] || move0["pass"] != move1["pass"] {
		t.Fatalf("auction mismatch h0=%v h1=%v", move0, move1)
	}
}

// TestH1Deterministic tests that live tiers are deterministic on equal inputs.
func TestH1Deterministic(t *testing.T) {
	provider := NewBotProvider()
	view := map[string]any{
		"phase": "playing",
		"you":   1,
		"trick": map[string]any{
			"lead": 0,
			"plays": []any{
				map[string]any{"seat": 0, "card": "5C"},
			},
		},
		"trump":    "S",
		"contract": map[string]any{"owner": 1, "buyer": 1, "bid": "3+"},
		"tricks_won": map[string]any{
			"1": 0,
		},
	}
	legal := map[string]any{"play": []any{"2C", "7C", "KC", "AD", "QS"}}

	for _, tier := range []string{"h0", "h1"} {
		for i := 0; i < 20; i++ {
			bot1, _ := provider.NewBot(tier, 42)
			bot2, _ := provider.NewBot(tier, 123)
			move1, _ := bot1.Decide(view, legal)
			move2, _ := bot2.Decide(view, legal)
			if move1["play"] != move2["play"] {
				t.Fatalf("%s non-deterministic iteration %d: %v vs %v", tier, i, move1["play"], move2["play"])
			}
		}
	}
}

// TestH1HandlesViewWithoutNewKeys tests live tiers with h0-shaped views.
func TestH1HandlesViewWithoutNewKeys(t *testing.T) {
	view := map[string]any{
		"phase": "playing",
		"you":   1,
		"trick": map[string]any{
			"lead": 0,
			"plays": []any{
				map[string]any{"seat": 0, "card": "5C"},
			},
		},
		"trump": "S",
	}
	legal := map[string]any{"play": []any{"2C", "7C", "KC", "AD", "QS"}}

	for _, tier := range []string{"h0", "h1"} {
		t.Run(tier, func(t *testing.T) {
			bot := newLiveBot(t, tier)
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("Decide failed: %v", err)
			}
			if _, ok := move["play"].(string); !ok {
				t.Fatalf("expected play, got %v", move["play"])
			}
		})
	}
}

func TestLiveH1UsesDangerAvoiderPolicy(t *testing.T) {
	bot := newLiveBot(t, "h1")
	tests := []struct {
		name     string
		view     map[string]any
		legal    map[string]any
		wantPlay string
	}{
		{
			name: "following no_queens sheds queen when safe",
			view: map[string]any{
				"you":      1,
				"phase":    "playing",
				"contract": "no_queens",
				"trump":    nil,
				"trick": map[string]any{
					"lead": 0,
					"plays": []any{
						map[string]any{"seat": 0, "card": "AC"},
					},
				},
				"tricks_won": map[string]any{"0": 0, "1": 0, "2": 0, "3": 0},
			},
			legal:    map[string]any{"play": []any{"QC", "2C"}},
			wantPlay: "QC",
		},
		{
			name: "leading no_hearts avoids hearts when alternatives exist",
			view: map[string]any{
				"you":        0,
				"phase":      "playing",
				"contract":   "no_hearts",
				"trump":      nil,
				"trick":      nil,
				"tricks_won": map[string]any{"0": 0, "1": 0, "2": 0, "3": 0},
			},
			legal:    map[string]any{"play": []any{"2H", "4C", "9D", "AS", "3S"}},
			wantPlay: "4C",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			move, err := bot.Decide(tt.view, tt.legal)
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if got := move["play"]; got != tt.wantPlay {
				t.Fatalf("play=%v want %s", got, tt.wantPlay)
			}
		})
	}
}

func TestLiveH0UsesSafeLeadPolicy(t *testing.T) {
	bot := newLiveBot(t, "h0")
	tests := []struct {
		name     string
		view     map[string]any
		legal    map[string]any
		wantPlay string
	}{
		{
			name: "following void prefers weakest loser over trump",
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
			legal:    map[string]any{"play": []any{"AD", "QD", "2S", "5S"}},
			wantPlay: "QD",
		},
		{
			name: "leading no_hearts avoids hearts when alternatives exist",
			view: map[string]any{
				"you":        0,
				"phase":      "playing",
				"contract":   "no_hearts",
				"trump":      nil,
				"trick":      nil,
				"tricks_won": map[string]any{"0": 0, "1": 0, "2": 0, "3": 0},
			},
			legal:    map[string]any{"play": []any{"2H", "4C", "9D", "AS", "3S"}},
			wantPlay: "4C",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			move, err := bot.Decide(tt.view, tt.legal)
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if got := move["play"]; got != tt.wantPlay {
				t.Fatalf("play=%v want %s", got, tt.wantPlay)
			}
		})
	}
}

func TestLiveTiersRemainDeterministic(t *testing.T) {
	provider := NewBotProvider()
	view := map[string]any{
		"phase": "playing",
		"you":   1,
		"trick": map[string]any{
			"lead": 0,
			"plays": []any{
				map[string]any{"seat": 0, "card": "5C"},
			},
		},
		"trump": "S",
	}
	legal := map[string]any{"play": []any{"AD", "QD", "2S", "5S"}}
	for _, tier := range []string{"h0", "h1"} {
		botA, _ := provider.NewBot(tier, 42)
		botB, _ := provider.NewBot(tier, 123)
		moveA, errA := botA.Decide(view, legal)
		moveB, errB := botB.Decide(view, legal)
		if errA != nil || errB != nil {
			t.Fatalf("%s decide errs: %v / %v", tier, errA, errB)
		}
		if moveA["play"] != moveB["play"] {
			t.Fatalf("%s non-deterministic: %v vs %v", tier, moveA["play"], moveB["play"])
		}
	}
}
