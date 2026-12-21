package king

import (
	"encoding/json"
	"testing"
)

// Gitea #86 G3: the EightPlusOffered gate reaches the owner's declaration.
func TestOwnerDeclarationNulosAfterEightPlusIsHardError(t *testing.T) {
	a := NewAuction(0)
	if err := a.Place(1, Bid{8, Up}); err != nil {
		t.Fatal(err)
	}
	if err := (OwnerDeclaration{Mode: DeclareNulos}).Validate(a); err == nil {
		t.Fatal("nulos after an 8+ offer must be illegal")
	}
	for _, d := range OwnerDeclarationMenu(a.EightPlusOffered) {
		if d["mode"] == DeclareNulos {
			t.Fatal("menu must not offer nulos after 8+")
		}
	}
	if err := (OwnerDeclaration{Mode: DeclareSuit, Suit: "S"}).Validate(a); err != nil {
		t.Fatalf("suit stays legal after 8+: %v", err)
	}
	b := NewAuction(0)
	if err := b.Place(1, Bid{7, Up}); err != nil {
		t.Fatal(err)
	}
	if err := (OwnerDeclaration{Mode: DeclareNulos}).Validate(b); err != nil {
		t.Fatalf("nulos without an 8+ is legal: %v", err)
	}
	if len(OwnerDeclarationMenu(false)) != 7 || len(OwnerDeclarationMenu(true)) != 6 {
		t.Fatal("menu sizes changed")
	}
}

func TestOwnerDeclarationRejectsMalformedPayloads(t *testing.T) {
	a := NewAuction(0)
	for _, d := range []OwnerDeclaration{
		{}, {Mode: "x"}, {Mode: DeclareSuit}, {Mode: DeclareSuit, Suit: "X"},
		{Mode: DeclareSuit, Suit: "H", Opener: "self"}, {Mode: DeclareNoTrump},
		{Mode: DeclareNoTrump, Opener: "right"}, {Mode: DeclareNoTrump, Opener: "self", Suit: "H"},
		{Mode: DeclareNulos, Suit: "H"},
	} {
		if d.Validate(a) == nil {
			t.Errorf("accepted %+v", d)
		}
	}
	var d OwnerDeclaration
	if json.Unmarshal([]byte(`{"mode":"suit","suit":"H","trump":"H"}`), &d) == nil {
		t.Fatal("unknown key accepted")
	}
}

// Ruling 2026-11-24 (#86 G1, option 3): the beneficiado may refuse ANY rung,
// 8+ .. 13+ included; only nulos is blocked after an 8+ (see the Settle pin).
func TestRefusableAtEveryRungIncludingEightPlusToThirteenPlus(t *testing.T) {
	for _, b := range Ladder {
		if !b.Refusable() {
			t.Errorf("%s must be refusable at any rung", b)
		}
		a := NewAuction(0)
		a.Best = &b
		if !a.RefusalLegal() {
			t.Errorf("%s: refusal must be legal at every close", b)
		}
	}
	if !NewAuction(0).RefusalLegal() {
		t.Fatal("no standing bid: nothing to forbid")
	}
}

// Every registered tier answers the owner menu with a member of it; a tier
// with no implementation is a loud error, never a silent pick.
func TestEveryBotTierDeclaresOnTheOwnerMenuWithDegradedInput(t *testing.T) {
	hand := []any{"2C", "3C", "4C", "5C", "6C", "7D", "8D", "9H", "10H", "JS", "QS", "KS", "AS"}
	view := map[string]any{"phase": "declaration", "you": 0, "declarer": 0, "hand": hand}
	for _, eight := range []bool{false, true} {
		menu := []any{}
		for _, d := range OwnerDeclarationMenu(eight) {
			menu = append(menu, d)
		}
		for _, tier := range []string{botTierH0, botTierH1, botTierBotGPT, botTierBotAstra} {
			bot, err := NewBotProvider().NewBot(tier, 3)
			if err != nil {
				t.Fatal(err)
			}
			reply, err := bot.Decide(view, map[string]any{"declare": menu})
			if err != nil {
				t.Fatalf("%s: %v", tier, err)
			}
			raw, _ := json.Marshal(reply["declare"])
			found := false
			for _, m := range menu {
				allowed, _ := json.Marshal(m)
				found = found || string(raw) == string(allowed)
			}
			if !found {
				t.Errorf("%s answered outside the menu: %s", tier, raw)
			}
			// Degraded inputs: short hand and empty menu are errors, never panics.
			if _, err := bot.Decide(map[string]any{"phase": "declaration", "hand": []any{"2C"}}, map[string]any{"declare": menu}); err == nil {
				t.Errorf("%s accepted a 1-card hand", tier)
			}
			if _, err := bot.Decide(view, map[string]any{"declare": []any{}}); err == nil {
				t.Errorf("%s accepted an empty menu", tier)
			}
		}
	}
	unknown := &botPlayer{tier: "ghost"}
	if _, err := unknown.Decide(view, map[string]any{"declare": []any{map[string]any{"mode": "nulos"}}}); err == nil {
		t.Fatal("unknown tier declared silently")
	}
}
