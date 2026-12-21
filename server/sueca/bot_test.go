package sueca

import "testing"

func TestBotProviderTiers(t *testing.T) {
	p := NewBotProvider()
	if _, err := p.NewBot(BotTierLegalFirst, 1); err != nil {
		t.Fatalf("h0: %v", err)
	}
	if _, err := p.NewBot(BotTierCaptureMax, 1); err != nil {
		t.Fatalf("h1: %v", err)
	}
	if _, err := p.NewBot(BotTierBotGPT, 1); err != nil {
		t.Fatalf("bot_gpts: %v", err)
	}
	if _, err := p.NewBot(BotTierASTRS, 1); err != nil {
		t.Fatalf("bot_astrs: %v", err)
	}
	if _, err := p.NewBot("x", 1); err == nil {
		t.Fatalf("expected unknown tier error")
	}
}

func TestLegalFirstBotPlaysFirstLegal(t *testing.T) {
	p := NewBotProvider()
	b, _ := p.NewBot(BotTierLegalFirst, 1)
	move, err := b.Decide(
		map[string]any{"you": 1, "trump": "S"},
		map[string]any{"play": []any{"2C", "AS"}},
	)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if move["play"] != "2C" {
		t.Fatalf("play=%v, want 2C", move["play"])
	}
}

func TestCaptureMaxBotChoosesWinningCapture(t *testing.T) {
	p := NewBotProvider()
	b, _ := p.NewBot(BotTierCaptureMax, 1)
	move, err := b.Decide(
		map[string]any{
			"you":   1,
			"trump": "S",
			"trick": map[string]any{
				"lead":  0,
				"plays": []any{map[string]any{"seat": 0, "card": "AC"}, map[string]any{"seat": 3, "card": "2C"}},
			},
		},
		map[string]any{"play": []any{"KC", "2S"}},
	)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	// 2S is trump and wins; KC follows suit but loses to AC.
	if move["play"] != "2S" {
		t.Fatalf("play=%v, want 2S", move["play"])
	}
}
