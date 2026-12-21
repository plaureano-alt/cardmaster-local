package king

import "testing"

func TestInferPolicyContractAuctionKinds(t *testing.T) {
	spades := Spades
	for _, tc := range []struct {
		name     string
		contract any
		trump    *Suit
		want     Contract
	}{
		{"free nulos", map[string]any{"owner": 0, "buyer": nil, "bid": "", "kind": "nulos"}, nil, FestaDown},
		{"live free nulos", map[string]any{"owner": 0, "buyer": nil, "bid": "", "kind": string(FestaDown)}, nil, FestaDown},
		{"live free sempas", map[string]any{"bid": "", "kind": string(FestaNoTrump)}, nil, FestaNoTrump},
		{"live free cartear", map[string]any{"bid": "", "kind": string(FestaUp)}, &spades, FestaUp},
		{"free sempas", map[string]any{"bid": "", "kind": "sempas"}, nil, FestaNoTrump},
		{"free cartear", map[string]any{"bid": "", "kind": "cartear"}, &spades, FestaUp},
		{"free nulos with trump", map[string]any{"bid": "", "kind": "nulos"}, &spades, FestaUp},
		{"bought nulos", map[string]any{"bid": "2-", "kind": "nulos"}, nil, FestaDown},
		{"bought nulos with trump", map[string]any{"bid": "2-"}, &spades, FestaDown},
		{"bought sempas", map[string]any{"bid": "2+", "kind": "sempas"}, nil, FestaNoTrump},
		{"bought cartear", map[string]any{"bid": "2+", "kind": "cartear"}, &spades, FestaUp},
		{"bid before kind", map[string]any{"bid": "2+", "kind": "nulos"}, nil, FestaNoTrump},
		{"missing kind", map[string]any{"bid": ""}, nil, FestaNoTrump},
		{"unknown kind with trump", map[string]any{"bid": "", "kind": "unknown"}, &spades, FestaUp},
		{"negative string", string(NoTricks), nil, NoTricks},
		{"missing contract", nil, nil, FestaNoTrump},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := inferPolicyContract(map[string]any{"contract": tc.contract}, tc.trump); got != tc.want {
				t.Errorf("inferPolicyContract = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUnsoldNulosLegacyPolicies(t *testing.T) {
	view := map[string]any{
		"phase": "playing", "you": 1, "trump": nil,
		"contract": map[string]any{"owner": 0, "buyer": nil, "bid": "", "kind": "nulos"},
		"hand":     []any{"AC", "2C"},
		"trick": map[string]any{"lead": 2, "plays": []any{
			map[string]any{"seat": 2, "card": "KC"},
			map[string]any{"seat": 3, "card": "QC"},
			map[string]any{"seat": 0, "card": "3C"},
		}},
	}
	if got := parsePolicyContext(view).contract; got != FestaDown {
		t.Fatalf("h0 policy context contract = %q, want %q", got, FestaDown)
	}
	legal := map[string]any{"play": []any{"AC", "2C"}}
	for _, kind := range []string{"nulos", string(FestaDown)} {
		view["contract"].(map[string]any)["kind"] = kind
		for _, tier := range []string{"h0", "h1"} {
			t.Run(kind+"/"+tier, func(t *testing.T) {
				bot, err := NewBotProvider().NewBot(tier, 1)
				if err != nil {
					t.Fatal(err)
				}
				move, err := bot.Decide(view, legal)
				if err != nil || move["play"] != "2C" {
					t.Fatalf("move = %v, err = %v; want losing 2C", move, err)
				}
			})
		}
	}

	// The same position remains positive in sempas.
	view["contract"].(map[string]any)["kind"] = string(FestaNoTrump)
	bot, err := NewBotProvider().NewBot("h1", 1)
	if err != nil {
		t.Fatal(err)
	}
	move, err := bot.Decide(view, legal)
	if err != nil || move["play"] != "AC" {
		t.Fatalf("sempas h1 move = %v, err = %v; want winning AC", move, err)
	}

	// On lead, h0 must use the nulos rule (lowest exit), not the sempas rule
	// (shortest suit first).
	view["contract"].(map[string]any)["kind"] = string(FestaDown)
	view["trick"] = map[string]any{"lead": 1, "plays": []any{}}
	cards := []Card{{Rank: Two, Suit: Clubs}, {Rank: Three, Suit: Clubs}, {Rank: Ace, Suit: Spades}}
	got, err := DecidePlayPolicyCard(PolicySafeLead, view, cards)
	if err != nil || got != cards[0] {
		t.Errorf("h0 lead = %v, err = %v; want %v", got, err, cards[0])
	}
}
