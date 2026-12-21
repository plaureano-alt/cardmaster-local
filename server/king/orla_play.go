package king

import (
	"fmt"
	"math/bits"
)

// play evaluates each legal root on the same sampled completions. Its random
// stream is derived from public evidence, not mutable player state.
func (q *orlaSearch) play(o *orlaObservation) (Card, error) {
	belief, err := newOrlaBelief(o)
	if err != nil {
		return Card{}, err
	}
	if belief.count <= 0 || len(o.legal) == 0 {
		return Card{}, fmt.Errorf("bot_orla: no legal completion or action")
	}
	if len(o.legal) == 1 {
		if _, _, err := belief.evidence(0); err != nil {
			return Card{}, err
		}
		return o.legal[0], nil
	}
	// Reserve complete common-world rounds for every root. No candidate is
	// compared against another using an unmatched sample prefix.
	const worlds = 144
	maxWorlds := (768 / len(o.legal) / 24) * 24
	if maxWorlds > worlds {
		maxWorlds = worlds
	}
	if maxWorlds < 24 {
		maxWorlds = 24
	}
	var ranks [worlds]int64
	var weights [worlds]float64
	var probabilities [worlds][4][4]float64
	seed := mixSeed(q.seed, int64(belief.own)^int64(belief.you)<<54)
	seed = mixSeed(seed, int64(o.position.first+4*o.owner))
	for _, c := range string(o.position.contract) + o.standingBid {
		seed = mixSeed(seed, int64(c))
	}
	if o.position.trump != nil {
		seed = mixSeed(seed, int64(suitOrderIndex(*o.position.trump)+1))
	}
	for _, c := range o.position.record {
		seed = mixSeed(seed, int64(astraIndex(c)+1))
	}
	for i := range ranks {
		ranks[i] = int64(uint64(mixSeed(seed, int64(i+1))) % uint64(belief.count))
	}
	if _, _, err := belief.posterior(ranks[:maxWorlds], weights[:maxWorlds], probabilities[:maxWorlds], false); err != nil {
		return Card{}, err
	}
	var roots [worlds]orlaState
	var styles [worlds][4]uint8
	root, err := orlaRoot(o)
	if err != nil {
		return Card{}, err
	}
	for i, rank := range ranks[:maxWorlds] {
		hands := belief.unrank(rank)
		for seat := range hands {
			for _, card := range o.position.played[seat] {
				hands[seat] |= astraBit(card)
			}
			for style, p := range probabilities[i][seat] {
				// A fixed independent variate per world and seat is common to roots.
				x := float64(uint64(mixSeed(seed, int64(1000+i*4+seat)))>>11) / (1 << 53)
				for j := 0; j < style; j++ {
					x -= probabilities[i][seat][j]
				}
				if x < p || style == 3 {
					styles[i][seat] = uint8(style)
					break
				}
			}
		}
		s := root
		s.hands = hands
		for _, c := range o.position.record {
			s = s.after(uint8(astraIndex(c)))
		}
		roots[i] = s
	}
	var menu uint64
	for _, card := range o.legal {
		menu |= astraBit(card)
	}
	if roots[0].legal() != menu {
		return Card{}, fmt.Errorf("bot_orla: legal menu mismatch")
	}
	var scores [52]float64
	// Only the first common batch is retained for refinement and exact correction.
	var values [52][96]float64
	var weightSum float64
	for i := 0; i < 24; i++ {
		weightSum += weights[i]
		for m := menu; m != 0; m &= m - 1 {
			card := uint8(bits.TrailingZeros64(m))
			out := orlaRollout(roots[i].after(card), styles[i])
			values[card][i] = orlaUtility(o, out, belief.you)
			scores[card] += weights[i] * values[card][i]
		}
	}
	for m := menu; m != 0; m &= m - 1 {
		scores[bits.TrailingZeros64(m)] /= weightSum
	}
	if maxWorlds > 24 && orlaRefine(roots[0], menu, &scores, &values, weights[:24]) {
		for m := menu; m != 0; m &= m - 1 {
			scores[bits.TrailingZeros64(m)] *= weightSum
		}
		for i := 24; i < maxWorlds; i++ {
			weightSum += weights[i]
			for m := menu; m != 0; m &= m - 1 {
				card := uint8(bits.TrailingZeros64(m))
				out := orlaRollout(roots[i].after(card), styles[i])
				scores[card] += weights[i] * orlaUtility(o, out, belief.you)
			}
		}
		for m := menu; m != 0; m &= m - 1 {
			scores[bits.TrailingZeros64(m)] /= weightSum
		}
	}
	// An exact correction is valid only when the entire common batch fits.
	// Never mix partial search results into the rollout estimates.
	if batch, lambda := orlaExactBatch(roots[0], belief.count); batch > 0 {
		var correction [52]float64
		var batchWeight float64
		// Maxⁿ must optimize each acting seat's match utility, not just apply
		// match bonuses after point-optimal continuations have been selected.
		oldUtility := q.utility
		q.utility = o
		defer func() { q.utility = oldUtility }()
		budget, oldCap := 32000, q.cap
		complete := true
		for i := 0; i < batch && complete; i++ {
			batchWeight += weights[i]
			for m := menu; m != 0; m &= m - 1 {
				card := uint8(bits.TrailingZeros64(m))
				child := roots[i].after(card)
				q.cap = budget
				exact, ok := q.solve(child)
				budget -= q.expansions
				if !ok || budget <= 0 {
					complete = false
					break
				}
				correction[card] += weights[i] * (orlaUtility(o, exact, belief.you) - values[card][i])
			}
		}
		q.cap = oldCap
		if complete && batchWeight > 0 {
			for m := menu; m != 0; m &= m - 1 {
				card := uint8(bits.TrailingZeros64(m))
				scores[card] += lambda * correction[card] / batchWeight
			}
		}
	}
	best := uint8(bits.TrailingZeros64(menu))
	for m := menu &^ (uint64(1) << best); m != 0; m &= m - 1 {
		card := uint8(bits.TrailingZeros64(m))
		if scores[card] > scores[best] {
			best = card
		}
	}
	return astraDeck[best], nil
}

// orlaExactBatch uses the largest remaining hand, including seats that have
// yet to play in the current trick, to select an atomic refinement batch.
func orlaExactBatch(s orlaState, worldCount int64) (int, float64) {
	remaining := 0
	for _, hand := range s.hands {
		if n := bits.OnesCount64(hand); n > remaining {
			remaining = n
		}
	}
	if remaining > 5 {
		return 0, 0
	}
	if worldCount == 1 {
		return 1, 1
	}
	if remaining <= 3 {
		return 4, 0.65
	}
	return 4, 0.35
}

// orlaRoot installs the public opener and actual award before replaying the
// prefix. A refused standing offer is evidence, not a transfer.
func orlaRoot(o *orlaObservation) (orlaState, error) {
	s := orlaState{
		leader: uint8(o.position.first), opener: uint8(o.position.first), owner: uint8(o.owner),
		kind: o.position.contract, trump: 4, buyer: 4,
		penalties: trickPenaltyMask(o.position.contract),
	}
	if o.position.trump != nil {
		s.trump = uint8(suitOrderIndex(*o.position.trump))
	}
	if o.declarer >= 0 {
		s.hasAward, s.declarer = true, uint8(o.declarer)
	}
	base := trickBase(o.position.contract, o.owner, nil)
	if o.buyer >= 0 && o.buyer == o.declarer && o.standingBid != "" {
		bid, err := astraBid(o.standingBid)
		if err != nil {
			return orlaState{}, err
		}
		buyer := o.buyer
		s.buyer, s.price = uint8(buyer), int16(bid.Points())
		base = trickBase(o.position.contract, o.owner, &AuctionResult{Buyer: &buyer, Bid: &bid})
	}
	for seat := range base {
		s.scores[seat] = int16(base[seat])
	}
	return s, nil
}

// orlaRefine uses paired differences, not independent-action variance. All
// roots remain in the next batch, including unpromising but dangerous leads.
func orlaRefine(state orlaState, menu uint64, scores *[52]float64, values *[52][96]float64, weights []float64) bool {
	if state.kind == LastTwoTricks || state.kind == NoKingOfHearts && state.penalties != 0 {
		return true
	}
	if state.kind == FestaUp && state.trump < 4 && state.length > 1 && state.trick[0]/13 != state.trump {
		for i := uint8(1); i < state.length; i++ {
			if state.trick[i]/13 == state.trump {
				return true // A ruff or overruff can change the whole trick.
			}
		}
	}
	for m := menu; m != 0; m &= m - 1 {
		card := bits.TrailingZeros64(m)
		for i := range weights {
			if scores[card]-values[card][i] >= 90 {
				return true
			}
		}
	}
	best := bits.TrailingZeros64(menu)
	for m := menu &^ (uint64(1) << best); m != 0; m &= m - 1 {
		card := bits.TrailingZeros64(m)
		if scores[card] > scores[best] {
			best = card
		}
	}
	var sum, squares float64
	for _, w := range weights {
		sum += w
		squares += w * w
	}
	for m := menu &^ (uint64(1) << best); m != 0; m &= m - 1 {
		card := bits.TrailingZeros64(m)
		delta := scores[best] - scores[card]
		var variance float64
		for i, w := range weights {
			d := values[best][i] - values[card][i] - delta
			variance += w * d * d / sum
		}
		if delta*delta <= 4*variance*squares/(sum*sum) {
			return true
		}
	}
	return false
}
