package bridge

import (
	"fmt"
	"sort"
)

// botTimoneiro is stateless: its decisions depend only on the host's view and
// legal block, never on the order in which a cached bot instance was called.
type botTimoneiro struct{}

func (b *botTimoneiro) convProfile() string { return bridgeConventionProfile }

type timoneiroHand struct {
	cards    []Card
	length   [4]int
	ranks    [4][15]bool
	hcp      int
	balanced bool
}

type timoneiroCall struct {
	seat int
	call Call
}

type timoneiroPlay struct {
	seat int
	card Card
}

type timoneiroPosition struct {
	turn, declarer, dummy int
	trump                 Suit
	hand, other           timoneiroHand
	otherExposed          bool
	current               []timoneiroPlay
	played                [52]bool
	void                  [4][4]bool
	led                   [4]int
	opponentsLed          [4]int
	won                   [2]int
	contractLevel         int
	tricksLeft            int
	bidSuit               [4][4]bool
	seed                  uint64
}

func timoneiroStrings(value any) ([]string, error) {
	switch list := value.(type) {
	case nil:
		return nil, nil
	case []string:
		return append([]string(nil), list...), nil
	case []any:
		out := make([]string, 0, len(list))
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("expected string in list")
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected list")
	}
}

func timoneiroInt(value any, otherwise int) int {
	switch n := value.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return otherwise
	}
}

func timoneiroMakeHand(value any) (timoneiroHand, error) {
	var h timoneiroHand
	codes, err := timoneiroStrings(value)
	if err != nil {
		return h, err
	}
	for _, code := range codes {
		card, err := ParseCard(code)
		if err != nil {
			return h, err
		}
		suit, rank := card.Suit(), card.Rank()
		if h.ranks[suit][rank] {
			return h, fmt.Errorf("duplicate card %s", code)
		}
		h.cards = append(h.cards, card)
		h.length[suit]++
		h.ranks[suit][rank] = true
		if rank >= Jack {
			h.hcp += int(rank) - 10
		}
	}
	shape := append([]int(nil), h.length[:]...)
	sort.Sort(sort.Reverse(sort.IntSlice(shape)))
	h.balanced = len(h.cards) == 13 &&
		((shape[0] == 4 && shape[1] == 3 && shape[2] == 3 && shape[3] == 3) ||
			(shape[0] == 4 && shape[1] == 4 && shape[2] == 3 && shape[3] == 2) ||
			(shape[0] == 5 && shape[1] == 3 && shape[2] == 3 && shape[3] == 2 &&
				h.length[Hearts] < 5 && h.length[Spades] < 5))
	return h, nil
}

func timoneiroCalls(value any, dealer int) ([]timoneiroCall, error) {
	tokens, err := timoneiroStrings(value)
	if err != nil {
		return nil, err
	}
	out := make([]timoneiroCall, 0, len(tokens))
	for i, token := range tokens {
		call := PassCall
		if token != "P" {
			call, err = ParseCall(token)
			if err != nil {
				return nil, err
			}
		}
		out = append(out, timoneiroCall{seat: (dealer + i) % 4, call: call})
	}
	return out, nil
}

func timoneiroPlayingTricks(h timoneiroHand) int {
	tricks := 0
	for suit := Clubs; suit <= Spades; suit++ {
		if h.length[suit] >= 6 && h.ranks[suit][Ace] && h.ranks[suit][King] && h.ranks[suit][Queen] {
			tricks += h.length[suit]
			continue
		}
		if h.ranks[suit][Ace] {
			tricks++
		}
		if h.ranks[suit][King] && h.length[suit] >= 2 {
			tricks++
		}
		if h.ranks[suit][Queen] && h.ranks[suit][Ace] && h.ranks[suit][King] {
			tricks++
		}
	}
	return tricks
}

func timoneiroOpeningSuit(h timoneiroHand) Suit {
	if h.length[Hearts] >= 5 || h.length[Spades] >= 5 {
		major := Hearts
		if h.length[Spades] >= h.length[Hearts] {
			major = Spades
		}
		if h.length[major] >= h.length[Clubs] && h.length[major] >= h.length[Diamonds] {
			return major
		}
	}
	shape := append([]int(nil), h.length[:]...)
	sort.Sort(sort.Reverse(sort.IntSlice(shape)))
	if shape[0] == 4 && shape[1] == 4 && shape[2] == 4 && shape[3] == 1 {
		for s := Clubs; s <= Spades; s++ {
			if h.length[s] == 4 {
				return s
			}
		}
	}
	if shape[0] == 4 && shape[1] == 4 && shape[2] == 3 && shape[3] == 2 {
		if h.length[Diamonds] < h.length[Clubs] {
			return Diamonds
		}
		return Clubs
	}
	if h.length[Diamonds] > h.length[Clubs] ||
		(h.length[Diamonds] >= 5 && h.length[Diamonds] == h.length[Clubs]) {
		return Diamonds
	}
	return Clubs
}

func timoneiroGoodSuit(h timoneiroHand, suit Suit) bool {
	honours := 0
	for rank := Ten; rank <= Ace; rank++ {
		if h.ranks[suit][rank] {
			honours++
		}
	}
	return h.length[suit] >= 5 && honours >= 2
}

func timoneiroAllAces(h timoneiroHand) bool {
	for suit := Clubs; suit <= Spades; suit++ {
		if !h.ranks[suit][Ace] {
			return false
		}
	}
	return true
}

func timoneiroVulnerable(view map[string]any, seat int) bool {
	vul, _ := view["vul"].(map[string]any)
	if seat%2 == 0 {
		v, _ := vul["ns"].(bool)
		return v
	}
	v, _ := vul["ew"].(bool)
	return v
}

func timoneiroPlays(value any) ([]timoneiroPlay, error) {
	if value == nil {
		return nil, nil
	}
	trick, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid trick")
	}
	raw, ok := trick["cards"].([]any)
	if !ok {
		return nil, fmt.Errorf("invalid trick cards")
	}
	if len(raw) > 4 {
		return nil, fmt.Errorf("too many trick cards")
	}
	plays := make([]timoneiroPlay, 0, len(raw))
	for _, item := range raw {
		play, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("invalid trick play")
		}
		seat := timoneiroInt(play["seat"], -1)
		code, _ := play["card"].(string)
		card, err := ParseCard(code)
		if err != nil || seat < 0 || seat > 3 {
			return nil, fmt.Errorf("invalid trick card or seat")
		}
		plays = append(plays, timoneiroPlay{seat: seat, card: card})
	}
	return plays, nil
}

func timoneiroPositionFromView(view map[string]any, own timoneiroHand) (timoneiroPosition, error) {
	var pos timoneiroPosition
	you := timoneiroInt(view["you"], -1)
	pos.turn = timoneiroInt(view["turn"], -1)
	pos.declarer = timoneiroInt(view["declarer"], -1)
	pos.dummy = timoneiroInt(view["dummy"], -1)
	if you < 0 || you > 3 || pos.turn < 0 || pos.turn > 3 ||
		pos.declarer < 0 || pos.declarer > 3 || pos.dummy != (pos.declarer+2)%4 {
		return pos, fmt.Errorf("invalid play seats")
	}
	suit, _ := view["trump"].(string)
	contract, err := ParseCall("1" + suit)
	if err != nil {
		return pos, fmt.Errorf("invalid trump")
	}
	pos.trump = contract.Suit
	exposed, err := timoneiroMakeHand(view["dummy_hand"])
	if err != nil {
		return pos, err
	}
	pos.hand, pos.other = own, exposed
	pos.otherExposed = view["dummy_hand"] != nil
	if pos.turn == pos.dummy && you == pos.declarer {
		pos.hand, pos.other = exposed, own
		pos.otherExposed = true
	} else if pos.turn != you {
		return pos, fmt.Errorf("seat does not control the turn")
	}
	pos.seed = uint64(timoneiroInt(view["seed"], 0))
	if code, ok := view["contract"].(string); ok {
		if call, err := ParseCall(code); err == nil && call.Kind == CallBid {
			pos.contractLevel = call.Level
		}
	}
	pos.tricksLeft = timoneiroInt(view["tricks_left"], 13)
	dealer := timoneiroInt(view["dealer"], -1)
	if dealer < 0 || dealer > 3 {
		return pos, fmt.Errorf("invalid dealer")
	}
	calls, err := timoneiroCalls(view["calls"], dealer)
	if err != nil {
		return pos, err
	}
	for _, entry := range calls {
		if entry.call.Kind == CallBid && entry.call.Suit < NoTrump {
			pos.bidSuit[entry.seat][entry.call.Suit] = true
		}
	}
	observe := func(plays []timoneiroPlay, completed bool) {
		if len(plays) == 0 {
			return
		}
		led := plays[0].card.Suit()
		if completed && plays[0].seat%2 == pos.declarer%2 {
			pos.led[led]++
		} else if completed {
			pos.opponentsLed[led]++
		}
		best := plays[0]
		for _, play := range plays {
			pos.played[play.card] = true
			if play.card.Suit() != led {
				pos.void[play.seat][led] = true
			}
			if beats(play.card, best.card, led, pos.trump) {
				best = play
			}
		}
		if completed && len(plays) == 4 {
			pos.won[best.seat%2]++
		}
	}
	if view["table"] != nil {
		table, ok := view["table"].([]any)
		if !ok {
			return pos, fmt.Errorf("invalid completed tricks")
		}
		for _, trick := range table {
			plays, err := timoneiroPlays(trick)
			if err != nil {
				return pos, err
			}
			observe(plays, true)
		}
	}
	pos.current, err = timoneiroPlays(view["current"])
	if err != nil {
		return pos, err
	}
	observe(pos.current, false)
	return pos, nil
}

func timoneiroHigherOutstanding(pos timoneiroPosition, card Card) int {
	count := 0
	for rank := card.Rank() + 1; rank <= Ace; rank++ {
		c := NewCard(card.Suit(), rank)
		if !pos.played[c] && !pos.hand.ranks[c.Suit()][rank] && !pos.other.ranks[c.Suit()][rank] {
			count++
		}
	}
	return count
}

func timoneiroRiskOfRuff(pos timoneiroPosition, suit Suit) bool {
	if pos.trump == NoTrump || suit == pos.trump {
		return false
	}
	for seat := 0; seat < 4; seat++ {
		if seat%2 != pos.turn%2 && pos.void[seat][suit] && !pos.void[seat][pos.trump] {
			return true
		}
	}
	return false
}

func timoneiroFinesseOnside(pos timoneiroPosition, card Card) bool {
	suit := card.Suit()
	next := (pos.turn + 1) % 4
	if card.Rank() >= Ten || !pos.bidSuit[next][suit] {
		return false
	}
	for rank := King; rank >= Queen; rank-- {
		if pos.other.ranks[suit][rank] &&
			timoneiroHigherOutstanding(pos, NewCard(suit, rank)) > 0 {
			return true
		}
	}
	return false
}

func timoneiroDeclarerLead(pos timoneiroPosition, card Card) int {
	score := pos.hand.length[card.Suit()]*10 - int(card.Rank())
	if timoneiroHigherOutstanding(pos, card) == 0 {
		score += 120
	}
	if timoneiroRiskOfRuff(pos, card.Suit()) {
		score -= 220
	}
	if timoneiroFinesseOnside(pos, card) && !timoneiroRiskOfRuff(pos, card.Suit()) {
		score += 300
	}
	return score
}

func timoneiroDefenceLead(pos timoneiroPosition, card Card) int {
	suit, rank := card.Suit(), card.Rank()
	score := pos.hand.length[suit]*20 + int(suit)
	for r := Jack; r <= Ace; r++ {
		if pos.hand.ranks[suit][r] {
			score += int(r) - 9
		}
	}
	if pos.bidSuit[(pos.turn+2)%4][suit] {
		score += 20
	}
	if pos.led[suit] >= 2 {
		score -= 100
	}
	sequence := rank >= Jack && pos.hand.ranks[suit][rank-1]
	for r := rank + 1; r <= Ace; r++ {
		if pos.hand.ranks[suit][r] {
			sequence = false
		}
	}
	if sequence {
		score += 50
		if pos.trump != NoTrump && pos.otherExposed && pos.other.length[suit] <= 1 {
			score += 15
		}
	} else {
		// Fourth-highest from a long suit; from a short suit lead low.
		higher := 0
		for r := rank + 1; r <= Ace; r++ {
			if pos.hand.ranks[suit][r] {
				higher++
			}
		}
		target := 3
		if pos.hand.length[suit] < 4 {
			target = pos.hand.length[suit] - 1
		}
		if higher == target {
			score += 25
		}
		if pos.trump != NoTrump && rank == Ace {
			score += 20
		}
	}
	return score
}

func timoneiroFollow(pos timoneiroPosition, card Card) int {
	led := pos.current[0].card.Suit()
	best := pos.current[0]
	for _, play := range pos.current[1:] {
		if beats(play.card, best.card, led, pos.trump) {
			best = play
		}
	}
	score := -2 * int(card.Rank())
	if card.Suit() == pos.trump && card.Suit() != led {
		score -= 12
	}
	wins := beats(card, best.card, led, pos.trump)
	if wins && best.seat%2 == pos.turn%2 {
		score -= 100
	} else if wins {
		score += 100
		// Second hand plays low rather than spending an exposed honour on a
		// low card when a higher opposing card can still capture it.
		if len(pos.current) == 1 && card.Rank() >= Queen && best.card.Rank() < Ten &&
			timoneiroHigherOutstanding(pos, card) > 0 {
			score -= 150
		}
		// When declarer can still afford a loser, a hold-up can exhaust the
		// dangerous opponent's entry to a long notrump suit.
		need := 6 + pos.contractLevel - pos.won[pos.declarer%2]
		duckRounds := 7 - pos.hand.length[led] - pos.other.length[led]
		if pos.turn%2 == pos.declarer%2 && pos.trump == NoTrump &&
			pos.contractLevel > 0 && pos.tricksLeft > need && len(pos.current) == 1 &&
			card.Suit() == led && card.Rank() == Ace &&
			pos.opponentsLed[led] > 0 && pos.opponentsLed[led] < duckRounds {
			score -= 150
		}
	}
	return score
}

func timoneiroTie(seed uint64, card Card) uint64 {
	x := seed ^ (uint64(card)+1)*0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func timoneiroChoosePlay(view, legal map[string]any, hand timoneiroHand) (map[string]any, error) {
	pos, err := timoneiroPositionFromView(view, hand)
	if err != nil {
		return nil, err
	}
	codes, err := timoneiroStrings(legal["play"])
	if err != nil || len(codes) == 0 {
		return nil, fmt.Errorf("no legal card to evaluate")
	}
	bestScore := -1 << 30
	var best Card
	var bestTie uint64
	found := false
	for _, code := range codes {
		card, err := ParseCard(code)
		if err != nil || !pos.hand.ranks[card.Suit()][card.Rank()] {
			return nil, fmt.Errorf("invalid legal card %q for active hand", code)
		}
		score := 0
		switch {
		case len(pos.current) > 0:
			score = timoneiroFollow(pos, card)
		case pos.turn%2 == pos.declarer%2:
			score = timoneiroDeclarerLead(pos, card)
		default:
			score = timoneiroDefenceLead(pos, card)
		}
		tie := timoneiroTie(pos.seed, card)
		if !found || score > bestScore || (score == bestScore && tie > bestTie) {
			best, bestScore, bestTie, found = card, score, tie, true
		}
	}
	if !found {
		return nil, fmt.Errorf("could not name a legal card")
	}
	return map[string]any{"play": best.String()}, nil
}

func (b *botTimoneiro) Decide(v any, l any) (map[string]any, error) {
	view, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("bot_timoneiro: invalid view")
	}
	legal, ok := l.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("bot_timoneiro: invalid legal set")
	}
	hand, err := timoneiroMakeHand(view["hand"])
	if err != nil {
		return nil, fmt.Errorf("bot_timoneiro: %w", err)
	}
	switch phase, _ := view["phase"].(string); phase {
	case "auction":
		move, _, err := conventionMove(view, legal)
		if err != nil {
			return nil, fmt.Errorf("bot_timoneiro: %w", err)
		}
		return move, nil
	case "play":
		move, err := timoneiroChoosePlay(view, legal, hand)
		if err != nil {
			return nil, fmt.Errorf("bot_timoneiro: %w", err)
		}
		return move, nil
	}
	return nil, fmt.Errorf("bot_timoneiro: unsupported phase")
}
