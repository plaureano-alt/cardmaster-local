package sueca

import (
	"fmt"
	"math/bits"
)

// astrsBelief counts unordered completions of the public observation.
type astrsBelief struct {
	ways    [11][11][11]uint64
	cards   [30]uint8
	allowed [30]uint8
	seats   [3]uint8
	cap     [3]uint8
	fixed   [4]uint64
	n       uint8
	count   uint64
}

// buildASTRSBelief precomputes all suffix counts once; no evidence is relaxed.
func buildASTRSBelief(o *astrsObs, b *astrsBelief) error {
	*b = astrsBelief{}
	b.fixed[o.you] = o.hand
	j := 0
	for s := uint8(0); s < 4; s++ {
		if s == o.you {
			continue
		}
		b.seats[j] = s
		b.cap[j] = o.left[s]
		j++
	}
	used := o.hand | o.played
	if o.turned < 40 {
		bit := uint64(1) << o.turned
		if o.turned/10 != o.trump || o.played&bit != 0 || o.void[o.dealer]&(1<<o.trump) != 0 ||
			(o.hand&bit != 0) != (o.dealer == o.you) {
			return fmt.Errorf("bot_astrs: belief: invalid pin")
		}
	}
	if o.turned < 40 && o.dealer != o.you {
		bit := uint64(1) << o.turned
		for i, s := range b.seats {
			if s == o.dealer {
				if b.cap[i] == 0 {
					return fmt.Errorf("bot_astrs: belief: no pin capacity")
				}
				b.cap[i]--
				b.fixed[s] |= bit
			}
		}
		used |= bit
	}
	unseen := ((uint64(1) << 40) - 1) &^ used
	for unseen != 0 {
		id := uint8(bits.TrailingZeros64(unseen))
		unseen &= unseen - 1
		if b.n >= 30 {
			return fmt.Errorf("bot_astrs: belief: invalid card count")
		}
		b.cards[b.n] = id
		for i, s := range b.seats {
			if o.void[s]&(1<<(id/10)) == 0 {
				b.allowed[b.n] |= 1 << i
			}
		}
		b.n++
	}
	if int(b.cap[0])+int(b.cap[1])+int(b.cap[2]) != int(b.n) || b.cap[0] > 10 || b.cap[1] > 10 || b.cap[2] > 10 {
		return fmt.Errorf("bot_astrs: belief: invalid capacities")
	}
	b.ways[0][0][0] = 1
	for sum := 1; sum <= int(b.n); sum++ {
		allowed := b.allowed[int(b.n)-sum]
		for a := 0; a <= int(b.cap[0]); a++ {
			for c := 0; c <= int(b.cap[1]); c++ {
				d := sum - a - c
				if d < 0 || d > int(b.cap[2]) {
					continue
				}
				var w uint64
				if a > 0 && allowed&1 != 0 {
					w += b.ways[a-1][c][d]
				}
				if c > 0 && allowed&2 != 0 {
					w += b.ways[a][c-1][d]
				}
				if d > 0 && allowed&4 != 0 {
					w += b.ways[a][c][d-1]
				}
				b.ways[a][c][d] = w
			}
		}
	}
	b.count = b.ways[b.cap[0]][b.cap[1]][b.cap[2]]
	if b.count == 0 {
		return fmt.Errorf("bot_astrs: belief: no feasible deal")
	}
	return nil
}

// unrank maps each rank below count to exactly one feasible unordered deal.
func (b *astrsBelief) unrank(k uint64) [4]uint64 {
	if k >= b.count {
		panic("bot_astrs: belief: rank out of range")
	}
	out, left := b.fixed, b.cap
	for i := uint8(0); i < b.n; i++ {
		for j := 0; j < 3; j++ {
			if left[j] == 0 || b.allowed[i]&(1<<j) == 0 {
				continue
			}
			left[j]--
			w := b.ways[left[0]][left[1]][left[2]]
			if k < w {
				out[b.seats[j]] |= uint64(1) << b.cards[i]
				break
			}
			k -= w
			left[j]++
		}
	}
	return out
}

// astrsBehaviorWeight mildly favors worlds in which the local policy predicts
// the observed suit and point value. It uses only the current public trick.
func astrsBehaviorWeight(o *astrsObs, hands [4]uint64) uint16 {
	s := suecaState{hand: hands, played: o.played, void: o.void, pts: o.pts, won: o.won, risks: o.risks,
		dealer: o.dealer, trump: o.trump, turned: o.turned, lead: o.lead, turn: o.lead}
	for i := uint8(0); i < o.n; i++ {
		id, seat := o.table[i], (o.lead+4-i)%4
		s.hand[seat] |= uint64(1) << id
		s.played &^= uint64(1) << id
		if i > 0 && id/10 != o.table[0]/10 {
			s.void[seat] &^= 1 << (o.table[0] / 10)
		}
	}
	weight := uint16(64)
	for i := uint8(0); i < o.n; i++ {
		led := uint8(4)
		if s.n > 0 {
			led = s.table[0] / 10
		}
		predicted := chooseASTRSLocal(astrsProject(&s), legalMask(s.hand[s.turn], led), 0)
		observed := o.table[i]
		if predicted/10 == observed/10 && astrsPoints[predicted%10] == astrsPoints[observed%10] {
			weight = weight * 9 / 8
		}
		s.play(observed)
	}
	return weight
}

// sample draws a rank without modulo bias. Small beliefs can instead be
// enumerated by calling unrank for each rank in [0,count).
func (b *astrsBelief) sample(r interface{ Uint64() uint64 }) [4]uint64 {
	threshold := -b.count % b.count
	for {
		x := r.Uint64()
		if x >= threshold {
			return b.unrank(x % b.count)
		}
	}
}
