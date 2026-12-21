package king

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func orlaOpening(t testing.TB) orlaObservation {
	t.Helper()
	hand := make([]any, 13)
	for i := range hand {
		hand[i] = astraDeck[i].String()
	}
	view := map[string]any{"you": 1, "phase": "playing", "declarer": -1, "auction": map[string]any{"dono": 0}, "hand": hand, "contract": string(NoTricks), "trump": nil, "first_leader": 1, "history": []any{}, "trick": nil, "tricks_won": map[string]any{}}
	legal := map[string]any{"pass": false, "bid": []any{}, "play": append([]any(nil), hand...)}
	o, err := readOrla(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// orlaPrefix loads only the actor's hand and the public play history.
func orlaPrefix(t testing.TB, name string) (map[string]any, map[string]any, string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "orla", name))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		View  map[string]any `json:"view"`
		Legal map[string]any `json:"legal"`
		Want  string         `json:"want"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	return fixture.View, fixture.Legal, fixture.Want
}

func TestOrlaPlayPermutation(t *testing.T) {
	o := orlaOpening(t)
	q := &orlaSearch{seed: 491}
	first, err := q.play(&o)
	if err != nil {
		t.Fatal(err)
	}
	for i, j := 0, len(o.legal)-1; i < j; i, j = i+1, j-1 {
		o.legal[i], o.legal[j] = o.legal[j], o.legal[i]
		o.position.hand[i], o.position.hand[j] = o.position.hand[j], o.position.hand[i]
	}
	for _, search := range []*orlaSearch{q, {seed: 491}} {
		got, err := search.play(&o)
		if err != nil || got != first {
			t.Fatalf("permuted/restarted: got %v, %v; want %v", got, err, first)
		}
	}
}

func TestOrlaPlayRejectsIncompleteSingletonMenu(t *testing.T) {
	o := orlaOpening(t)
	o.legal = o.legal[:1]
	if _, err := (&orlaSearch{seed: 491}).play(&o); err == nil {
		t.Fatal("accepted an incomplete singleton menu")
	}
}

func TestOrlaUtilityLateHands(t *testing.T) {
	o := orlaObservation{hasContext: true, priorTotals: [4]int{-5, 10, 0, 10}}
	score := orlaOutcome{10, 0, -5, 0}
	for hand, tc := range []struct{ positive, tiedFirst float64 }{
		{10, 0}, {10, 0}, {10, 0}, {10, 0}, {10, 0}, {10, 0},
		{10, 0}, {15, 5}, {22, 13.5}, {35, 27.5},
	} {
		o.handIndex = hand
		if got := orlaUtility(&o, score, 0); got != tc.positive {
			t.Errorf("hand %d positive: got %v, want %v", hand+1, got, tc.positive)
		}
		if got := orlaUtility(&o, score, 1); got != tc.tiedFirst {
			t.Errorf("hand %d tied first: got %v, want %v", hand+1, got, tc.tiedFirst)
		}
		if got := orlaUtility(&o, score, 2); got != -5 {
			t.Errorf("hand %d negative: got %v, want -5", hand+1, got)
		}
	}
	o.hasContext = false
	if got := orlaUtility(&o, score, 0); got != 10 {
		t.Fatalf("missing context: got %v, want 10", got)
	}
	// Exactly zero is not a positive finish; four tied leaders split the
	// first-place bonus, including when all four totals are zero.
	o.hasContext, o.handIndex = true, 9
	o.priorTotals = [4]int{-10, 0, -5, -15}
	if got := orlaUtility(&o, orlaOutcome{10, 0, 5, 15}, 0); got != 11.25 {
		t.Fatalf("zero and four-way tie: got %v, want 11.25", got)
	}
}

func TestOrlaPairedRefinement(t *testing.T) {
	menu := uint64(3)
	var scores [52]float64
	var values [52][96]float64
	weights := make([]float64, 24)
	for i := range weights {
		weights[i] = 1.0 / 24
		values[0][i], values[1][i] = 100, 0
	}
	scores[0] = 100
	if orlaRefine(orlaState{kind: NoTricks}, menu, &scores, &values, weights) {
		t.Fatal("certain large paired difference should not refine")
	}
	if !orlaRefine(orlaState{kind: NoKingOfHearts, penalties: 1 << 37}, menu, &scores, &values, weights) || !orlaRefine(orlaState{kind: LastTwoTricks}, menu, &scores, &values, weights) {
		t.Fatal("high-risk contract must refine")
	}
	if !orlaRefine(orlaState{kind: FestaUp, trump: 2, trick: [4]uint8{0, 26}, length: 2}, menu, &scores, &values, weights) {
		t.Fatal("overruff threat must refine")
	}
	values[0][0] = 0
	if !orlaRefine(orlaState{kind: NoTricks}, menu, &scores, &values, weights) {
		t.Fatal("large loss tail must refine")
	}
	// Identical per-world outcomes are a paired tie, even with high variance
	// in the individual outcomes.
	for i := range weights {
		values[0][i], values[1][i] = float64(i*100), float64(i*100)
	}
	scores[0], scores[1] = 1150, 1150
	if !orlaRefine(orlaState{kind: NoTricks}, menu, &scores, &values, weights) {
		t.Fatal("paired tie should refine")
	}
}

func TestOrlaExactBatchMidTrick(t *testing.T) {
	for _, tc := range []struct {
		name       string
		hands      [4]uint64
		worlds     int64
		wantBatch  int
		wantLambda float64
	}{
		{"three cards each", [4]uint64{7, 7, 7, 7}, 20, 4, 0.65},
		{"one seat has four", [4]uint64{7, 7, 15, 15}, 20, 4, 0.35},
		{"one seat has six", [4]uint64{31, 31, 63, 63}, 20, 0, 0},
		{"unique four-card world", [4]uint64{7, 7, 15, 15}, 1, 1, 1},
		{"unique six-card world remains bounded", [4]uint64{31, 31, 63, 63}, 1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batch, lambda := orlaExactBatch(orlaState{hands: tc.hands}, tc.worlds)
			if batch != tc.wantBatch || lambda != tc.wantLambda {
				t.Fatalf("got (%d, %v), want (%d, %v)", batch, lambda, tc.wantBatch, tc.wantLambda)
			}
		})
	}
}

func TestOrlaRolloutNoAlloc(t *testing.T) {
	s := orlaState{kind: NoTricks, trump: 4}
	for i := 0; i < 52; i++ {
		s.hands[i%4] |= uint64(1) << i
	}
	if n := testing.AllocsPerRun(50, func() { _ = orlaRollout(s, [4]uint8{}) }); n != 0 {
		t.Fatalf("rollout allocations: %v", n)
	}
}

func BenchmarkOrlaPlay(b *testing.B) {
	o := orlaOpening(b)
	q := &orlaSearch{seed: 491}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := q.play(&o); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkOrlaRollout(b *testing.B) {
	s := orlaState{kind: NoTricks, trump: 4}
	for i := 0; i < 52; i++ {
		s.hands[i%4] |= uint64(1) << i
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = orlaRollout(s, [4]uint8{})
	}
}
