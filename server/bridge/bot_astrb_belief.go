package bridge

import (
	"fmt"
	"math"
	"math/bits"
	"strings"
)

type astrbInterval struct{ lo, hi int }
type astrbBelief struct {
	hcp    astrbInterval
	length [4]astrbInterval
}
type astrbPosition struct {
	public   almirantePosition // public transcript parser shared with the convention bots
	belief   [4]astrbBelief
	vul      [2]bool
	doubled  int
	spentHCP [4]int
}

func astrbBeliefs(a almiranteAuction, dealer Player) [4]astrbBelief {
	var out [4]astrbBelief
	for i := range out {
		out[i].hcp = astrbInterval{0, 37}
		for s := range out[i].length {
			out[i].length[s] = astrbInterval{0, 13}
		}
	}
	prefix := []any{}
	opened := false
	for _, c := range a {
		b := &out[c.seat]
		e := DescribeCall(map[string]any{"dealer": int(dealer), "you": int(c.seat), "calls": prefix}, c.Call)
		if !opened && c.Kind == CallPass {
			b.hcp.hi = min(b.hcp.hi, 11)
		}
		if c.Kind == CallBid {
			opening := !opened
			opened = true
			// Artificial asks must not masquerade as natural suit length.
			switch e.ConventionID {
			case "natural", "natural-overcall", "one-over-one", "simple-raise", "limit-raise", "weak-two", "preempt", "two-over-one":
				if c.Suit != NoTrump {
					n := 4
					if opening {
						n = 3
						if c.Suit >= Hearts {
							n = 5
						}
					}
					if e.ConventionID == "natural-overcall" {
						n = 5
					}
					if e.ConventionID == "weak-two" {
						n = 6
					}
					if e.ConventionID == "preempt" {
						n = 7
					}
					if e.ConventionID == "simple-raise" || e.ConventionID == "limit-raise" {
						n = 3
					}
					b.length[c.Suit].lo = max(b.length[c.Suit].lo, n)
				}
			case "jacoby-transfer", "texas":
				if e.MeaningKey == "transfer to the next major" || e.ConventionID == "texas" && strings.Contains(e.MeaningKey, "next major") {
					if c.Suit == Diamonds || c.Suit == Hearts {
						b.length[c.Suit+1].lo = 5
					}
				}
			case "jacoby-2nt":
				first, _, _, _ := a.bids(c.seat)
				if first.Suit == Hearts || first.Suit == Spades {
					b.length[first.Suit].lo = 4
				}
			}
			if opening && c.Level == 1 {
				b.hcp.lo = max(b.hcp.lo, 12)
			}
			if opening && (c.Call == BidCall(1, NoTrump) || c.Call == BidCall(2, NoTrump)) {
				b.hcp = astrbInterval{15, 17}
				if c.Level == 2 {
					b.hcp = astrbInterval{20, 21}
				}
				for s := range b.length {
					b.length[s] = astrbInterval{2, 5}
				}
			}
			if opening && c.Call == BidCall(2, Clubs) {
				b.hcp.lo = 22
			}
			if e.ConventionID == "weak-two" || e.ConventionID == "preempt" {
				b.hcp = astrbInterval{5, 10}
			}
			if e.ConventionID == "two-over-one" || e.ConventionID == "jacoby-2nt" {
				b.hcp.lo = max(b.hcp.lo, 13)
			}
			if e.ConventionID == "simple-raise" {
				b.hcp = astrbInterval{6, 9}
			}
			if e.ConventionID == "limit-raise" {
				b.hcp = astrbInterval{10, 12}
			}
		}
		prefix = append(prefix, c.Call.String())
	}
	return out
}
func (b astrbInterval) distance(n int) int { return max(0, b.lo-n, n-b.hi) }
func astrbHCP(h [4]uint16) int {
	n := 0
	for _, suit := range h {
		for r := 9; r < 13; r++ {
			if suit&(1<<r) != 0 {
				n += r - 8
			}
		}
	}
	return n
}

// penalty is a log2 likelihood. No auction promise removes an edge from
// the matching graph, even if all four players bid an impossible convention.
func (p *astrbPosition) penalty(h [4][4]uint16) float64 {
	x := 0.0
	var hcp [4]int
	var lengths [4][4]int
	for seat := range h {
		hcp[seat] = astrbHCP(h[seat])
		for s := 0; s < 4; s++ {
			lengths[seat][s] = bits.OnesCount16(h[seat][s]) + p.public.played[seat][s]
		}
		// Include publicly spent honours in the original-hand HCP range.
		for _, tr := range p.public.current {
			if int(tr.seat) == seat && tr.card.Rank() >= Jack {
				hcp[seat] += int(tr.card.Rank() - Ten)
			}
		}
		hcp[seat] += p.spentHCP[seat]
		x += 0.35 * float64(p.belief[seat].hcp.distance(hcp[seat]))
		for s, n := range lengths[seat] {
			x += 1.25 * float64(p.belief[seat].length[s].distance(n))
		}
	}
	return x
}

// likelihood is generic contract-makeability evidence, independent of any
// convention interpretation: a policy forecast of t undertricks gets 0.5^t.
// It is an importance weight, NEVER a rejection or a matching constraint.
func (p *astrbPosition) likelihood(d astrbState) float64 {
	if p.public.con.Kind != CallBid {
		return 1
	}
	tricks := p.public.won[p.public.decl%2]
	for d.count() > 0 {
		tricks += d.play(d.policy(), p.public.decl)
	}
	t := max(0, 6+p.public.con.Level-tricks)
	return math.Exp2(-float64(t))
}

// astrbSampler is a complete capacitated bipartite matcher (one vertex per
// vacant seat slot), followed by reversible Metropolis-Hastings card swaps.
type astrbSampler struct {
	p     *astrbPosition
	rng   astrbRNG
	deck  [52]Card
	n     int
	slots [52]int
	owner [52]int
	seen  [52]bool
	hands [4][4]uint16
	cost  float64
}

func (s *astrbSampler) augment(card int) bool {
	start := s.rng.n(s.n)
	for k := 0; k < s.n; k++ {
		slot := (start + k) % s.n
		if s.seen[slot] || s.p.public.void[s.slots[slot]][s.deck[card].Suit()] {
			continue
		}
		s.seen[slot] = true
		if s.owner[slot] < 0 || s.augment(s.owner[slot]) {
			s.owner[slot] = card
			return true
		}
	}
	return false
}
func astrbNewSampler(p *astrbPosition, seed int64) (*astrbSampler, error) {
	s := &astrbSampler{p: p, rng: astrbRNG(uint64(seed))}
	known := p.public.spent
	for seat, visible := range p.public.visible {
		if visible {
			s.hands[seat] = [4]uint16(p.public.hands[seat])
			for suit := range known {
				known[suit] |= s.hands[seat][suit]
			}
		} else {
			n := 13
			for _, played := range p.public.played[seat] {
				n -= played
			}
			for i := 0; i < n; i++ {
				if s.n >= 52 {
					return nil, fmt.Errorf("bot_astrb: invalid counts")
				}
				s.slots[s.n] = seat
				s.n++
			}
		}
	}
	n := 0
	for suit := Clubs; suit <= Spades; suit++ {
		for rank := Two; rank <= Ace; rank++ {
			if !known.has(suit, rank) {
				s.deck[n] = NewCard(suit, rank)
				n++
			}
		}
	}
	if n != s.n {
		return nil, fmt.Errorf("bot_astrb: inconsistent public card counts: %d/%d", n, s.n)
	}
	for i := 0; i < n; i++ {
		s.owner[i] = -1
	}
	for i := n - 1; i > 0; i-- {
		j := s.rng.n(i + 1)
		s.deck[i], s.deck[j] = s.deck[j], s.deck[i]
	}
	for i := 0; i < n; i++ {
		s.seen = [52]bool{}
		if !s.augment(i) {
			return nil, fmt.Errorf("bot_astrb: impossible public show-outs")
		}
	}
	for slot := 0; slot < n; slot++ {
		c := s.deck[s.owner[slot]]
		s.hands[s.slots[slot]][c.Suit()] |= 1 << (c.Rank() - Two)
	}
	s.cost = p.penalty(s.hands)
	s.swaps(8 * n)
	return s, nil
}
func (s *astrbSampler) swaps(n int) {
	if s.n < 2 {
		return
	}
	for k := 0; k < n; k++ {
		i, j := s.rng.n(s.n), s.rng.n(s.n)
		a, b := s.slots[i], s.slots[j]
		if a == b {
			continue
		}
		c, d := s.deck[s.owner[i]], s.deck[s.owner[j]]
		if s.p.public.void[a][d.Suit()] || s.p.public.void[b][c.Suit()] {
			continue
		}
		h := s.hands
		h[a][c.Suit()] &^= 1 << (c.Rank() - Two)
		h[b][d.Suit()] &^= 1 << (d.Rank() - Two)
		h[a][d.Suit()] |= 1 << (d.Rank() - Two)
		h[b][c.Suit()] |= 1 << (c.Rank() - Two)
		cost := s.p.penalty(h)
		if cost <= s.cost || float64(s.rng.next()>>11)*(1.0/(1<<53)) < math.Exp2(s.cost-cost) {
			s.hands, s.cost = h, cost
			s.owner[i], s.owner[j] = s.owner[j], s.owner[i]
		}
	}
}
func (s *astrbSampler) sample() [4][4]uint16 { s.swaps(8 * s.n); return s.hands }
