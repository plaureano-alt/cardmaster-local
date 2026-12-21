package sueca

import (
	"math/bits"
	"math/rand"
	"testing"
)

func TestASTRSPairedCoverage(t *testing.T) {
	table := astrsLowRuffTable(t)
	view, _ := BotView(table, table.Turn, "playing")
	o, err := parseASTRS(view, astrsTestLegal(t, table))
	if err != nil {
		t.Fatal(err)
	}
	var b astrsBelief
	if err = buildASTRSBelief(&o, &b); err != nil {
		t.Fatal(err)
	}
	var w astrsWork
	if _, err = chooseASTRS(&o, &b, &w, 10); err != nil {
		t.Fatal(err)
	}
	expected := b.count
	if expected > 256 {
		expected = 256
	}
	for m := o.menu; m != 0; m &= m - 1 {
		id := bits.TrailingZeros64(m)
		if uint64(w.policyRows[id]) != expected {
			t.Fatalf("card %d covered %d/%d", id, w.policyRows[id], expected)
		}
	}
}

func TestASTRSWorldBudgetAndPairedRoots(t *testing.T) {
	// Walk real public states so that each budget is exercised with a legal
	// belief and at least two candidate actions, including exact enumeration.
	want := map[int]int{10: 256, 9: 256, 8: 256, 7: 256, 6: 256, 5: 256, 4: 256, 3: 256, 2: 256}
	seen := make(map[int]bool)
	for seed := int64(211); seed <= 213; seed++ {
		table, _ := NewTable(0)
		if err := table.StartHand(ShuffledDeck(rand.New(rand.NewSource(seed)))); err != nil {
			t.Fatal(err)
		}
		for table.HandResult() == nil {
			seat := table.Turn
			r := len(table.Hands[seat])
			moves, err := table.LegalMoves(seat)
			if err != nil {
				t.Fatal(err)
			}
			if worlds, ok := want[r]; ok && !seen[r] && len(moves) > 1 {
				view, err := BotView(table, seat, "playing")
				if err != nil {
					t.Fatal(err)
				}
				o, err := parseASTRS(view, astrsTestLegal(t, table))
				if err != nil {
					t.Fatal(err)
				}
				var belief astrsBelief
				if err := buildASTRSBelief(&o, &belief); err != nil {
					t.Fatal(err)
				}
				if r <= 2 && belief.count < uint64(worlds) {
					worlds = int(belief.count)
				}
				var work astrsWork
				choice, err := chooseASTRS(&o, &belief, &work, seed)
				if err != nil {
					t.Fatal(err)
				}
				if o.menu&(uint64(1)<<choice) == 0 {
					t.Fatalf("r=%d: illegal choice %d", r, choice)
				}
				for menu := o.menu; menu != 0; menu &= menu - 1 {
					id := bits.TrailingZeros64(menu)
					if int(work.policyRows[id]) != worlds {
						t.Fatalf("r=%d card=%d: %d worlds, want %d", r, id, work.policyRows[id], worlds)
					}
				}
				if r <= 2 && !work.ddComplete {
					t.Fatalf("r=%d: endgame DD corrections did not complete", r)
				}
				seen[r] = true
			}
			if err := table.Play(seat, moves[0]); err != nil {
				t.Fatal(err)
			}
		}
	}
	for r := range want {
		if !seen[r] {
			t.Errorf("no multi-action fixture for r=%d", r)
		}
	}
}

func TestASTRSNoFusionEntry(t *testing.T) {
	table := astrsLowRuffTable(t)
	s := testASTRSState(table)
	before := astrsProject(&s)
	// Hidden entry cards can be exchanged while the acting player sees the same hand.
	s.hand[0], s.hand[2] = s.hand[2], s.hand[0]
	after := astrsProject(&s)
	legal := legalMask(before.hand, before.table[0]/10)
	for seed := uint64(0); seed < 16; seed++ {
		if chooseASTRSLocal(before, legal, seed) != chooseASTRSLocal(after, legal, seed) {
			t.Fatal("partner used hidden entries")
		}
	}
}

func TestASTRSESSGuard(t *testing.T) {
	for _, tc := range []struct {
		weights []uint16
		want    bool
	}{
		{nil, false},
		{[]uint16{1, 1, 1, 1}, true},
		{[]uint16{1, 1, 0, 0}, true}, // Exactly half the batch.
		{[]uint16{2, 1, 0, 0}, false},
		{[]uint16{100, 0, 0, 0}, false},
		{[]uint16{0, 0}, false},
		{[]uint16{1024, 1024}, true},
		{[]uint16{1025, 1025}, false},
	} {
		if got := astrsWeightGuard(tc.weights); got != tc.want {
			t.Fatalf("ESS guard for %v: got %v, want %v", tc.weights, got, tc.want)
		}
	}
	table := astrsLowRuffTable(t)
	view, _ := BotView(table, table.Turn, "playing")
	o, err := parseASTRS(view, astrsTestLegal(t, table))
	if err != nil {
		t.Fatal(err)
	}
	var belief astrsBelief
	if err = buildASTRSBelief(&o, &belief); err != nil {
		t.Fatal(err)
	}
	var a, b astrsWork
	baseline, err := chooseASTRS(&o, &belief, &a, 20)
	if err != nil {
		t.Fatal(err)
	}
	b.softWeights = true
	b.weights[0] = 100
	rejected, err := chooseASTRS(&o, &belief, &b, 20)
	if err != nil {
		t.Fatal(err)
	}
	if rejected != baseline {
		t.Fatal("low ESS did not revert to uniform")
	}
}

func TestASTRSLiveHandAndRecovery(t *testing.T) {
	rng := rand.New(rand.NewSource(211))
	table, _ := NewTable(0)
	if err := table.StartHand(ShuffledDeck(rng)); err != nil {
		t.Fatal(err)
	}
	bot, _ := NewBotProvider().NewBot(BotTierASTRS, 19)
	for table.HandResult() == nil {
		view, err := BotView(table, table.Turn, "playing")
		if err != nil {
			t.Fatal(err)
		}
		legal := astrsTestLegal(t, table)
		a, err := bot.Decide(view, legal)
		if err != nil {
			t.Fatal(err)
		}
		recovered, _ := NewBotProvider().NewBot(BotTierASTRS, 19)
		b, err := recovered.Decide(view, legal)
		if err != nil {
			t.Fatal(err)
		}
		if a["play"] != b["play"] {
			t.Fatalf("recovery differs: %v %v", a, b)
		}
		c, err := ParseCard(a["play"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if err = table.Play(table.Turn, c); err != nil {
			t.Fatal(err)
		}
	}
}
