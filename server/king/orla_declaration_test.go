package king

import (
	"reflect"
	"testing"
)

func TestOrlaDeclarationMatchSensitivity(t *testing.T) {
	var menu []any
	for _, item := range OwnerDeclarationMenu(false) {
		menu = append(menu, item)
	}
	view := map[string]any{
		"you": 0, "declarer": 0, "phase": "declaration",
		"hand":    []any{"QS", "6C", "2D", "7S", "8H", "9C", "JD", "KS", "8C", "3H", "3C", "10C", "10S"},
		"auction": map[string]any{"dono": 0, "eight_plus_offered": false},
	}
	legal := map[string]any{"declare": menu}
	pointOnly := map[string]any{"declare": map[string]any{"mode": DeclareSuit, "suit": "C"}}
	finalHand := map[string]any{"declare": map[string]any{"mode": DeclareNulos}}
	for _, tc := range []struct {
		handIndex int
		want      map[string]any
	}{{-1, pointOnly}, {6, pointOnly}, {9, finalHand}} {
		if tc.handIndex >= 0 {
			view["king_context_v1"] = map[string]any{"hand_index": tc.handIndex, "prior_totals": [4]int{-150, 100, 0, -100}, "speeches": []any{}}
		}
		got, err := orlaDeclaration(view, legal)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("hand index %d: got %v, %v; want %v", tc.handIndex, got, err, tc.want)
		}
	}
}

func TestOrlaDeclarationSoldContext(t *testing.T) {
	hand := make([]any, 13)
	for i := range hand {
		hand[i] = astraDeck[4*i].String()
	}
	var menu []any
	for _, suit := range []string{"C", "D", "H", "S"} {
		menu = append(menu, map[string]any{"trump": suit})
	}
	for _, opener := range []string{"self", "left"} {
		menu = append(menu, map[string]any{"trump": nil, "first_leader": opener})
	}
	auction := map[string]any{"dono": 0, "current_bid": "8+", "current_bidder": 1, "eight_plus_offered": true}
	award := map[string]any{"owner": 1, "buyer": 1, "bid": "8+"}
	view := map[string]any{
		"you": 1, "declarer": 1, "phase": "declaration", "hand": hand,
		"auction": auction, "contract": award,
		"king_context_v1": map[string]any{"hand_index": 8, "prior_totals": [4]int{-100, 0, 50, 50}, "speeches": []any{}},
	}
	legal := map[string]any{"set_trump": menu}
	if _, err := orlaDeclaration(view, legal); err != nil {
		t.Fatalf("sold declaration: %v", err)
	}
	award["buyer"] = 2
	if _, err := orlaDeclaration(view, legal); err == nil {
		t.Fatal("accepted conflicting buyer")
	}
	award["buyer"] = 1
	auction["current_bidder"] = 2
	if _, err := orlaDeclaration(view, legal); err == nil {
		t.Fatal("accepted conflicting standing bidder")
	}
	auction["current_bidder"] = 1
	view["king_context_v1"] = map[string]any{"hand_index": 10, "prior_totals": [4]int{}, "speeches": []any{}}
	if _, err := orlaDeclaration(view, legal); err == nil {
		t.Fatal("declaration accepted invalid match context")
	}
}

func TestOrlaDeclarationMenus(t *testing.T) {
	hand := make([]any, 13)
	for i := range hand {
		hand[i] = astraDeck[i*4].String()
	}
	view := map[string]any{"you": 0, "declarer": 0, "phase": "declaration", "hand": hand, "auction": map[string]any{"dono": 0, "eight_plus_offered": false}}
	for _, owner := range []bool{false, true} {
		key := "set_trump"
		menu := []any{}
		if owner {
			key = "declare"
			for _, item := range OwnerDeclarationMenu(false) {
				menu = append(menu, item)
			}
		} else {
			for _, suit := range []string{"C", "D", "H", "S"} {
				menu = append(menu, map[string]any{"trump": suit})
			}
			for _, opener := range []string{"self", "left"} {
				menu = append(menu, map[string]any{"trump": nil, "first_leader": opener})
			}
		}
		move, err := orlaDeclaration(view, map[string]any{key: menu})
		if err != nil {
			t.Fatal(err)
		}
		// A declaration is deterministic across provider seeds and recovery;
		// neither hand order nor an ignored field may change the result.
		for i, j := 0, len(hand)-1; i < j; i, j = i+1, j-1 {
			hand[i], hand[j] = hand[j], hand[i]
		}
		view["ignored"] = "public extension"
		for _, seed := range []int64{1, 492} {
			bot, err := NewBotProvider().NewBot(botTierOrla, seed)
			if err != nil {
				t.Fatal(err)
			}
			got, err := bot.Decide(view, map[string]any{key: menu})
			if err != nil || !reflect.DeepEqual(got, move) {
				t.Fatalf("seed %d: %v, want %v (%v)", seed, got, move, err)
			}
		}
		for i, j := 0, len(menu)-1; i < j; i, j = i+1, j-1 {
			menu[i], menu[j] = menu[j], menu[i]
		}
		repeat, err := orlaDeclaration(view, map[string]any{key: menu})
		if err != nil || !reflect.DeepEqual(move, repeat) {
			t.Fatalf("permutation: %v / %v (%v)", move, repeat, err)
		}
		if _, err := orlaDeclaration(view, map[string]any{key: menu[:len(menu)-1]}); err == nil {
			t.Fatal("incomplete menu accepted")
		}
	}
	view["auction"].(map[string]any)["eight_plus_offered"] = true
	var gated []any
	for _, item := range OwnerDeclarationMenu(true) {
		gated = append(gated, item)
	}
	if _, err := orlaDeclaration(view, map[string]any{"declare": gated}); err != nil {
		t.Fatal(err)
	}
	if _, err := orlaDeclaration(view, map[string]any{"declare": append(gated, map[string]any{"mode": DeclareNulos})}); err == nil {
		t.Fatal("gated nulos accepted")
	}
}
