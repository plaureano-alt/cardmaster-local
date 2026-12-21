package bridge

import "math/rand"

// rolloutDeal contains one determinization of the PUBLIC information. It never
// reads a board or an opponent's private hand. Show-outs are hard constraints;
// natural auction suit/strength promises weight the hidden-card assignment.
type rolloutDeal struct {
	hands   [4]almiranteHolding
	turn    Player
	current []almirantePlay
	trump   Suit
}

func (p *almirantePosition) sampleDeal(rng *rand.Rand) (rolloutDeal, bool) {
	d := rolloutDeal{turn: p.turn, current: append([]almirantePlay(nil), p.current...), trump: p.con.Suit}
	remaining := [4]int{}
	known := p.spent
	for seat := North; seat <= West; seat++ {
		played := 0
		for s := Clubs; s <= Spades; s++ {
			played += p.played[seat][s]
		}
		remaining[seat] = 13 - played
		if p.visible[seat] {
			d.hands[seat] = p.hands[seat]
			remaining[seat] = 0
			for s := Clubs; s <= Spades; s++ {
				known[s] |= d.hands[seat][s]
			}
		}
	}
	deck := []Card{}
	for s := Clubs; s <= Spades; s++ {
		for r := Two; r <= Ace; r++ {
			if !known.has(s, r) {
				deck = append(deck, NewCard(s, r))
			}
		}
	}
	need := 0
	for _, n := range remaining {
		need += n
	}
	if len(deck) != need {
		return d, false
	} // reduced tactical fixtures are not full deals
	rng.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
	for _, card := range deck {
		weights := [4]int{}
		total := 0
		for seat := North; seat <= West; seat++ {
			if remaining[seat] <= 0 || p.void[seat][card.Suit()] {
				continue
			}
			w := remaining[seat] * 4
			if p.named[seat][card.Suit()] {
				w *= 3
			}
			if card.Rank() >= Jack {
				w *= 1 + p.strength[seat]/8
			}
			weights[seat] = w
			total += w
		}
		if total == 0 {
			return d, false
		}
		x := rng.Intn(total)
		for seat := North; seat <= West; seat++ {
			x -= weights[seat]
			if x < 0 {
				d.hands[seat][card.Suit()] |= almiranteBit(card.Rank())
				remaining[seat]--
				break
			}
		}
	}
	return d, true
}

func (d rolloutDeal) legal() []Card {
	h := d.hands[d.turn]
	if len(d.current) > 0 && h[d.current[0].card.Suit()] != 0 {
		for s := Clubs; s <= Spades; s++ {
			if s != d.current[0].card.Suit() {
				h[s] = 0
			}
		}
	}
	out := []Card{}
	for s := Clubs; s <= Spades; s++ {
		for r := Two; r <= Ace; r++ {
			if h.has(s, r) {
				out = append(out, NewCard(s, r))
			}
		}
	}
	return out
}

func (d *rolloutDeal) play(card Card, side Player) int {
	d.hands[d.turn][card.Suit()] &^= almiranteBit(card.Rank())
	d.current = append(d.current, almirantePlay{d.turn, card})
	d.turn = d.turn.Next()
	if len(d.current) < 4 {
		return 0
	}
	best := d.current[0]
	for _, p := range d.current[1:] {
		if beats(p.card, best.card, d.current[0].card.Suit(), d.trump) {
			best = p
		}
	}
	d.turn = best.seat
	d.current = nil
	if best.seat.SameSide(side) {
		return 1
	}
	return -1
}

// doubleDummy searches the small endgame exactly (both partnerships optimize).
// Earlier tricks use a cheap perfect-information policy to bound rollout cost.
func (d rolloutDeal) doubleDummy(side Player) int {
	cards := d.legal()
	if len(cards) == 0 {
		return 0
	}
	best := -100
	if !d.turn.SameSide(side) {
		best = 100
	}
	for _, card := range cards {
		next := d
		next.current = append([]almirantePlay(nil), d.current...)
		score := next.play(card, side) + next.doubleDummy(side)
		if d.turn.SameSide(side) {
			best = max(best, score)
		} else {
			best = min(best, score)
		}
	}
	return best
}

func (d rolloutDeal) run(side Player) int {
	score := 0
	for {
		cards := d.legal()
		if len(cards) == 0 {
			return score
		}
		left := 0
		for _, h := range d.hands {
			for s := Clubs; s <= Spades; s++ {
				left += h.length(s)
			}
		}
		if left <= 8 {
			return score + d.doubleDummy(side)
		}
		choice := cards[0]
		if len(d.current) > 0 {
			winner := d.current[0]
			for _, p := range d.current[1:] {
				if beats(p.card, winner.card, d.current[0].card.Suit(), d.trump) {
					winner = p
				}
			}
			found := false
			if !winner.seat.SameSide(d.turn) {
				for _, card := range cards {
					if beats(card, winner.card, d.current[0].card.Suit(), d.trump) && (!found || card.Rank() < choice.Rank()) {
						choice = card
						found = true
					}
				}
			}
		} else {
			// Cash an established top; otherwise lead low in the longest suit.
			long := Clubs
			for s := Clubs; s <= Spades; s++ {
				if d.hands[d.turn].length(s) > d.hands[d.turn].length(long) {
					long = s
				}
			}
			for _, card := range cards {
				if card.Suit() == long {
					choice = card
					break
				}
			}
			for _, card := range cards {
				higher := uint16(0)
				for seat := North; seat <= West; seat++ {
					if !seat.SameSide(d.turn) {
						higher |= d.hands[seat][card.Suit()] & almiranteHigher(card.Rank())
					}
				}
				if higher == 0 {
					choice = card
					break
				}
			}
		}
		score += d.play(choice, side)
	}
}

func (p *almirantePosition) rolloutScores(cards []Card) map[Card]int {
	scores := map[Card]int{}
	rng := rand.New(rand.NewSource(p.seed + int64(p.done*17+len(p.current))))
	samples := 0
	for attempts := 0; attempts < 64 && samples < 8; attempts++ {
		d, ok := p.sampleDeal(rng)
		if !ok {
			continue
		}
		samples++
		for _, card := range cards {
			if !d.hands[d.turn].has(card.Suit(), card.Rank()) {
				continue
			}
			next := d
			next.current = append([]almirantePlay(nil), d.current...)
			scores[card] += next.play(card, p.turn) + next.run(p.turn)
		}
	}
	if samples > 0 {
		for card, score := range scores {
			scores[card] = score * 8 / samples
		}
	}
	return scores
}
