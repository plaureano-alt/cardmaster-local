package king

import (
	"math"
	"math/bits"
	"math/rand"
	"strings"
	"testing"
)

func smallOrlaBelief(t *testing.T) *orlaBelief {
	t.Helper()
	p := astraPosition{you: 0, seen: ^uint64(0) &^ ((1 << 6) - 1)}
	for s := 1; s < 4; s++ {
		p.played[s] = make([]Card, 11)
	}
	p.forbidden[1] = 1<<0 | 1<<1
	p.forbidden[2] = 1 << 5
	b, err := newOrlaBelief(&orlaObservation{position: p})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOrlaUnrank(t *testing.T) {
	b := smallOrlaBelief(t)
	seen := map[[4]uint64]bool{}
	for k := int64(0); k < b.count; k++ {
		h := b.unrank(k)
		if seen[h] {
			t.Fatalf("duplicate rank %d", k)
		}
		seen[h] = true
		if bits.OnesCount64(h[1]) != 2 || bits.OnesCount64(h[2]) != 2 || bits.OnesCount64(h[3]) != 2 || h[1]&3 != 0 || h[2]&(1<<5) != 0 || h[1]|h[2]|h[3] != (1<<6)-1 {
			t.Fatalf("invalid deal %v", h)
		}
	}
	brute := 0
	for a := uint64(0); a < 64; a++ {
		for c := uint64(0); c < 64; c++ {
			d := uint64(63) ^ a ^ c
			if a&c == 0 && a&d == 0 && c&d == 0 && bits.OnesCount64(a) == 2 && bits.OnesCount64(c) == 2 && bits.OnesCount64(d) == 2 && a&3 == 0 && c&(1<<5) == 0 {
				brute++
			}
		}
	}
	if int(b.count) != brute {
		t.Fatalf("DP %d brute %d", b.count, brute)
	}
	if allocs := testing.AllocsPerRun(100, func() { _ = b.unrank(0) }); allocs != 0 {
		t.Fatalf("draw allocs %v", allocs)
	}
}

func TestKingFollowHeartsSamplers(t *testing.T) {
	// Two club tricks make the heart lead legal. Seat 0 follows hearts but
	// may retain KH; seat 1 observes the current trick.
	hand := cardsToAny(gptkHand("JC 7D 8D 9D 10D JD QD KD AD 3S 4S"))
	view := map[string]any{
		"you": 1, "phase": "playing", "declarer": -1, "auction": map[string]any{"dono": 2},
		"contract": string(NoKingOfHearts), "trump": nil, "first_leader": 3, "hand": hand,
		"tricks_won": map[string]any{"3": 2},
		"history": []any{
			map[string]any{"lead": 3, "plays": []any{evidencePlay(3, "AC"), evidencePlay(0, "4C"), evidencePlay(1, "9C"), evidencePlay(2, "2C")}},
			map[string]any{"lead": 3, "plays": []any{evidencePlay(3, "KC"), evidencePlay(0, "5C"), evidencePlay(1, "10C"), evidencePlay(2, "3C")}},
		},
		"trick": map[string]any{"lead": 3, "plays": []any{evidencePlay(3, "2H"), evidencePlay(0, "3H")}},
	}
	obs, err := readOrla(view, map[string]any{"pass": false, "bid": []any{}, "play": hand})
	if err != nil {
		t.Fatal(err)
	}
	if obs.position.forbidden[0]&astraBit(KingOfHearts) != 0 {
		t.Fatal("following hearts forbade KH")
	}
	belief, err := newOrlaBelief(&obs)
	if err != nil {
		t.Fatal(err)
	}
	foundOrla, foundAstra := false, false
	rng := rand.New(rand.NewSource(523))
	for i := 0; i < 500; i++ {
		foundOrla = foundOrla || belief.unrank(rng.Int63n(belief.count))[0]&astraBit(KingOfHearts) != 0
		foundAstra = foundAstra || containsCard(belief.sampler.deal(&obs.position, rng)[0], KingOfHearts)
	}
	if !foundOrla || !foundAstra {
		t.Fatalf("KH samples: ORLA=%v ASTRA=%v", foundOrla, foundAstra)
	}
}

func TestOrlaEvidence(t *testing.T) {
	hand := make([]any, 13)
	for i := 0; i < 13; i++ {
		hand[i] = astraDeck[i].String()
	}
	view := map[string]any{"you": 1, "phase": "playing", "declarer": -1, "auction": map[string]any{"dono": 0}, "hand": hand, "contract": string(NoTricks), "trump": nil, "first_leader": 1, "history": []any{}, "trick": nil, "tricks_won": map[string]any{}}
	legal := map[string]any{"pass": false, "bid": []any{}, "play": hand}
	obs, err := readOrla(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	belief, err := newOrlaBelief(&obs)
	if err != nil || belief.count <= 0 {
		t.Fatalf("belief %v %v", belief, err)
	}
	legal["play"] = hand[:12]
	if _, err = readOrla(view, legal); err == nil {
		t.Fatal("incomplete menu accepted")
	}
	legal["play"] = hand
	view["king_context_v1"] = map[string]any{"hand_index": 10, "prior_totals": [4]int{}, "speeches": []any{}}
	if _, err = readOrla(view, legal); err == nil {
		t.Fatal("invalid context accepted")
	}
	view["king_context_v1"] = map[string]any{"hand_index": 0, "prior_totals": [4]int{}, "speeches": []any{}}
	if _, err = readOrla(view, legal); err != nil {
		t.Fatal(err)
	}
}

// evidenceHand chooses an addressed holding without any observed cards.
func evidenceHand(excluded map[string]bool, n int) []any {
	var hand []any
	for _, c := range astraDeck {
		if !excluded[c.String()] {
			hand = append(hand, c.String())
			if len(hand) == n {
				return hand
			}
		}
	}
	return hand
}

func evidencePlay(seat int, card string) any { return map[string]any{"seat": seat, "card": card} }

func TestOrlaEvidencePublicConstraints(t *testing.T) {
	t.Run("impossible-void-and-KH", func(t *testing.T) {
		// Seat 2 failed to follow clubs and did not dump KH; neither can
		// occur later in that seat's hand. The winner of trick one is seat 0.
		played := map[string]bool{"2C": true, "2D": true, "3C": true, "4C": true, "KH": true}
		hand := evidenceHand(played, 12)
		legalHand := make([]any, 0, len(hand))
		for _, card := range hand {
			if !strings.HasSuffix(card.(string), "H") {
				legalHand = append(legalHand, card)
			}
		}
		view := map[string]any{
			"you": 0, "phase": "playing", "declarer": -1, "auction": map[string]any{"dono": 0},
			"hand": hand, "contract": string(NoKingOfHearts), "trump": nil, "first_leader": 1,
			"history": []any{map[string]any{"lead": 1, "plays": []any{evidencePlay(1, "2C"), evidencePlay(2, "2D"), evidencePlay(3, "3C"), evidencePlay(0, "4C")}}},
			"trick":   nil, "tricks_won": map[string]any{"0": 1},
		}
		legal := map[string]any{"pass": false, "bid": []any{}, "play": legalHand}
		obs, err := readOrla(view, legal)
		if err != nil {
			t.Fatal(err)
		}
		belief, err := newOrlaBelief(&obs)
		if err != nil {
			t.Fatal(err)
		}
		for i := int64(0); i < 100; i++ {
			hands := belief.unrank((belief.count / 100) * i)
			if hands[2]&((orlaSuitMask)|(1<<37)) != 0 {
				t.Fatalf("void/KH contradiction in deal %v", hands)
			}
		}
		// A later club played by the same seat contradicts the earlier void.
		view["you"] = 3
		played["5C"], played["6C"], played["7C"] = true, true, true
		view["hand"] = evidenceHand(played, 12)
		view["trick"] = map[string]any{"lead": 0, "plays": []any{evidencePlay(0, "5C"), evidencePlay(1, "6C"), evidencePlay(2, "7C")}}
		if _, err := readOrla(view, legal); err == nil || !strings.Contains(err.Error(), "cannot hold") {
			t.Fatalf("accepted a card after its owner's void: %v", err)
		}
		view["trick"] = map[string]any{"lead": 0, "plays": []any{evidencePlay(0, "5C"), evidencePlay(1, "6C"), evidencePlay(2, "KH")}}
		if _, err := readOrla(view, legal); err == nil || !strings.Contains(err.Error(), "cannot hold") {
			t.Fatalf("accepted KH after compulsory discard was missed: %v", err)
		}
	})

	t.Run("buyer-versus-dono-and-nil-bid", func(t *testing.T) {
		hand := evidenceHand(nil, 13)
		view := map[string]any{"you": 3, "phase": "playing", "declarer": -1, "auction": map[string]any{"dono": 0, "current_bid": "8+", "current_bidder": 2},
			"hand": hand, "contract": map[string]any{"owner": 2, "buyer": 2, "bid": "8+", "kind": string(FestaNoTrump)},
			"trump": nil, "first_leader": 3, "history": []any{}, "trick": nil, "tricks_won": map[string]any{}}
		legal := map[string]any{"pass": false, "bid": []any{}, "play": hand}
		if _, err := readOrla(view, legal); err != nil {
			t.Fatalf("buyer is the award owner, not the dono: %v", err)
		}
		view["contract"].(map[string]any)["owner"] = 0
		if _, err := readOrla(view, legal); err == nil {
			t.Fatal("accepted dono as owner of another seat's purchase")
		}
		view["you"], view["first_leader"] = 1, 1
		view["auction"] = map[string]any{"dono": 0}
		award := map[string]any{"owner": 0, "buyer": nil, "bid": "", "kind": string(FestaDown)}
		view["contract"] = award
		obs, err := readOrla(view, legal)
		if err != nil || obs.position.contract != FestaDown {
			t.Fatalf("free nulos with nil trump: %v / %s", err, obs.position.contract)
		}
		award["kind"] = string(FestaNoTrump)
		obs, err = readOrla(view, legal)
		if err != nil || obs.position.contract != FestaNoTrump {
			t.Fatalf("sempas with nil trump: %v / %s", err, obs.position.contract)
		}
		award["kind"] = string(FestaUp)
		if _, err = readOrla(view, legal); err == nil {
			t.Fatal("accepted suited award with nil trump")
		}
	})
}

func TestOrlaEvidencePlayPosterior(t *testing.T) {
	hand := make([]any, 13)
	for i := range hand {
		hand[i] = astraDeck[13+i].String() // a legal discard on the club lead
	}
	view := map[string]any{"you": 2, "phase": "playing", "declarer": -1, "auction": map[string]any{"dono": 0},
		"hand": hand, "contract": string(NoTricks), "trump": nil, "first_leader": 1,
		"history": []any{}, "trick": map[string]any{"lead": 1, "plays": []any{evidencePlay(1, "AC")}}, "tricks_won": map[string]any{}}
	legal := map[string]any{"pass": false, "bid": []any{}, "play": hand}
	obs, err := readOrla(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	belief, err := newOrlaBelief(&obs)
	if err != nil {
		t.Fatal(err)
	}
	const n = 64
	var ranks [n]int64
	var weights [n]float64
	var styles [n][4][4]float64
	for i := range ranks {
		ranks[i] = (belief.count / n) * int64(i)
	}
	if _, _, err := belief.posterior(ranks[:], weights[:], styles[:], false); err != nil {
		t.Fatal(err)
	}
	min, max := weights[0], weights[0]
	for _, w := range weights {
		min, max = math.Min(min, w), math.Max(max, w)
	}
	if max-min < 1e-7 || styles[0][1] == orlaStylePrior {
		t.Fatalf("voluntary lead failed to update deal/style posterior: %g..%g %v", min, max, styles[0][1])
	}
	if styles[0][2] != orlaStylePrior {
		t.Fatal("acting seat's private action affected its style")
	}
	// Permuting the addressed hand and menu leaves the public information set
	// and every ranked posterior world unchanged.
	reversed := append([]any(nil), hand...)
	for i := 0; i < len(reversed)/2; i++ {
		reversed[i], reversed[len(reversed)-1-i] = reversed[len(reversed)-1-i], reversed[i]
	}
	view["hand"], legal["play"] = reversed, reversed
	otherObs, err := readOrla(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	other, err := newOrlaBelief(&otherObs)
	if err != nil {
		t.Fatal(err)
	}
	var otherWeights [n]float64
	if _, _, err := other.posterior(ranks[:], otherWeights[:], nil, false); err != nil || weights != otherWeights {
		t.Fatalf("hand ordering changed posterior: %v", err)
	}
	if allocs := testing.AllocsPerRun(10, func() {
		_, _, err = belief.posterior(ranks[:], weights[:], styles[:], false)
	}); err != nil || allocs != 0 {
		t.Fatalf("posterior per-draw allocations: %g, %v", allocs, err)
	}
}

func TestOrlaEvidencePosterior(t *testing.T) {
	hand := evidenceHand(nil, 13)
	view := map[string]any{"you": 3, "phase": "playing", "declarer": -1, "auction": map[string]any{"dono": 0, "current_bid": "8+", "current_bidder": 2},
		"hand": hand, "contract": map[string]any{"owner": 2, "buyer": 2, "bid": "8+", "kind": string(FestaNoTrump)},
		"trump": nil, "first_leader": 3, "history": []any{}, "trick": nil, "tricks_won": map[string]any{}}
	legal := map[string]any{"pass": false, "bid": []any{}, "play": hand}
	obs, err := readOrla(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	belief, err := newOrlaBelief(&obs)
	if err != nil || len(belief.bids) != 1 {
		t.Fatalf("standing bid fallback: %v / %v", belief, err)
	}
	const n = 128
	ranks, weights, uniform := make([]int64, n), make([]float64, n), make([]float64, n)
	styles := make([][4][4]float64, n)
	for i := range ranks {
		ranks[i] = (belief.count / n) * int64(i)
	}
	ess, scale, err := belief.posterior(ranks, weights, styles, false)
	if err != nil || ess < n/3 || scale <= 0 {
		t.Fatalf("posterior ESS=%g scale=%g err=%v", ess, scale, err)
	}
	min, max := weights[0], weights[0]
	for _, w := range weights {
		min, max = math.Min(min, w), math.Max(max, w)
	}
	if max-min < 1e-6 || styles[0][2] == orlaStylePrior || styles[0][3] != orlaStylePrior {
		t.Fatalf("auction evidence or own-action exclusion ineffective: range %g..%g styles %v", min, max, styles[0])
	}
	ess, scale, err = belief.posterior(ranks, uniform, styles, true)
	if err != nil || scale != 0 || math.Abs(ess-n) > 1e-8 {
		t.Fatalf("uniform switch ESS=%g scale=%g err=%v", ess, scale, err)
	}
	for i, w := range uniform {
		if math.Abs(w-1.0/n) > 1e-12 || styles[i][2] != orlaStylePrior {
			t.Fatal("uniform switch retained behavioral evidence")
		}
	}
	// A transcript supersedes the summary, and each actual bidder action is
	// counted only once. The seat-3 pass is our own and is not evidence.
	view["king_context_v1"] = map[string]any{"hand_index": 6, "prior_totals": [4]int{}, "speeches": []any{
		map[string]any{"seat": 1, "pass": true}, map[string]any{"seat": 2, "bid": "8+"},
		map[string]any{"seat": 3, "pass": true}, map[string]any{"seat": 0, "decision": "accept"},
	}}
	obs, err = readOrla(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	belief, err = newOrlaBelief(&obs)
	if err != nil || len(belief.bids) != 4 || !belief.bids[3].owner {
		t.Fatalf("transcript counted summary twice or omitted owner choice: %v, %v", belief, err)
	}
	if _, _, err := belief.posterior(ranks, weights, styles, false); err != nil || styles[0][0] == orlaStylePrior {
		t.Fatalf("owner's voluntary choice did not update its style: %v", err)
	}
	// Exaggerate a real voluntary event to exercise ESS shrinkage; repeating
	// one best world and the worst world gives a deterministic degenerate set.
	event := belief.bids[1]
	event.choice = 16                // the same public menu, with a hypothetical voluntary pass
	belief.observation.declarer = -1 // isolate that action's hand-dependent likelihood
	belief.bids = []orlaBidEvent{event}
	best, worst, bestLog, worstLog := ranks[0], ranks[0], math.Inf(-1), math.Inf(1)
	for _, rank := range ranks {
		a, _, err := belief.evidence(rank)
		if err != nil {
			t.Fatal(err)
		}
		var mixture float64
		for style := 0; style < 4; style++ {
			mixture += orlaStylePrior[style] * math.Exp(a[2][style])
		}
		if mixture > bestLog {
			best, bestLog = rank, mixture
		}
		if mixture < worstLog {
			worst, worstLog = rank, mixture
		}
	}
	if bestLog-worstLog < 1e-6 {
		t.Fatal("fixture did not vary bid likelihood")
	}
	for i := 0; i < 100; i++ {
		belief.bids = append(belief.bids, event)
	}
	for i := range ranks {
		ranks[i] = worst
	}
	ranks[0] = best
	ess, scale, err = belief.posterior(ranks, weights, styles, false)
	if err != nil || scale <= 0 || scale >= 1 || ess < n/3 {
		t.Fatalf("ESS fallback did not temper: ESS=%g scale=%g err=%v likelihoods=%g..%g", ess, scale, err, worstLog, bestLog)
	}
	var sum float64
	for _, w := range weights {
		if w <= 0 {
			t.Fatal("feasible world lost positive mass")
		}
		sum += w
	}
	if math.Abs(sum-1) > 1e-10 {
		t.Fatalf("weights sum to %g", sum)
	}
}

func BenchmarkOrlaDraw(b *testing.B) {
	p := astraPosition{you: 2, first: 1, contract: NoTricks}
	for _, card := range astraDeck[13:26] {
		p.hand = append(p.hand, card)
		p.seen |= astraBit(card)
	}
	ace := astraDeck[12]
	p.record = []Card{ace}
	p.played[1] = []Card{ace}
	p.seen |= astraBit(ace)
	belief, err := newOrlaBelief(&orlaObservation{position: p, legal: p.hand, declarer: -1})
	if err != nil {
		b.Fatal(err)
	}
	var ranks [1]int64
	var weights [1]float64
	var styles [1][4][4]float64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ranks[0] = int64(i) % belief.count
		if _, _, err := belief.posterior(ranks[:], weights[:], styles[:], false); err != nil {
			b.Fatal(err)
		}
	}
}
