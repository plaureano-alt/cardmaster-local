package bridge

import (
	"fmt"
	"math/bits"
)

// astrbState is copied by value: no slice, map, append or allocation in a
// playout or a search node. The four low-rank bitboards are seat x suit.
type astrbState struct {
	hands        [4][4]uint16
	cards        [4]Card
	turn, leader Player
	n            uint8
	trump        Suit
}

func (d astrbState) count() int {
	n := int(d.n)
	for _, h := range d.hands {
		for _, s := range h {
			n += bits.OnesCount16(s)
		}
	}
	return n
}
func (d astrbState) winner() Player {
	best := d.cards[0]
	who := d.leader
	for i := uint8(1); i < d.n; i++ {
		if beats(d.cards[i], best, d.cards[0].Suit(), d.trump) {
			best = d.cards[i]
			who = Player((int(d.leader) + int(i)) % 4)
		}
	}
	return who
}
func (d *astrbState) play(c Card, decl Player) int {
	d.hands[d.turn][c.Suit()] &^= 1 << (c.Rank() - Two)
	if d.n == 0 {
		d.leader = d.turn
	}
	d.cards[d.n] = c
	d.n++
	d.turn = d.turn.Next()
	if d.n < 4 {
		return 0
	}
	d.turn = d.winner()
	d.leader = d.turn
	d.n = 0
	d.cards = [4]Card{}
	if d.turn.SameSide(decl) {
		return 1
	}
	return 0
}

// reps collapses touching cards modulo all cards no longer in another hand.
// At the root the caller supplies only spent|own (never unseen ownership).
func astrbReps(h [4]uint16, barriers [4]uint16, led int, out *[13]Card) int {
	n := 0
	for s, mask := range h {
		if led >= 0 && h[led] != 0 && s != led {
			continue
		}
		previous := -1
		for mask != 0 {
			r := bits.TrailingZeros16(mask)
			mask &^= 1 << r
			if previous < 0 || barriers[s]&uint16((1<<r)-(1<<(previous+1))) != 0 {
				out[n] = NewCard(Suit(s), Rank(r+2))
				n++
			}
			previous = r
		}
	}
	return n
}
func (d astrbState) legal(out *[13]Card) int {
	var barriers [4]uint16
	for seat, h := range d.hands {
		if Player(seat) != d.turn {
			for s := range h {
				barriers[s] |= h[s]
			}
		}
	}
	// Cards on the table are NOT interchangeable: do not merge K/Q when
	// an opposing jack already played determines the current trick winner.
	for i := uint8(0); i < d.n; i++ {
		c := d.cards[i]
		barriers[c.Suit()] |= 1 << (c.Rank() - Two)
	}
	led := -1
	if d.n > 0 {
		led = int(d.cards[0].Suit())
	}
	return astrbReps(d.hands[d.turn], barriers, led, out)
}

type astrbTTEntry struct {
	key   astrbState
	value int8
	bound uint8 // 1 exact, 2 lower, 3 upper
	valid bool
}
type astrbSolver struct {
	table [4096]astrbTTEntry
	decl  Player
}

func astrbHash(d astrbState) uint64 {
	x := uint64(d.turn) + uint64(d.leader)*4 + uint64(d.n)*16 + uint64(d.trump)*64
	for _, h := range d.hands {
		for _, s := range h {
			x = (x ^ uint64(s)) * 0x9e3779b97f4a7c15
			x ^= x >> 27
		}
	}
	for _, c := range d.cards {
		x = (x ^ uint64(c)) * 0xbf58476d1ce4e5b9
	}
	return x
}

// solve returns future declaring-side tricks. Law 77 is monotone in tricks,
// so this exact trick minimax is also exact contract-points minimax.
func (s *astrbSolver) solve(d astrbState, alpha, beta int) int {
	var cards [13]Card
	n := d.legal(&cards)
	if n == 0 {
		return 0
	}
	a0, b0 := alpha, beta
	i := astrbHash(d) % uint64(len(s.table))
	e := &s.table[i]
	if e.valid && e.key == d {
		v := int(e.value)
		if e.bound == 1 {
			return v
		}
		if e.bound == 2 {
			alpha = max(alpha, v)
		} else {
			beta = min(beta, v)
		}
		if alpha >= beta {
			return v
		}
	}
	maximize := d.turn.SameSide(s.decl)
	best := 14
	if maximize {
		best = -1
	}
	for j := 0; j < n; j++ {
		next := d
		gain := next.play(cards[j], s.decl)
		v := gain + s.solve(next, alpha-gain, beta-gain)
		if maximize {
			best = max(best, v)
			alpha = max(alpha, best)
		} else {
			best = min(best, v)
			beta = min(beta, best)
		}
		if alpha >= beta {
			break
		}
	}
	bound := uint8(1)
	if best <= a0 {
		bound = 3
	} else if best >= b0 {
		bound = 2
	}
	*e = astrbTTEntry{key: d, value: int8(best), bound: bound, valid: true}
	return best
}

// policy conserves entries and honours, leads established winners or length,
// and does not spend a second winner when partner can already take the trick.
func (d astrbState) policy() Card {
	var cards [13]Card
	n := d.legal(&cards)
	best, choice := -100000, cards[0]
	for i := 0; i < n; i++ {
		c := cards[i]
		suit, r := c.Suit(), int(c.Rank())
		score := -r
		if d.n == 0 {
			own, other := d.hands[d.turn], d.hands[d.turn.Partner()]
			enemy := d.hands[d.turn.Next()][suit] | d.hands[d.turn.Next().Partner()][suit]
			master := bits.Len16(enemy) < r-1
			score += 12 * max(bits.OnesCount16(own[suit]), bits.OnesCount16(other[suit]))
			risk := false
			if d.trump != NoTrump && suit != d.trump {
				for _, seat := range [2]Player{d.turn.Next(), d.turn.Next().Partner()} {
					if d.hands[seat][suit] == 0 && d.hands[seat][d.trump] != 0 {
						risk = true
					}
				}
			}
			if master && !risk {
				score += 180
			}
			if risk {
				score -= 120
			}
			if suit == d.trump && enemy != 0 && (master || bits.Len16(other[suit]) > bits.Len16(enemy)) {
				score += 140
			}
			if other[suit] != 0 && bits.Len16(other[suit]) > bits.Len16(enemy) && !risk {
				score += 100
			}
			if !master && r >= 10 && own[suit]&(1<<(r-3)) != 0 {
				score += 35
			}
		} else {
			winner := d.winner()
			next := d
			next.play(c, d.turn)
			after := next.turn
			if next.n != 0 {
				after = next.winner()
			}
			secure := after.SameSide(d.turn)
			if secure && next.n != 0 {
				winning := next.cards[(int(after)-int(next.leader)+4)%4]
				for k := int(next.n); k < 4; k++ {
					seat := Player((int(next.leader) + k) % 4)
					if seat.SameSide(d.turn) {
						continue
					}
					h := next.hands[seat]
					led := next.cards[0].Suit()
					if h[led] != 0 {
						if beats(NewCard(led, Rank(bits.Len16(h[led])+1)), winning, led, d.trump) {
							secure = false
						}
					} else if d.trump != NoTrump && h[d.trump] != 0 {
						if beats(NewCard(d.trump, Rank(bits.Len16(h[d.trump])+1)), winning, led, d.trump) {
							secure = false
						}
					}
				}
			}
			if secure {
				score += 300
			}
			if winner.SameSide(d.turn) && after != winner {
				score -= 35
			}
			if suit != d.cards[0].Suit() {
				if suit == d.trump {
					score -= 45
				}
				if r >= 11 {
					score -= 15 * (r - 10)
				}
				score += 3 * bits.OnesCount16(d.hands[d.turn][suit])
			}
		}
		if score > best {
			best, choice = score, c
		}
	}
	return choice
}
func (d astrbState) run(solver *astrbSolver) int {
	won := 0
	for d.count() > 0 {
		if d.count() <= 12 {
			return won + solver.solve(d, -1, 14)
		}
		won += d.play(d.policy(), solver.decl)
	}
	return won
}

// astrbPoints shares Score's board-independent Law 77 implementation.
func astrbPoints(c Call, doubled int, vulnerable bool, tricks int) int {
	vul := VulNone
	if vulnerable {
		vul = VulAll
	}
	return scoreContract(Contract{Level: c.Level, Suit: c.Suit}, Doubled(doubled), vul, tricks).Declarer
}
func (p *astrbPosition) choose(offered []Card) (Card, error) {
	q := &p.public
	var allowed [4]uint16
	for _, c := range offered {
		if q.hands[q.turn].has(c.Suit(), c.Rank()) {
			allowed[c.Suit()] |= 1 << (c.Rank() - Two)
		}
	}
	var barriers [4]uint16
	for s := range barriers {
		barriers[s] = almiranteFull &^ (q.spent[s] | q.hands[q.turn][s])
	}
	for _, v := range q.current {
		barriers[v.card.Suit()] |= 1 << (v.card.Rank() - Two)
	}
	var reps [13]Card
	n := astrbReps(allowed, barriers, -1, &reps)
	if n == 0 {
		return 0, fmt.Errorf("bot_astrb: no visible legal card")
	}
	if n == 1 {
		return reps[0], nil
	}
	sampler, err := astrbNewSampler(p, q.seed)
	if err != nil {
		return 0, err
	}
	var totals [13]float64
	// Price all outcomes once: the playout inner loop stays allocation-free.
	var points [14]int
	for tricks := range points {
		points[tricks] = astrbPoints(q.con, p.doubled, p.vul[q.decl%2], tricks)
	}
	solver := astrbSolver{decl: q.decl}
	for sample := 0; sample < 128; sample++ {
		d := astrbState{hands: sampler.sample(), turn: q.turn, trump: q.con.Suit, n: uint8(len(q.current))}
		if d.n > 0 {
			d.leader = q.current[0].seat
		} else {
			d.leader = q.turn
		}
		for i, v := range q.current {
			d.cards[i] = v.card
		}
		weight := p.likelihood(d)
		for i := 0; i < n; i++ {
			next := d
			won := q.won[q.decl%2] + next.play(reps[i], q.decl)
			if d.count() <= 16 {
				won += solver.solve(next, -1, 14)
			} else {
				won += next.run(&solver)
			}
			totals[i] += weight * float64(points[won])
		}
	}
	best := 0
	for i := 1; i < n; i++ {
		if q.turn.SameSide(q.decl) && totals[i] > totals[best] || !q.turn.SameSide(q.decl) && totals[i] < totals[best] {
			best = i
		}
	}
	return reps[best], nil
}
