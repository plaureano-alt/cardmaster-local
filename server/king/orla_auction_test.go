package king

import (
	"reflect"
	"testing"
)

func orlaAuctionView(a *Auction, owner, you int) (map[string]any, map[string]any) {
	hand := make([]any, 13)
	for i := range hand {
		hand[i] = astraDeck[i].String()
	}
	active := make([]any, 0, 3)
	for _, s := range a.Active() {
		active = append(active, s)
	}
	raw := map[string]any{"dono": owner, "active_bidders": active, "current_bid": nil, "eight_plus_offered": a.EightPlusOffered, "after_curto": a.AfterCurto, "eight_or_nulos_pending": a.EightOrNulosPending}
	if a.Best != nil {
		raw["current_bid"] = a.Best.String()
		raw["current_bidder"] = *a.Leader
	}
	view := map[string]any{"you": you, "declarer": -1, "phase": "auction", "auction": raw, "hand": hand}
	menu := []any{}
	for _, bid := range Ladder {
		if a.BidAccepted(you, bid) {
			menu = append(menu, bid.String())
		}
	}
	return view, map[string]any{"pass": true, "bid": menu, "play": []any{}}
}

func TestOrlaAuctionMatchSensitivity(t *testing.T) {
	a := NewAuction(0)
	for i := 0; i < 3; i++ {
		if err := a.PassBid(a.Current()); err != nil {
			t.Fatal(err)
		}
	}
	view, _ := orlaAuctionView(a, 0, 0)
	view["declarer"] = 0
	view["hand"] = []any{"9S", "3H", "QD", "6H", "3C", "7S", "6D", "4C", "JH", "10C", "8D", "QC", "AD"}
	legal := map[string]any{"auction_decision": []any{"frustrado", "cartear", "nulos"}}
	for _, tc := range []struct {
		handIndex int
		want      string
	}{{-1, "frustrado"}, {6, "frustrado"}, {9, "nulos"}} {
		if tc.handIndex >= 0 {
			view["king_context_v1"] = map[string]any{"hand_index": tc.handIndex, "prior_totals": [4]int{-150, 100, 0, -100}, "speeches": []any{}}
		}
		got, err := orlaAuction(view, legal, 491)
		if err != nil || got["auction_decision"] != tc.want {
			t.Errorf("hand index %d: got %v, %v; want %s", tc.handIndex, got, err, tc.want)
		}
	}
}

func TestOrlaAuctionTree(t *testing.T) {
	t.Run("public transcript fixes the speaker", func(t *testing.T) {
		a := NewAuction(0)
		if err := a.Place(1, Bid{3, Up}); err != nil {
			t.Fatal(err)
		}
		v, l := orlaAuctionView(a, 0, 2)
		ctx := map[string]any{"hand_index": 7, "prior_totals": [4]int{}, "speeches": []any{map[string]any{"seat": 1, "bid": "3+"}}}
		v["king_context_v1"] = ctx
		if _, err := orlaAuction(v, l, 491); err != nil {
			t.Fatalf("valid transcript: %v", err)
		}
		wrongTurn, wrongMenu := orlaAuctionView(a, 0, 3)
		wrongTurn["king_context_v1"] = ctx
		if _, err := orlaAuction(wrongTurn, wrongMenu, 491); err == nil {
			t.Fatal("accepted a speaker other than the replayed current bidder")
		}
		ctx["speeches"] = []any{map[string]any{"seat": 3, "bid": "3+"}}
		if _, err := orlaAuction(v, l, 491); err == nil {
			t.Fatal("accepted an impossible public speech order")
		}
	})
	t.Run("third bidder after two passes", func(t *testing.T) {
		a := NewAuction(0)
		_ = a.PassBid(1)
		_ = a.PassBid(2)
		v, l := orlaAuctionView(a, 0, 3)
		v["king_context_v1"] = map[string]any{"hand_index": 6, "prior_totals": [4]int{}, "speeches": []any{
			map[string]any{"seat": 1, "pass": true}, map[string]any{"seat": 2, "pass": true},
		}}
		if _, err := orlaAuction(v, l, 491); err != nil {
			t.Fatalf("third bidder must still speak: %v", err)
		}
	})
	t.Run("public match context", func(t *testing.T) {
		a := NewAuction(0)
		v, l := orlaAuctionView(a, 0, a.Current())
		v["king_context_v1"] = map[string]any{"hand_index": 8, "prior_totals": [4]int{-100, 0, 50, 50}, "speeches": []any{}}
		if _, err := orlaAuction(v, l, 491); err != nil {
			t.Fatalf("valid match context: %v", err)
		}
		v["king_context_v1"] = map[string]any{"hand_index": 10, "prior_totals": [4]int{}, "speeches": []any{}}
		if _, err := orlaAuction(v, l, 491); err == nil {
			t.Fatal("auction accepted invalid match context")
		}
	})
	for owner := 0; owner < 4; owner++ {
		a := NewAuction(owner)
		you := a.Current()
		v, l := orlaAuctionView(a, owner, you)
		move, err := orlaAuction(v, l, 491)
		if err != nil {
			t.Fatal(err)
		}
		if bid, ok := move["bid"].(string); ok {
			b, err := ParseBid(bid)
			if err != nil || !a.BidAccepted(you, b) {
				t.Fatalf("illegal move: %v", move)
			}
		} else if move["pass"] != true {
			t.Fatalf("bad move: %v", move)
		}
		repeat, err := orlaAuction(v, l, 491)
		if err != nil || !reflect.DeepEqual(move, repeat) {
			t.Fatalf("restart: %v %v %v", move, repeat, err)
		}
		bad := map[string]any{"pass": true, "bid": l["bid"].([]any)[1:]}
		if _, err := orlaAuction(v, bad, 491); err == nil {
			t.Fatal("incomplete menu accepted")
		}
	}
	// Every standing rung and each owner rotation must expose exactly the
	// engine's bidder menu, including a pass-only response to 13+.
	for owner := 0; owner < 4; owner++ {
		for _, bid := range Ladder {
			a := NewAuction(owner)
			if err := a.Place(a.Current(), bid); err != nil {
				t.Fatal(err)
			}
			you := a.Current()
			v, l := orlaAuctionView(a, owner, you)
			move, err := orlaAuction(v, l, 491)
			if err != nil {
				t.Fatalf("owner %d standing %s: %v", owner, bid, err)
			}
			if token, ok := move["bid"].(string); ok {
				chosen, err := ParseBid(token)
				if err != nil || !a.BidAccepted(you, chosen) {
					t.Fatalf("owner %d standing %s: illegal %v", owner, bid, move)
				}
			} else if move["pass"] != true {
				t.Fatalf("owner %d standing %s: illegal %v", owner, bid, move)
			}
		}
	}
	// A bidder earlier in the owner's speech order can prefer an equal price.
	for _, tc := range []struct{ standing, preference Bid }{
		{Bid{3, Up}, Bid{3, Up}}, {Bid{3, Up}, Bid{1, Down}},
		{Bid{6, Up}, Bid{2, Down}}, {Bid{3, Down}, Bid{9, Up}},
	} {
		a := NewAuction(0)
		if err := a.Place(1, Bid{1, Up}); err != nil {
			t.Fatal(err)
		}
		if err := a.Place(2, tc.standing); err != nil {
			t.Fatal(err)
		}
		if err := a.PassBid(3); err != nil {
			t.Fatal(err)
		}
		if a.Current() != 1 || !a.BidAccepted(1, tc.preference) {
			t.Fatalf("missing preference %s over %s", tc.preference, tc.standing)
		}
		v, l := orlaAuctionView(a, 0, 1)
		if _, err := orlaAuction(v, l, 491); err != nil {
			t.Fatalf("preference %s over %s: %v", tc.preference, tc.standing, err)
		}
	}
	t.Run("repeated curto expires the offer", func(t *testing.T) {
		a := NewAuction(0)
		for _, step := range []func() error{
			func() error { return a.Place(1, Bid{2, Up}) },
			func() error { return a.PassBid(2) },
			func() error { return a.PassBid(3) },
			a.Curto,
			func() error { return a.Place(1, Bid{3, Up}) },
			a.Curto,
		} {
			if err := step(); err != nil {
				t.Fatal(err)
			}
		}
		speeches := []any{
			map[string]any{"seat": 1, "bid": "2+"}, map[string]any{"seat": 2, "pass": true},
			map[string]any{"seat": 3, "pass": true}, map[string]any{"seat": 0, "curto": true},
			map[string]any{"seat": 1, "bid": "3+"}, map[string]any{"seat": 0, "curto": true},
		}
		context := map[string]any{"hand_index": 7, "prior_totals": [4]int{}, "speeches": speeches}
		v, l := orlaAuctionView(a, 0, 1)
		v["king_context_v1"] = context
		if _, err := orlaAuction(v, l, 491); err != nil {
			t.Fatalf("repeated curto: %v", err)
		}
		if err := a.PassBid(1); err != nil {
			t.Fatal(err)
		}
		context["speeches"] = append(speeches, map[string]any{"seat": 1, "pass": true})
		v, _ = orlaAuctionView(a, 0, 0)
		v["declarer"], v["king_context_v1"] = 0, context
		l = map[string]any{"auction_decision": []any{"frustrado", "cartear", "nulos"}}
		if _, err := orlaAuction(v, l, 491); err != nil {
			t.Fatalf("expired offer: %v", err)
		}
	})
	t.Run("13+ curto is pass only", func(t *testing.T) {
		a := NewAuction(0)
		_ = a.Place(1, Bid{13, Up})
		_ = a.PassBid(2)
		_ = a.PassBid(3)
		_ = a.Curto()
		v, l := orlaAuctionView(a, 0, 1)
		v["king_context_v1"] = map[string]any{"hand_index": 8, "prior_totals": [4]int{}, "speeches": []any{
			map[string]any{"seat": 1, "bid": "13+"}, map[string]any{"seat": 2, "pass": true},
			map[string]any{"seat": 3, "pass": true}, map[string]any{"seat": 0, "curto": true},
		}}
		move, err := orlaAuction(v, l, 491)
		if err != nil || move["pass"] != true || len(l["bid"].([]any)) != 0 {
			t.Fatalf("13+ curto: %v, %v", move, err)
		}
	})
	a := NewAuction(0)
	if err := a.Place(1, Bid{3, Down}); err != nil {
		t.Fatal(err)
	}
	if err := a.PassBid(2); err != nil {
		t.Fatal(err)
	}
	if err := a.PassBid(3); err != nil {
		t.Fatal(err)
	}
	if err := a.EightOrNulos(); err != nil {
		t.Fatal(err)
	}
	v, l := orlaAuctionView(a, 0, 1)
	v["king_context_v1"] = map[string]any{"hand_index": 7, "prior_totals": [4]int{}, "speeches": []any{
		map[string]any{"seat": 1, "bid": "3-"}, map[string]any{"seat": 2, "pass": true},
		map[string]any{"seat": 3, "pass": true}, map[string]any{"seat": 0, "ultimatum": true},
	}}
	if got := l["bid"].([]any)[0]; got != "10+" {
		t.Fatalf("ultimatum floor: %v", got)
	}
	if _, err := orlaAuction(v, l, 491); err != nil {
		t.Fatal(err)
	}
	if err := a.PassBid(1); err != nil {
		t.Fatal(err)
	}
	var hands [4]uint64
	for i := 0; i < 52; i++ {
		hands[i%4] |= uint64(1) << i
	}
	w := newOrlaAuctionWorld(hands, 0)
	forced, err := w.finish(a)
	want, _ := w.ownerVoice(a, "nulos")
	if err != nil || forced != want {
		t.Fatalf("forced free nulos: %v %v", forced, err)
	}
}

func TestOrlaPushOrFold(t *testing.T) {
	// A speculative push earns 30 when covered and loses 90 when stuck.
	// At 75% coverage the mean gain is zero; sampling uncertainty makes
	// even a small positive gain insufficient. A certain gain is acceptable.
	for _, tc := range []struct {
		name     string
		gain, sq float64
		n        int
		wantPush bool
	}{
		{"break even", 0, 3*30*30 + 90*90, 4, false},
		{"thin edge", 30, 4*30*30 + 90*90, 5, false},
		{"certain gain", 120, 4 * 30 * 30, 4, true},
		{"certain loss", -120, 4 * 30 * 30, 4, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := orlaPushMargin(tc.gain, tc.sq, tc.n) < tc.gain; got != tc.wantPush {
				t.Fatalf("push eligibility = %v, want %v", got, tc.wantPush)
			}
		})
	}
	uniform := orlaWeightedPushMargin(0, 2700, 0.25)
	if uniform != orlaPushMargin(0, 10800, 4)/4 {
		t.Fatal("weighted and unweighted paired errors differ on uniform worlds")
	}
	if orlaWeightedPushMargin(0, 2700, 0.625) <= uniform {
		t.Fatal("concentrated posterior must have a larger uncertainty margin")
	}
	// Owner receives gross tricks plus price, not just the price or a fixed
	// quarter of the pot. Bought nulos has the 325-point base and 75 slope.
	e := BidEvaluation{Candidates: []ContractEstimate{
		{Contract: FestaUp, Take: 75},
		{Contract: FestaNoTrump, Take: 75},
		{Contract: FestaDown, Take: 100},
	}}
	if got := orlaSaleEstimate(e, Bid{4, Up}); got != 175 {
		t.Fatalf("owner up sale: %v", got)
	}
	if got := orlaSaleEstimate(e, Bid{2, Down}); got != 250 {
		t.Fatalf("owner down sale: %v", got)
	}
	var hands [4]uint64
	for i := 0; i < 52; i++ {
		hands[i%4] |= uint64(1) << i
	}
	w := newOrlaAuctionWorld(hands, 0)
	bid := Bid{4, Up}
	gross := w.leaf(1, nil)
	sale := w.leaf(1, &bid)
	if sale[1] != gross[1]-100 || sale[0] != gross[0]+100 || sale[2] != gross[2] || sale[3] != gross[3] {
		t.Fatalf("sale transfer: gross %v sale %v", gross, sale)
	}
	down := Bid{2, Down}
	bought := w.leaf(1, &down)
	free := w.leaf(0, &down)
	var total int
	for _, score := range bought {
		total += int(score)
	}
	if total != MaoTotal {
		t.Fatalf("nulos sale total: %d", total)
	}
	total = 0
	for _, score := range free {
		total += int(score)
	}
	if total != MaoTotal {
		t.Fatalf("free nulos total: %d", total)
	}
}
