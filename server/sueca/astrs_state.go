package sueca

// suecaState represents a hypothetical completion, never an actual hidden hand.
type suecaState struct {
	hand                     [4]uint64
	played                   uint64
	table                    [4]uint8
	void                     [4]uint8
	pts, won, risks          [2]uint8
	dealer, trump, turned    uint8
	lead, turn, n, best, pot uint8
}

// legalMask preserves the engine's mandatory follow-suit rule (led=4 on lead).
func legalMask(hand uint64, led uint8) uint64 {
	if led < 4 {
		follow := hand & (uint64(0x3ff) << (10 * led))
		if follow != 0 {
			return follow
		}
	}
	return hand
}

var astrsPoints = [10]uint8{0, 0, 0, 0, 0, 2, 3, 4, 10, 11}

// play applies a legal card; callers are responsible for legality.
func (s *suecaState) play(id uint8) {
	seat := s.turn
	s.hand[seat] &^= uint64(1) << id
	s.played |= uint64(1) << id
	if s.turned == id {
		s.turned = 40
	}
	if s.n > 0 {
		led, suit, best := s.table[0]/10, id/10, s.table[s.best]
		if suit != led {
			s.void[seat] |= 1 << led
		}
		if scalarCardBeats(suit == s.trump, best/10 == s.trump, suit == best/10, suit == led, best/10 == led, int(id%10), int(best%10)) {
			s.best = s.n
		}
	} else {
		s.lead = seat
		s.best = 0
	}
	s.table[s.n] = id
	s.pot += astrsPoints[id%10]
	s.n++
	if s.n < 4 {
		s.turn = (seat + 3) % 4
		return
	}
	winner := (s.lead + 4 - s.best) % 4
	team := winner & 1
	s.pts[team] += s.pot
	s.won[team]++
	s.lead = winner
	s.turn = winner
	s.n = 0
	s.best = 0
	s.pot = 0
	s.table = [4]uint8{}
}
