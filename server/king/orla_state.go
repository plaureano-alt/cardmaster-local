package king

// orlaState contains only a determinization, never a live table pointer.
// trump is a suit index, or 4 for no trump; trick cards are deck indices.
type orlaState struct {
	hands     [4]uint64
	trick     [4]uint8
	length    uint8
	leader    uint8
	completed uint8
	kind      Contract
	trump     uint8
	penalties uint64
	played    uint64   // public cards, including the current trick
	voids     [4]uint8 // publicly established void suits by seat
	scores    [4]int16
	// Public award context is immutable throughout the hand. A buyer of 4
	// denotes a free hand; a standing but refused bid is not a sale.
	opener, declarer, buyer, owner uint8
	price                          int16
	hasAward                       bool
}

func (s *orlaState) terminal() bool {
	if s.length != 0 {
		return false
	}
	return s.completed >= 13 || (trickPenaltyMask(s.kind) != 0 && s.penalties == 0)
}

func (s *orlaState) legal() uint64 {
	if s.terminal() {
		return 0
	}
	led := 4
	if s.length > 0 {
		led = int(s.trick[0]) / 13
	}
	return trickLegalMask(s.hands[(s.leader+s.length)%4], led, s.kind)
}

// after assumes a legal card; callers must select from legal().
func (s orlaState) after(card uint8) orlaState {
	actor := (s.leader + s.length) % 4
	if s.length > 0 && card/13 != s.trick[0]/13 {
		s.voids[actor] |= 1 << (s.trick[0] / 13)
	}
	s.played |= uint64(1) << card
	s.hands[actor] &^= uint64(1) << card
	s.trick[s.length] = card
	s.length++
	if s.length != 4 {
		return s
	}
	best := 0
	led := s.trick[0] / 13
	for i := 1; i < 4; i++ {
		a, b := s.trick[i], s.trick[best]
		as, bs := a/13, b/13
		if (as == s.trump && bs != s.trump) || (as == bs && a%13 > b%13) || (bs != s.trump && bs != led && as == led) {
			best = i
		}
	}
	var cards uint64
	for _, c := range s.trick {
		cards |= uint64(1) << c
	}
	winner := (s.leader + uint8(best)) % 4
	s.scores[winner] += int16(trickPoints(s.kind, int(s.completed), cards))
	s.penalties &^= cards
	s.completed++
	s.leader = winner
	s.length = 0
	s.trick = [4]uint8{}
	return s
}
