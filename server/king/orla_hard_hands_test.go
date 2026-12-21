package king

import "testing"

// These local tactical checks complement engine-parity and full-search tests.
func TestOrlaHardHands(t *testing.T) {
	for _, tc := range []struct {
		name        string
		kind        Contract
		hand, trick []string
		trump       uint8
		completed   uint8
		want        string
	}{
		{"no tricks high duck", NoTricks, []string{"2C", "QC"}, []string{"AC"}, 4, 0, "QC"},
		{"no tricks forced fourth unblock", NoTricks, []string{"AC", "KC"}, []string{"2C", "3C", "QC"}, 4, 0, "AC"},
		{"hearts exposed discard", NoHearts, []string{"AH", "2H"}, []string{"AC"}, 4, 0, "AH"},
		{"queen covered", NoQueens, []string{"QC", "2C"}, []string{"AC"}, 4, 0, "QC"},
		{"queen preserve on lead", NoQueens, []string{"QC", "2C"}, nil, 4, 0, "2C"},
		{"fourth avoids loading queen", NoQueens, []string{"QC", "AC"}, []string{"2C", "3C", "4C"}, 4, 0, "AC"},
		{"jack covered", NoKingsJacks, []string{"JC", "2C"}, []string{"QC"}, 4, 0, "JC"},
		{"king covered", NoKingsJacks, []string{"KC", "2C"}, []string{"AC"}, 4, 0, "KC"},
		{"fourth avoids loading jack", NoKingsJacks, []string{"JC", "AC"}, []string{"2C", "3C", "4C"}, 4, 0, "AC"},
		{"fourth avoids loading king", NoKingsJacks, []string{"KC", "AC"}, []string{"2C", "3C", "4C"}, 4, 0, "AC"},
		{"singleton king of hearts makes side exit", NoKingOfHearts, []string{"KH", "2C"}, nil, 4, 0, "2C"},
		{"singleton king of hearts forced discard", NoKingOfHearts, []string{"KH", "2C"}, []string{"2D"}, 4, 0, "KH"},
		{"doubleton king of hearts duck", NoKingOfHearts, []string{"KH", "2H"}, []string{"3H"}, 4, 0, "2H"},
		{"doubleton king of hearts shed", NoKingOfHearts, []string{"KH", "2H"}, []string{"AH"}, 4, 0, "KH"},
		{"doubleton king of hearts void", NoKingOfHearts, []string{"KH", "2H"}, []string{"3C"}, 4, 0, "KH"},
		{"king of hearts optional lead", NoKingOfHearts, []string{"KH", "2H"}, nil, 4, 0, "2H"},
		{"king of hearts elsewhere", NoKingOfHearts, []string{"AC", "2C"}, []string{"7C", "KH", "QC"}, 4, 0, "2C"},
		{"last two safe lead on eleventh", LastTwoTricks, []string{"AC", "2C", "2D"}, nil, 4, 10, "2D"},
		{"last two duck on twelfth", LastTwoTricks, []string{"AC", "2C"}, []string{"KC"}, 4, 11, "2C"},
		{"suited take cheaply", FestaUp, []string{"AC", "KC"}, []string{"QC"}, 2, 0, "KC"},
		{"suited preserve undertrump", FestaUp, []string{"2H", "AD"}, []string{"2C", "AH", "3C"}, 2, 0, "AD"},
		{"suited overruff", FestaUp, []string{"KH", "AD"}, []string{"2C", "QH", "3C"}, 2, 0, "KH"},
		{"suited discard long suit before undertrump", FestaUp, []string{"2H", "3D", "4D", "5D", "6D", "7D", "8D", "9D", "10D", "JD", "QD", "KD", "AD"}, []string{"2C", "AH", "3C"}, 2, 0, "3D"},
		{"no trump take cheaply", FestaNoTrump, []string{"AC", "KC"}, []string{"QC"}, 4, 0, "KC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := orlaActorView{kind: tc.kind, trump: tc.trump, completed: tc.completed, length: uint8(len(tc.trick))}
			for _, card := range tc.hand {
				v.hand |= uint64(1) << orlaTestCard(t, card)
			}
			for i, card := range tc.trick {
				v.trick[i] = orlaTestCard(t, card)
			}
			got := orlaPolicy(v, 1)
			if got != orlaTestCard(t, tc.want) {
				t.Fatalf("got %s, want %s", astraDeck[got], tc.want)
			}
		})
	}

	t.Run("avoid a master in an exhausted suit", func(t *testing.T) {
		v := orlaActorView{kind: NoTricks, trump: 4}
		v.hand = 1<<orlaTestCard(t, "2C") | 1<<orlaTestCard(t, "3D")
		v.played = (orlaSuitMask << 0) &^ v.hand
		if got := orlaPolicy(v, 1); got != orlaTestCard(t, "3D") {
			t.Fatalf("led exhausted 2C instead of a live exit: %s", astraDeck[got])
		}
	})

	t.Run("avoid a high lead into a known heart dump", func(t *testing.T) {
		v := orlaActorView{kind: NoHearts, trump: 4, actor: 0}
		v.hand = 1<<orlaTestCard(t, "KC") | 1<<orlaTestCard(t, "KD")
		v.voids[1] = 1 // the next seat cannot follow clubs
		if got := orlaPolicy(v, 1); got != orlaTestCard(t, "KD") {
			t.Fatalf("led into a public void: %s", astraDeck[got])
		}
	})

	t.Run("last-two public prefix and double trap", func(t *testing.T) {
		view, legal, want := orlaPrefix(t, "last_two_prefix.json")
		o, err := readOrla(view, legal)
		if err != nil || len(o.position.record) != 40 {
			t.Fatalf("invalid ten-trick prefix: %v", err)
		}
		// This legal completion proves that the eleventh-trick lead can
		// avoid both penalties, concede one, or take both. The fixture itself
		// contains only the actor's cards, not these private witness hands.
		s := orlaState{leader: 3, completed: 10, kind: LastTwoTricks, trump: 4}
		for seat, cards := range [4][]string{
			{"8D", "JD", "7H"}, {"10C", "JC", "JS"},
			{"4C", "3D", "6S"}, {"2C", "10D", "AS"},
		} {
			for _, card := range cards {
				s.hands[seat] |= uint64(1) << orlaTestCard(t, card)
			}
		}
		belief, err := newOrlaBelief(&o)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for rank := int64(0); rank < belief.count; rank++ {
			if belief.unrank(rank) == s.hands {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("score-tree witness is not a legal completion of the public prefix")
		}
		for card, score := range map[string]int16{"2C": -180, "10D": -90, "AS": 0} {
			out, ok := new(orlaSearch).solve(s.after(orlaTestCard(t, card)))
			if !ok || out[3] != score {
				t.Fatalf("lead %s: score %v (solved %v), want %d", card, out, ok, score)
			}
			// Independently score the same continuation with the production
			// Table oracle, not just the compact search kernel.
			table := &Table{Hands: make([][]Card, 4), Leader: 3, Contract: LastTwoTricks}
			for seat, mask := range s.hands {
				for index := 0; index < 52; index++ {
					if mask&(uint64(1)<<index) != 0 {
						table.Hands[seat] = append(table.Hands[seat], astraDeck[index])
					}
				}
			}
			table.Tricks = make([]Trick, 10) // the first ten score zero
			if err := table.playCard(3, astraDeck[orlaTestCard(t, card)]); err != nil {
				t.Fatal(err)
			}
			want, ok := exhaustiveOrla(table)
			if !ok || want != out {
				t.Fatalf("lead %s: Table oracle %v/%v, search %v", card, want, ok, out)
			}
		}
		search := &orlaSearch{seed: 491}
		first, err := search.play(&o)
		if err != nil || first.String() != want {
			t.Fatalf("prefix: got %v, %v; want %s", first, err, want)
		}
		for _, key := range []struct {
			m map[string]any
			k string
		}{{view, "hand"}, {legal, "play"}} {
			cards := key.m[key.k].([]any)
			for i, j := 0, len(cards)-1; i < j; i, j = i+1, j-1 {
				cards[i], cards[j] = cards[j], cards[i]
			}
		}
		view["ignored_private_hands"] = []any{"not observed by the actor"}
		o, err = readOrla(view, legal)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range []*orlaSearch{search, {seed: 491}} {
			got, err := q.play(&o)
			if err != nil || got != first {
				t.Fatalf("prefix permutation/restart: got %v, %v; want %v", got, err, first)
			}
		}
	})

	t.Run("NT self versus left opener", func(t *testing.T) {
		hand := []any{"AC", "KC", "AS", "2D", "3D", "4D", "5D", "6D", "7D", "8D", "9D", "10D", "JD"}
		for _, tc := range []struct {
			name            string
			auction, award  map[string]any
			declarer, buyer uint8
			price           int16
			want            string
		}{
			{"self", map[string]any{"dono": 3, "current_bid": "3+", "current_bidder": 0},
				map[string]any{"owner": 0, "buyer": 0, "bid": "3+", "kind": string(FestaNoTrump)}, 0, 0, 75, "AC"},
			{"left", map[string]any{"dono": 3},
				map[string]any{"owner": 3, "buyer": nil, "bid": "", "kind": string(FestaNoTrump)}, 3, 4, 0, "AS"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				view := map[string]any{
					"you": 0, "phase": "playing", "declarer": -1, "hand": hand,
					"auction": tc.auction, "contract": tc.award, "trump": nil,
					"first_leader": 0, "history": []any{}, "trick": nil, "tricks_won": map[string]any{},
				}
				o, err := readOrla(view, map[string]any{"pass": false, "bid": []any{}, "play": hand})
				if err != nil {
					t.Fatal(err)
				}
				s, err := orlaRoot(&o)
				if err != nil {
					t.Fatal(err)
				}
				for _, card := range hand {
					s.hands[0] |= uint64(1) << orlaTestCard(t, card.(string))
				}
				v := s.actorView()
				if v.opener != 0 || v.declarer != tc.declarer || v.buyer != tc.buyer || v.price != tc.price {
					t.Fatalf("lost NT opener/award: %+v", v)
				}
				if got := orlaPolicy(v, 1); got != orlaTestCard(t, tc.want) {
					t.Fatalf("got %s, want %s", astraDeck[got], tc.want)
				}
			})
		}
	})

	t.Run("8+ buyer keeps earning after eight tricks", func(t *testing.T) {
		hand := make([]any, 13)
		for i := range hand {
			hand[i] = astraDeck[i].String()
		}
		view := map[string]any{
			"you": 2, "phase": "playing", "declarer": -1, "hand": hand,
			"auction":  map[string]any{"dono": 0, "current_bid": "8+", "current_bidder": 1},
			"contract": map[string]any{"owner": 1, "buyer": 1, "bid": "8+", "kind": string(FestaUp)},
			"trump":    "H", "first_leader": 2, "history": []any{}, "trick": nil, "tricks_won": map[string]any{},
		}
		o, err := readOrla(view, map[string]any{"pass": false, "bid": []any{}, "play": hand})
		if err != nil {
			t.Fatal(err)
		}
		view["auction"].(map[string]any)["current_bidder"] = 3
		if _, err := readOrla(view, map[string]any{"pass": false, "bid": []any{}, "play": hand}); err == nil {
			t.Fatal("accepted a standing bidder different from the awarded buyer")
		}
		view["auction"].(map[string]any)["current_bidder"] = 1
		s, err := orlaRoot(&o)
		if err != nil || s.scores != [4]int16{200, -200, 0, 0} {
			t.Fatalf("8+ transfer: %+v, %v", s, err)
		}
		// Eight tricks have repaid the price; an opponent has led the tenth.
		s.completed, s.leader, s.length = 9, 0, 1
		s.scores = [4]int16{225, 0, 0, 0}
		s.trick[0] = orlaTestCard(t, "JC")
		for _, card := range []string{"QC", "2C", "2D", "2S"} {
			s.hands[1] |= uint64(1) << orlaTestCard(t, card)
		}
		s.hands[2] = uint64(1) << orlaTestCard(t, "3C")
		s.hands[3] = uint64(1) << orlaTestCard(t, "4C")
		v := s.actorView()
		if v.opener != 2 || v.declarer != 1 || v.buyer != 1 || v.owner != 0 || v.price != 200 || v.scores != s.scores || v.scores[v.actor] != 0 {
			t.Fatalf("lost public auction context: %+v", v)
		}
		if got := orlaPolicy(v, 1); got != orlaTestCard(t, "QC") {
			t.Fatalf("8+ buyer ducked a profitable extra trick: %s", astraDeck[got])
		} else {
			s = s.after(got).after(orlaTestCard(t, "3C")).after(orlaTestCard(t, "4C"))
			if s.scores[1] != 25 {
				t.Fatalf("ninth win after breaking even should add 25: %v", s.scores)
			}
		}
	})

	t.Run("bought versus free nulos", func(t *testing.T) {
		hand := make([]any, 13)
		for i := range hand {
			hand[i] = astraDeck[i].String()
		}
		for _, tc := range []struct {
			name              string
			declarer, buyer   int
			bid               string
			price, buyerScore int16
			wantBase          [4]int16
		}{
			{"bought", 1, 1, "2-", 150, 175, [4]int16{475, 175, 325, 325}},
			{"free after refusal", 0, 4, "", 0, 325, [4]int16{325, 325, 325, 325}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var buyer any
				if tc.buyer != 4 {
					buyer = tc.buyer
				}
				opener := (tc.declarer + 1) % 4
				view := map[string]any{
					"you": opener, "phase": "playing", "declarer": -1, "hand": hand,
					"auction":  map[string]any{"dono": 0, "current_bid": "2-", "current_bidder": 1},
					"contract": map[string]any{"owner": tc.declarer, "buyer": buyer, "bid": tc.bid, "kind": string(FestaDown)},
					"trump":    nil, "first_leader": opener, "history": []any{}, "trick": nil, "tricks_won": map[string]any{},
				}
				o, err := readOrla(view, map[string]any{"pass": false, "bid": []any{}, "play": hand})
				if err != nil {
					t.Fatal(err)
				}
				s, err := orlaRoot(&o)
				if err != nil || s.scores != tc.wantBase {
					t.Fatalf("nulos transfer: %v, %v; want %v", s.scores, err, tc.wantBase)
				}
				s.leader, s.length, s.trick[0] = 0, 1, orlaTestCard(t, "KC")
				s.hands[1] = uint64(1)<<orlaTestCard(t, "AC") | uint64(1)<<orlaTestCard(t, "2C")
				v := s.actorView()
				if v.buyer != uint8(tc.buyer) || v.owner != 0 || v.price != tc.price || v.scores != tc.wantBase || v.scores[v.actor] != tc.buyerScore {
					t.Fatalf("incorrect public award context: %+v", v)
				}
				if got := orlaPolicy(v, 1); got != orlaTestCard(t, "2C") {
					t.Fatalf("nulos must avoid the 75-point trick, got %s", astraDeck[got])
				}
			})
		}
	})
}
