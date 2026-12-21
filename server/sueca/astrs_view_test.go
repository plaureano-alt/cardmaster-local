package sueca

import (
	"encoding/json"
	"math"
	"math/bits"
	"math/rand"
	"reflect"
	"testing"
)

func astrsTestLegal(t *testing.T, table *Table) map[string]any {
	t.Helper()
	cards, err := table.LegalMoves(table.Turn)
	if err != nil {
		t.Fatal(err)
	}
	menu := make([]any, 0, len(cards))
	for _, c := range cards {
		menu = append(menu, c.String())
	}
	return map[string]any{"play": menu}
}

func TestASTRSViewMatchesLive(t *testing.T) {
	for dealer := 0; dealer < 4; dealer++ {
		for _, choice := range []string{PorBaixo, PorCima} {
			rng := rand.New(rand.NewSource(int64(101 + dealer)))
			table, _ := NewTable(dealer)
			table.Risks = [2]int{3, 2}
			if err := table.StartHandWithChoice(ShuffledDeck(rng), choice); err != nil {
				t.Fatal(err)
			}
			for table.HandResult() == nil {
				view, _ := BotView(table, table.Turn, "playing")
				legal := astrsTestLegal(t, table)
				o, err := parseASTRS(view, legal)
				if err != nil {
					t.Fatalf("dealer %d trick %d current %d: %v", dealer, len(table.Tricks), len(table.Current), err)
				}
				var b astrsBelief
				if err := buildASTRSBelief(&o, &b); err != nil {
					t.Fatal(err)
				}
				for _, rank := range []uint64{0, b.count - 1} {
					deal := b.unrank(rank)
					if deal[table.Turn] != o.hand {
						t.Fatal("own hand changed")
					}
					seen := o.played
					for seat, hand := range deal {
						if seen&hand != 0 || bits.OnesCount64(hand) != int(o.left[seat]) {
							t.Fatal("invalid deal capacities or duplicate card")
						}
						for suit := 0; suit < 4; suit++ {
							if o.void[seat]&(1<<suit) != 0 && hand&(uint64(0x3ff)<<(10*suit)) != 0 {
								t.Fatal("deal violates void")
							}
						}
						seen |= hand
					}
					if seen != (uint64(1)<<40)-1 {
						t.Fatal("deal does not cover deck")
					}
					if o.turned < 40 && deal[dealer]&(uint64(1)<<o.turned) == 0 {
						t.Fatal("exposed card not held by dealer")
					}
				}
				if view["dealer"] != dealer || view["risks_total"] != ([2]int{3, 2}) {
					t.Fatal("missing public context")
				}
				moves, _ := table.LegalMoves(table.Turn)
				if err := table.Play(table.Turn, moves[rng.Intn(len(moves))]); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestASTRSPinAndCurrentVoids(t *testing.T) {
	table, _ := NewTable(0)
	_ = table.StartHand(FullDeck())
	for i := 0; i < 3; i++ {
		moves, _ := table.LegalMoves(table.Turn)
		if err := table.Play(table.Turn, moves[0]); err != nil {
			t.Fatal(err)
		}
	}
	view, _ := BotView(table, table.Turn, "playing")
	o, err := parseASTRS(view, astrsTestLegal(t, table))
	if err != nil {
		t.Fatal(err)
	}
	if o.turned == 40 || o.dealer != o.you || o.hand&(uint64(1)<<o.turned) == 0 {
		t.Fatal("own pin not retained")
	}
	if o.void[1]&1 == 0 || o.void[2]&1 == 0 {
		t.Fatal("current show-outs not recorded")
	}
	var belief astrsBelief
	if err := buildASTRSBelief(&o, &belief); err != nil {
		t.Fatal(err)
	}
	if belief.unrank(0)[0] != o.hand {
		t.Fatal("own pin placed twice")
	}
	// Native and JSON-decoded views must describe the same observation.
	raw, _ := json.Marshal(view)
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	jsonObs, err := parseASTRS(decoded, astrsTestLegal(t, table))
	if err != nil || jsonObs != o {
		t.Fatalf("JSON observation: %v", err)
	}
}

func TestASTRSHiddenPermutation(t *testing.T) {
	table, _ := NewTable(0)
	_ = table.StartHand(FullDeck())
	other := *table
	for i := range other.Hands {
		other.Hands[i] = append([]Card(nil), table.Hands[i]...)
	}
	// Seat 3 acts first; exchange two unseen non-turned cards.
	other.Hands[1][0], other.Hands[2][0] = other.Hands[2][0], other.Hands[1][0]
	v1, _ := BotView(table, 3, "playing")
	v2, _ := BotView(&other, 3, "playing")
	v2["private_bogus"] = other.Hands
	l1, l2 := astrsTestLegal(t, table), astrsTestLegal(t, &other)
	o1, e1 := parseASTRS(v1, l1)
	o2, e2 := parseASTRS(v2, l2)
	if e1 != nil || e2 != nil || !reflect.DeepEqual(o1, o2) {
		t.Fatalf("observations differ: %v %v", e1, e2)
	}
	var b1, b2 astrsBelief
	if buildASTRSBelief(&o1, &b1) != nil || buildASTRSBelief(&o2, &b2) != nil || b1.count != b2.count || b1.unrank(b1.count/2) != b2.unrank(b2.count/2) {
		t.Fatal("hidden permutation influenced belief")
	}
}

func TestASTRSRejectsImpossiblePrefix(t *testing.T) {
	table, _ := NewTable(0)
	_ = table.StartHand(FullDeck())
	for _, tc := range []struct {
		key   string
		value any
	}{{"you", nil}, {"you", 0.5}, {"you", math.NaN()}, {"you", math.Inf(1)}, {"you", math.MaxFloat64}, {"dealer", nil}, {"dealer", math.MaxFloat64}, {"risks_total", []any{3.1, 0}}, {"risks_total", []any{0, math.MaxFloat64}}, {"history", nil}, {"trump_card", "2C"}} {
		v, _ := BotView(table, table.Turn, "playing")
		v[tc.key] = tc.value
		if _, err := parseASTRS(v, astrsTestLegal(t, table)); err == nil {
			t.Fatalf("accepted bad %s=%v", tc.key, tc.value)
		}
	}
	v, _ := BotView(table, table.Turn, "playing")
	legal := astrsTestLegal(t, table)
	legal["play"] = []any{}
	if _, err := parseASTRS(v, legal); err == nil {
		t.Fatal("accepted incomplete menu")
	}
}

func TestASTRSRejectsCorruptTrick(t *testing.T) {
	table, _ := NewTable(2)
	_ = table.StartHand(FullDeck())
	for len(table.Tricks) == 0 {
		moves, _ := table.LegalMoves(table.Turn)
		if err := table.Play(table.Turn, moves[0]); err != nil {
			t.Fatal(err)
		}
	}
	for _, field := range []string{"lead", "winner", "seat", "duplicate"} {
		view, _ := BotView(table, table.Turn, "playing")
		trick := view["history"].([]any)[0].(map[string]any)
		plays := trick["plays"].([]any)
		switch field {
		case "lead":
			trick["lead"] = (trick["lead"].(int) + 1) % 4
		case "winner":
			trick["winner"] = (trick["winner"].(int) + 1) % 4
		case "seat":
			delete(plays[0].(map[string]any), "seat")
		case "duplicate":
			plays[1].(map[string]any)["card"] = plays[0].(map[string]any)["card"]
		}
		if _, err := parseASTRS(view, astrsTestLegal(t, table)); err == nil {
			t.Fatalf("accepted corrupt %s", field)
		}
	}
}

func TestASTRSBeliefConstraints(t *testing.T) {
	var o astrsObs
	o.you, o.dealer, o.turned = 0, 0, 40
	o.hand = (uint64(1) << 10) - 1
	o.left = [4]uint8{10, 10, 10, 10}
	var b astrsBelief
	if err := buildASTRSBelief(&o, &b); err != nil {
		t.Fatal(err)
	}
	if b.count != 5550996791340 {
		t.Fatalf("unconstrained count %d", b.count)
	}
	// Every card has a domain, but only seat 1 can receive any of them.
	o.hand = 0
	o.played = ((uint64(1) << 40) - 1) &^ 7
	o.left = [4]uint8{0, 1, 1, 1}
	o.void[2], o.void[3] = 1, 1
	if err := buildASTRSBelief(&o, &b); err == nil {
		t.Fatal("accepted Hall-infeasible domains")
	}
}

func TestASTRSBeliefRejectsContradictoryPin(t *testing.T) {
	base := astrsObs{you: 0, dealer: 1, trump: 0, turned: 0,
		hand: ((uint64(1) << 10) - 1) << 10, left: [4]uint8{10, 10, 10, 10}}
	var b astrsBelief
	if err := buildASTRSBelief(&base, &b); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func(*astrsObs)
	}{
		{"void", func(o *astrsObs) { o.void[o.dealer] = 1 }},
		{"wrong suit", func(o *astrsObs) { o.trump = 2 }},
		{"already played", func(o *astrsObs) { o.played |= 1 }},
		{"wrong holder", func(o *astrsObs) { o.hand |= 1 }},
		{"missing own pin", func(o *astrsObs) { o.dealer = o.you }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := base
			tc.edit(&o)
			if err := buildASTRSBelief(&o, &b); err == nil {
				t.Fatal("accepted contradictory exposed card")
			}
		})
	}
}

type astrsTestWords struct{ calls int }

func (r *astrsTestWords) Uint64() uint64 {
	r.calls++
	if r.calls == 1 {
		return 1
	} // Below the rejection threshold for six.
	return 4
}

func TestASTRSUnrankBijection(t *testing.T) {
	// Three unknown cards, each with one remaining slot.
	var o astrsObs
	o.you = 0
	o.dealer = 0
	o.turned = 40
	o.left = [4]uint8{0, 1, 1, 1}
	o.played = ((uint64(1) << 40) - 1) &^ 7
	var b astrsBelief
	if err := buildASTRSBelief(&o, &b); err != nil {
		t.Fatal(err)
	}
	if b.count != 6 {
		t.Fatalf("count %d", b.count)
	}
	seen := map[[4]uint64]bool{}
	for k := uint64(0); k < b.count; k++ {
		deal := b.unrank(k)
		if seen[deal] {
			t.Fatal("duplicate")
		}
		seen[deal] = true
	}
	var words astrsTestWords
	if got := b.sample(&words); words.calls != 2 || got != b.unrank(4) {
		t.Fatal("biased rejection sampling")
	}
}
