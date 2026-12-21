package sueca

import (
	"fmt"
	"math/bits"
)

type astrsRNG uint64

func (r *astrsRNG) Uint64() uint64 {
	*r += 0x9e3779b97f4a7c15
	z := uint64(*r)
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// below samples a belief rank without modulo bias or an escaping interface.
func (r *astrsRNG) below(count uint64) uint64 {
	threshold := -count % count
	x := r.Uint64()
	for x < threshold {
		x = r.Uint64()
	}
	return x % count
}

// astrsDecisionSeed folds canonical public fields in a fixed tagged order.
func astrsDecisionSeed(o *astrsObs, seed int64) int64 {
	h := mixSeed(seed, 0x415354525331)
	fold := func(x uint64) { h = mixSeed(h, int64(x)) }
	fold(o.hand)
	fold(o.played)
	fold(o.trace)
	fold(uint64(o.you) | uint64(o.dealer)<<8 | uint64(o.trump)<<16 | uint64(o.turned)<<24)
	fold(uint64(o.lead) | uint64(o.n)<<8 | uint64(o.best)<<16 | uint64(o.pot)<<24)
	for _, x := range o.table {
		fold(uint64(x))
	}
	for _, x := range o.void {
		fold(uint64(x))
	}
	for _, x := range o.pts {
		fold(uint64(x))
	}
	for _, x := range o.won {
		fold(uint64(x))
	}
	for _, x := range o.risks {
		fold(uint64(x))
	}
	return h
}

func astrsProject(s *suecaState) astrsActor {
	return astrsActor{hand: s.hand[s.turn], played: s.played, table: s.table, void: s.void, pts: s.pts, won: s.won, risks: s.risks, seat: s.turn, dealer: s.dealer, trump: s.trump, turned: s.turned, lead: s.lead, n: s.n, best: s.best, pot: s.pot}
}

// astrsRollout keeps the point-margin preference separate from risk equity,
// which is the scale returned by the double-dummy solver.
func astrsRollout(s suecaState, seed uint64) (eq, tie int32, err error) {
	for ply := 0; s.won[0]+s.won[1] < 10; ply++ {
		if ply >= 40 {
			return 0, 0, fmt.Errorf("bot_astrs: rollout did not terminate")
		}
		led := uint8(4)
		if s.n > 0 {
			led = s.table[0] / 10
		}
		legal := legalMask(s.hand[s.turn], led)
		if legal == 0 {
			return 0, 0, fmt.Errorf("bot_astrs: rollout has no legal card")
		}
		// Absolute public ply and actor couple noise across alternative roots.
		absolute := uint64(s.won[0]+s.won[1])*4 + uint64(s.n)
		noise := uint64(mixSeed(int64(seed), int64(absolute*4+uint64(s.turn))))
		id := chooseASTRSLocal(astrsProject(&s), legal, noise)
		s.play(id)
	}
	return astrsHandEquity(&s), int32(int(s.pts[0])-int(s.pts[1])) * 250, nil
}

// chooseASTRS evaluates every legal action on the same sampled worlds.
func chooseASTRS(o *astrsObs, b *astrsBelief, w *astrsWork, seed int64) (uint8, error) {
	if o.menu == 0 || b.count == 0 {
		return 0, fmt.Errorf("bot_astrs: empty menu or belief")
	}
	if o.menu&(o.menu-1) == 0 {
		return uint8(bits.TrailingZeros64(o.menu)), nil
	}
	r := bits.OnesCount64(o.hand)
	worlds, ddRows, quota, lambda := 256, 0, 0, int64(0)
	switch {
	case r >= 3 && r <= 4:
		ddRows, quota, lambda = 48, 240000, 1
	case r <= 2:
		ddRows, quota, lambda = worlds, 240000, 1
	}
	if r <= 2 && b.count < uint64(worlds) {
		worlds = int(b.count)
		ddRows = worlds
	}
	var totals, corrections [40]int64
	rng := astrsRNG(astrsDecisionSeed(o, seed))
	moves := bits.OnesCount64(o.menu)
	perRoot := 0
	if ddRows > 0 {
		perRoot = quota / ddRows / moves
	}
	ddComplete := true
	if !w.softWeights && o.n > 0 {
		// Replay the identical sampling stream before applying the ESS guard.
		sampler := rng
		for world := 0; world < worlds; world++ {
			var hands [4]uint64
			if r <= 2 && b.count <= uint64(worlds) {
				hands = b.unrank(uint64(world))
			} else {
				hands = b.unrank(sampler.below(b.count))
			}
			sampler.Uint64() // rollout style
			w.weights[world] = astrsBehaviorWeight(o, hands)
		}
		w.softWeights = true
	}
	weights := w.weights
	weighted := w.softWeights && astrsWeightGuard(weights[:worlds])
	*w = astrsWork{}
	for world := 0; world < worlds; world++ {
		weight := int64(1)
		if weighted {
			weight = int64(weights[world])
		}
		var hands [4]uint64
		if r <= 2 && b.count <= uint64(worlds) {
			hands = b.unrank(uint64(world))
		} else {
			hands = b.unrank(rng.below(b.count))
		}
		style := rng.Uint64()
		state := suecaState{hand: hands, played: o.played, table: o.table, void: o.void, pts: o.pts, won: o.won, risks: o.risks, dealer: o.dealer, trump: o.trump, turned: o.turned, lead: o.lead, turn: o.turn, n: o.n, best: o.best, pot: o.pot}
		attemptDD := world < ddRows && ddComplete
		for menu := o.menu; menu != 0; menu &= menu - 1 {
			id := uint8(bits.TrailingZeros64(menu))
			child := state
			child.play(id)
			eq, tie, err := astrsRollout(child, style)
			if err != nil {
				return 0, err
			}
			totals[id] += int64(eq+tie) * 4 * weight
			w.policyRows[id]++
			if attemptDD {
				w.nodes = 0
				w.limit = uint64(perRoot)
				d, ok := solve(child, -astrsWindow, astrsWindow, w)
				if !ok {
					ddComplete = false
				} else {
					corrections[id] += (int64(d) - int64(eq)) * lambda * weight
				}
			}
		}
	}
	w.ddComplete = ddRows > 0 && ddComplete
	best := uint8(40)
	var score int64
	for menu := o.menu; menu != 0; menu &= menu - 1 {
		id := uint8(bits.TrailingZeros64(menu))
		v := totals[id]
		if ddComplete {
			v += corrections[id]
		}
		if o.you&1 != 0 {
			v = -v
		}
		if best == 40 || v > score {
			best, score = id, v
		}
	}
	return best, nil
}
