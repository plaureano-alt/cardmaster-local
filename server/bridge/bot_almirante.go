package bridge

import (
	"fmt"
	"math/bits"
)

type botAlmirante struct{}

func (b *botAlmirante) convProfile() string { return bridgeConventionProfile }

// All ranks in one suit, low bit = deuce. Only the two *visible* holdings
// (one on opening lead), spent cards and public show-outs enter the model.
const almiranteFull uint16 = 1<<13 - 1

type almiranteHolding [4]uint16

func almiranteBit(r Rank) uint16                   { return 1 << (r - Two) }
func (h almiranteHolding) length(s Suit) int       { return bits.OnesCount16(h[s]) }
func (h almiranteHolding) has(s Suit, r Rank) bool { return h[s]&almiranteBit(r) != 0 }
func (h almiranteHolding) top(s Suit) Rank         { return Rank(bits.Len16(h[s]) + 1) }
func almiranteHigher(r Rank) uint16                { return almiranteFull &^ (2*almiranteBit(r) - 1) }
func almiranteMajor(s Suit) bool                   { return s == Hearts || s == Spades }
func almiranteBid(l int, s Suit) string            { return BidCall(l, s).String() }

func almiranteCards(raw any) ([]Card, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("missing card list")
	}
	cards := make([]Card, 0, len(items))
	for _, item := range items {
		code, _ := item.(string)
		c, err := ParseCard(code)
		if err != nil {
			return nil, err
		}
		cards = append(cards, c)
	}
	return cards, nil
}

func almiranteHand(raw any) (almiranteHolding, error) {
	var h almiranteHolding
	cards, err := almiranteCards(raw)
	if err != nil {
		return h, err
	}
	for _, c := range cards {
		if h.has(c.Suit(), c.Rank()) {
			return h, fmt.Errorf("duplicate %s in visible hand", c)
		}
		h[c.Suit()] |= almiranteBit(c.Rank())
	}
	return h, nil
}

func (h almiranteHolding) hcp() int {
	n := 0
	for s := Clubs; s <= Spades; s++ {
		for r := Jack; r <= Ace; r++ {
			if h.has(s, r) {
				n += int(r - Ten)
			}
		}
	}
	return n
}

func (h almiranteHolding) balanced() bool {
	doubles := 0
	for s := Clubs; s <= Spades; s++ {
		switch n := h.length(s); {
		case n < 2 || n > 5:
			return false
		case n == 2:
			doubles++
		}
	}
	return doubles <= 1
}

func (h almiranteHolding) openingSuit() Suit {
	best := Clubs
	for s := Diamonds; s <= Spades; s++ {
		if h.length(s) >= 5 && h.length(s) >= h.length(best) {
			best = s // longest; higher of equal fives
		}
	}
	if h.length(best) >= 5 {
		return best
	}
	// Better minor: 4-4 minors opens diamonds. With 4-4 majors,
	// open the three-card minor (the only three-card diamond exception).
	if h.length(Diamonds) >= 4 && h.length(Diamonds) >= h.length(Clubs) ||
		h.length(Spades) == 4 && h.length(Hearts) == 4 && h.length(Diamonds) == 3 {
		return Diamonds
	}
	return Clubs
}

func (h almiranteHolding) topRun(s Suit) int {
	n := 0
	for r := Ace; r >= Two && h.has(s, r); r-- {
		n++
	}
	return n
}

// Project long-suit winners only if the cashing tops can exhaust even a
// one-card-worse-than-even break. Outside tricks must actually be tops.
func (h almiranteHolding) playingTricks() int {
	total := 0
	for s := Clubs; s <= Spades; s++ {
		n, run := h.length(s), h.topRun(s)
		if n >= 6 && run >= min(13-n, (14-n)/2+1) {
			run = n
		}
		total += run
	}
	return total
}

func (h almiranteHolding) opens() string {
	points := h.hcp()
	s := h.openingSuit()
	switch {
	case points >= 22 || h.playingTricks() >= 9:
		return "2C"
	case points >= 15 && points <= 17 && h.balanced():
		return "1NT"
	case points >= 12:
		return almiranteBid(1, s)
	case points >= 5 && points <= 10 && s != Clubs && h.length(s) == 6:
		return almiranteBid(2, s)
	default:
		return "P"
	}
}

type almiranteCall struct {
	Call
	seat Player
}

type almiranteAuction []almiranteCall

func almiranteSeat(v any) (Player, bool) {
	n, ok := v.(int)
	return Player(n), ok && n >= 0 && n < 4
}

func almiranteCalls(raw any, dealer Player) (almiranteAuction, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("missing public calls")
	}
	a := make(almiranteAuction, 0, len(items))
	for _, v := range items {
		code, _ := v.(string)
		c := PassCall
		if code != "P" {
			var err error
			if c, err = ParseCall(code); err != nil {
				return nil, err
			}
		}
		a = append(a, almiranteCall{c, dealer})
		dealer = dealer.Next()
	}
	return a, nil
}

// The opening bid, the current contract bid and the two partners' bids. X
// and XX are not promises of a suit; their seats are still in the transcript.
func (a almiranteAuction) bids(you Player) (first, last almiranteCall, mine, partners []Call) {
	for _, c := range a {
		if c.Kind != CallBid {
			continue
		}
		if first.Kind != CallBid {
			first = c
		}
		last = c
		switch c.seat {
		case you:
			mine = append(mine, c.Call)
		case you.Partner():
			partners = append(partners, c.Call)
		}
	}
	return
}

func (h almiranteHolding) supports(s Suit) bool {
	return s != NoTrump && (h.length(s) >= 4 || !almiranteMajor(s) && h.length(s) == 3)
}

func (h almiranteHolding) stopper(s Suit) bool {
	return h.has(s, Ace) || h.has(s, King) && h.length(s) >= 2 || h.has(s, Queen) && h.length(s) >= 3
}

func (h almiranteHolding) controlsSlam(strain Suit) bool {
	aces := 0
	for s := Clubs; s <= Spades; s++ {
		if h.has(s, Ace) {
			aces++
		}
		// A short side suit can lose at most its first round in trumps.
		if !(h.has(s, Ace) || h.has(s, King) && h.length(s) >= 2 || strain != NoTrump && s != strain && h.length(s) <= 1) {
			return false
		}
	}
	return aces >= 2 && h.playingTricks() >= 12
}

// A partner's range is a floor attached to a recognizable sequence, never
// an estimate obtained by adding up the levels of arbitrary random bids.
// Decide has a single error boundary. The plugin's construction seed is not
// deal information: only the host's public per-decision seed may break ties.
func (b *botAlmirante) Decide(raw, legal any) (map[string]any, error) {
	move, err := b.decide(raw, legal)
	if err != nil {
		return nil, fmt.Errorf("bot_almirante: %w", err)
	}
	return move, nil
}

func (b *botAlmirante) decide(raw, legal any) (map[string]any, error) {
	view, ok := raw.(map[string]any)
	menu, menuOK := legal.(map[string]any)
	if !ok || !menuOK {
		return nil, fmt.Errorf("missing view or legal block")
	}
	you, yOK := almiranteSeat(view["you"])
	dealer, dOK := almiranteSeat(view["dealer"])
	seed, sOK := view["seed"].(int64)
	if !yOK || !dOK || !sOK {
		return nil, fmt.Errorf("missing seat, dealer or public seed")
	}
	h, err := almiranteHand(view["hand"])
	if err != nil {
		return nil, err
	}
	a, err := almiranteCalls(view["calls"], dealer)
	if err != nil {
		return nil, err
	}
	switch view["phase"] {
	case "auction":
		move, _, err := conventionMove(view, menu)
		return move, err
	case "play":
		turn, tOK := almiranteSeat(view["turn"])
		decl, cOK := almiranteSeat(view["declarer"])
		dummy, dummyOK := almiranteSeat(view["dummy"])
		code, _ := view["contract"].(string)
		con, err := ParseCall(code)
		if err != nil || con.Kind != CallBid || !tOK || !cOK || !dummyOK || dummy != decl.Partner() ||
			(turn == dummy && you != decl || turn != dummy && you != turn) {
			return nil, fmt.Errorf("inconsistent contract or controller")
		}
		p := almirantePosition{you: you, turn: turn, decl: decl, dummy: dummy, con: con, seed: seed}
		p.hands[you], p.visible[you] = h, true
		if err := p.observe(a, view["table"], view["current"]); err != nil {
			return nil, err
		}
		if exposed := view["dummy_hand"]; exposed != nil && !p.openingLead() {
			p.hands[dummy], err = almiranteHand(exposed)
			if err != nil {
				return nil, err
			}
			p.visible[dummy] = true
		}
		if !p.visible[turn] {
			return nil, fmt.Errorf("no exposed hand for the seat to play")
		}
		plays, err := almiranteCards(menu["play"])
		if err != nil {
			return nil, err
		}
		c, err := p.choose(plays)
		if err != nil {
			return nil, err
		}
		return map[string]any{"play": c.String()}, nil
	default:
		return nil, fmt.Errorf("unknown decision phase")
	}
}

type almirantePlay struct {
	seat Player
	card Card
}

type almirantePosition struct {
	you, turn, decl, dummy Player
	con                    Call
	seed                   int64
	hands                  [4]almiranteHolding
	visible                [4]bool
	spent                  almiranteHolding
	void                   [4][4]bool
	played, leads          [4][4]int
	named                  [4][4]bool
	strength               [4]int // public HCP floors used to weight sampled deals
	rounds                 [4]int // completed rounds led in each suit
	won                    [2]int
	done                   int
	current                []almirantePlay
}

func (p *almirantePosition) openingLead() bool {
	return p.done == 0 && len(p.current) == 0 && p.turn == p.decl.Next()
}

func (p *almirantePosition) winning(plays []almirantePlay) almirantePlay {
	best := plays[0]
	for _, v := range plays[1:] {
		if beats(v.card, best.card, plays[0].card.Suit(), p.con.Suit) {
			best = v
		}
	}
	return best
}

func (p *almirantePosition) observeTrick(raw any, complete bool) error {
	tr, _ := raw.(map[string]any)
	leader, ok := almiranteSeat(tr["leader"])
	list, lOK := tr["cards"].([]any)
	if !ok || !lOK || (complete && len(list) != 4) || (!complete && len(list) > 3) {
		return fmt.Errorf("invalid public trick")
	}
	seat := leader
	var plays []almirantePlay
	var led Suit
	for i, item := range list {
		row, _ := item.(map[string]any)
		who, ok := almiranteSeat(row["seat"])
		code, _ := row["card"].(string)
		c, err := ParseCard(code)
		if !ok || who != seat || err != nil || p.spent.has(c.Suit(), c.Rank()) {
			return fmt.Errorf("invalid public play at seat %s: %q", seat, code)
		}
		s := c.Suit()
		if i == 0 {
			led = s
			p.leads[seat][s]++
		} else if s != led {
			p.void[seat][led] = true
		}
		p.spent[s] |= almiranteBit(c.Rank())
		p.played[seat][s]++
		plays = append(plays, almirantePlay{who, c})
		seat = seat.Next()
	}
	if complete {
		p.done++
		p.rounds[led]++
		p.won[p.winning(plays).seat%2]++
	} else {
		if seat != p.turn {
			return fmt.Errorf("current trick does not end at %s", p.turn)
		}
		p.current = plays
	}
	return nil
}

func (p *almirantePosition) observe(a almiranteAuction, table, current any) error {
	// Interpret artificial calls through the partnership system instead of
	// treating Stayman clubs, waiting diamonds, and asks as natural suits.
	prefix := []any{}
	dealer := North
	if len(a) > 0 {
		dealer = a[0].seat
	}
	opened := false
	opener, _, _, _ := a.bids(p.you)
	for _, c := range a {
		v := map[string]any{"dealer": int(dealer), "you": int(c.seat), "calls": prefix}
		explanation := DescribeCall(v, c.Call)
		if c.Kind == CallBid {
			if !opened {
				opened = true
				if c.Level == 1 {
					p.strength[c.seat] = 12
				}
				if c.Call == BidCall(1, NoTrump) {
					p.strength[c.seat] = 15
				}
				if c.Call == BidCall(2, NoTrump) {
					p.strength[c.seat] = 20
				}
				if c.Call == BidCall(2, Clubs) {
					p.strength[c.seat] = 22
				}
			}
			switch explanation.ConventionID {
			case "natural", "one-over-one", "natural-overcall", "weak-two", "preempt", "two-over-one", "simple-raise", "limit-raise":
				if c.Suit != NoTrump {
					p.named[c.seat][c.Suit] = true
				}
			case "jacoby-transfer", "texas":
				request := explanation.MeaningKey == "transfer to the next major" || explanation.ConventionID == "texas" && c.seat != opener.seat
				if request && (c.Suit == Diamonds || c.Suit == Hearts) {
					p.named[c.seat][c.Suit+1] = true
				} else if almiranteMajor(c.Suit) {
					p.named[c.seat][c.Suit] = true
				}
			case "jacoby-2nt":
				if almiranteMajor(opener.Suit) {
					p.named[c.seat][opener.Suit] = true
				}
			}
			if explanation.ConventionID == "two-over-one" || explanation.ConventionID == "jacoby-2nt" {
				p.strength[c.seat] = max(p.strength[c.seat], 13)
			}
		}
		prefix = append(prefix, c.Call.String())
	}
	rows, ok := table.([]any)
	if !ok {
		return fmt.Errorf("missing completed tricks")
	}
	for _, row := range rows {
		if err := p.observeTrick(row, true); err != nil {
			return err
		}
	}
	return p.observeTrick(current, false)
}

// possible is a bound, not a deal: two unseen players may both possibly
// hold the same rank. A public show-out cuts only that player's bound.
func (p *almirantePosition) possible(seat Player, s Suit) uint16 {
	if p.visible[seat] {
		return p.hands[seat][s]
	}
	if p.void[seat][s] {
		return 0
	}
	unknown := almiranteFull &^ p.spent[s]
	for who, visible := range p.visible {
		if visible {
			unknown &^= p.hands[who][s]
		}
	}
	return unknown
}

func (p *almirantePosition) enemies(s Suit) uint16 {
	left := p.turn.Next()
	return p.possible(left, s) | p.possible(left.Partner(), s)
}

func (p *almirantePosition) ruffRisk(s Suit) bool {
	trump := p.con.Suit
	if trump == NoTrump || s == trump {
		return false
	}
	left := p.turn.Next()
	for _, enemy := range []Player{left, left.Partner()} {
		if p.possible(enemy, s) == 0 && p.possible(enemy, trump) != 0 {
			return true
		}
	}
	return false
}

type almirantePlan struct {
	tops                  [4]int
	winners, losers, need int
	spare                 int // more tricks we can lose and still make
}

func (p *almirantePosition) plan() almirantePlan {
	own, other := p.hands[p.turn], p.hands[p.turn.Partner()]
	var plan almirantePlan
	for s := Clubs; s <= Spades; s++ {
		enemies := p.enemies(s)
		limit := bits.Len16(enemies)
		tops := bits.OnesCount16((own[s] | other[s]) >> limit)
		// Both hands have to follow: AK opposite QJ is only two tricks.
		plan.tops[s] = min(tops, max(own.length(s), other.length(s)))
		if !p.ruffRisk(s) {
			plan.winners += plan.tops[s]
		}
	}
	plan.winners = min(plan.winners, 13-p.done)
	plan.losers = 13 - p.done - plan.winners
	plan.need = 6 + p.con.Level - p.won[p.decl%2]
	plan.spare = 7 - p.con.Level - p.won[p.decl.Next()%2]
	return plan
}

// A tenace is in an actual visible hand: two high ranks sandwich one
// missing, still-live honour (AQ, KJ, QT). Never finesse into thin air.
func (p *almirantePosition) tenace(h almiranteHolding, s Suit) Rank {
	for high := Ace; high >= Queen; high-- {
		if h.has(s, high) && h.has(s, high-2) && p.enemies(s)&almiranteBit(high-1) != 0 {
			return high - 2
		}
	}
	return 0
}

func (p *almirantePosition) declarerLead(c Card, plan almirantePlan) int {
	s, r := c.Suit(), c.Rank()
	own, other := p.hands[p.turn], p.hands[p.turn.Partner()]
	enemies := p.enemies(s)
	master := enemies&almiranteHigher(r) == 0
	risk := p.ruffRisk(s)
	// Draw outstanding trumps from strength (or low towards strength).
	if s == p.con.Suit && enemies != 0 && plan.tops[s] > 0 {
		if master {
			return 900 + int(r)
		}
		if other[s] != 0 && enemies&almiranteHigher(other.top(s)) == 0 {
			return 870 - int(r)
		}
	}
	if master && !risk {
		return 700 + 14*plan.tops[s] + own.length(s) + int(r)
	}
	// A useful ruff in the short hand is safer than losing the lead to
	// establish a side suit. Do not invite an already demonstrated overruff.
	trump := p.con.Suit
	if trump != NoTrump && s != trump && other[s] == 0 && other[trump] != 0 && !risk {
		return 610 - int(r)
	}
	if !risk && other[s] != 0 && p.enemies(s)&almiranteHigher(other.top(s)) == 0 &&
		other.length(s) > own.length(s) {
		return 550 - int(r) // entry to the longer hand's cashing winners
	}
	if !risk && plan.losers > plan.spare && p.tenace(other, s) != 0 {
		return 480 - int(r)
	}
	// Force out an outstanding honour from a long touching sequence;
	// otherwise lead low to establish length and preserve entries.
	score := 14*max(own.length(s), other.length(s)) - int(r)
	if r == own.top(s) && r >= Ten && own.has(s, r-1) {
		score += 95
	}
	if risk {
		score -= 160
	}
	return score
}

// Rank ordered lead in a defence suit: top of a sequence, fourth from
// length, low from three, high from a small doubleton. After a suit has
// been played, ranks separated only by spent cards form a sequence too.
func (p *almirantePosition) defensiveLead(c Card) (int, bool) {
	s, r := c.Suit(), c.Rank()
	hand := p.hands[p.turn]
	n, top := hand.length(s), hand.top(s)
	var ranks []Rank
	for k := Ace; k >= Two; k-- {
		if hand.has(s, k) {
			ranks = append(ranks, k)
		}
	}
	sequence := 0
	for k := top; k >= Two; k-- {
		if hand.has(s, k) {
			sequence++
		} else if !p.spent.has(s, k) {
			break
		}
	}
	seq := top >= Ten && (sequence >= 3 || top == Ace && sequence >= 2)
	wanted := ranks[n-1]
	switch {
	case seq || p.rounds[s] > 0 && p.enemies(s)&almiranteHigher(top) == 0:
		wanted = top
	case p.con.Suit != NoTrump && top == Ace:
		wanted = Ace // never underlead an unsupported ace in a suit contract
	case n >= 4:
		wanted = ranks[3]
	case n == 2 && top < Ten:
		wanted = top
	}
	if r != wanted {
		return 0, false
	}
	score := 12 * n
	if seq {
		score += 55
	}
	partner := p.turn.Partner()
	if p.named[partner][s] {
		score += 95
	}
	if p.leads[partner][s] > 0 {
		score += 55
	}
	if p.rounds[s] > 0 && p.enemies(s)&almiranteHigher(top) == 0 {
		score += 80
	}
	if p.named[p.decl][s] || p.named[p.dummy][s] {
		score -= 48
		if top == Ace && !seq {
			score -= 95
		}
	}
	if p.ruffRisk(s) || s == p.con.Suit && !seq {
		score -= 135
	}
	return score, true
}

// After our card, which opposing ranks can still beat the current winner?
// Incorporates exposed dummy, known voids, and whether a ruff is possible.
func (p *almirantePosition) threatsAfter(c Card) int {
	led := p.current[0].card.Suit()
	s := c.Suit()
	var higher, ruffs uint16
	seat := p.turn.Next()
	for i := len(p.current) + 1; i < 4; i++ {
		if !seat.SameSide(p.turn) {
			if s == led || p.possible(seat, led) == 0 {
				higher |= p.possible(seat, s) & almiranteHigher(c.Rank())
			}
			if p.con.Suit != NoTrump && s != p.con.Suit && p.possible(seat, led) == 0 {
				ruffs |= p.possible(seat, p.con.Suit)
			}
		}
		seat = seat.Next()
	}
	return bits.OnesCount16(higher) + bits.OnesCount16(ruffs)
}

func (p *almirantePosition) holdUp(s Suit, plan almirantePlan) bool {
	if p.con.Suit != NoTrump || plan.spare <= 0 || plan.winners >= plan.need ||
		(!p.named[p.decl.Next()][s] && !p.named[p.dummy.Next()][s] && p.current[0].card.Rank() < Queen) {
		return false
	}
	own, other := p.hands[p.turn], p.hands[p.turn.Partner()]
	combined := own[s] | other[s]
	if combined&almiranteBit(Ace) == 0 || combined&almiranteBit(King) != 0 || plan.tops[s] > 1 {
		return false
	}
	if p.possible(p.decl.Next(), s) == 0 || p.possible(p.dummy.Next(), s) == 0 {
		return false // their communications are already severed
	}
	length := own.length(s) + other.length(s) + p.played[p.turn][s] + p.played[p.turn.Partner()][s]
	return p.rounds[s] < min(2, 7-length)
}

func (p *almirantePosition) cover(c Card) bool {
	lead := p.current[0]
	s, r := lead.card.Suit(), lead.card.Rank()
	if r < Ten || r >= Ace || c.Suit() != s || c.Rank() <= r {
		return false
	}
	if p.visible[lead.seat] && p.hands[lead.seat].has(s, r-1) {
		return false // cover the last of touching honours, not the first
	}
	// An unplayed intermediary must still be possible in partner's hand,
	// or in ours: covering consumes two opposing honours for a reason.
	lower := almiranteBit(r - 1)
	return (p.possible(p.turn.Partner(), s)|p.hands[p.turn][s])&lower != 0
}

func (p *almirantePosition) follow(c Card, plan almirantePlan) int {
	led, best := p.current[0].card.Suit(), p.winning(p.current)
	s, r := c.Suit(), int(c.Rank())
	partnerUp := best.seat.SameSide(p.turn)
	win := beats(c, best.card, led, p.con.Suit)
	cost := r
	if s != led {
		if s == p.con.Suit {
			cost += 40
		}
		if p.enemies(s)&almiranteHigher(c.Rank()) == 0 {
			cost += 32
		}
		if p.hands[p.turn].stopper(s) && r >= int(Queen) {
			cost += 18
		}
	}
	if !win {
		return -cost // duck/follow small; when void, protect trumps and entries
	}
	if partnerUp && (p.threatsAfter(best.card) == 0 || s != led) {
		return -120 - cost // never ruff or overtake partner's secure trick
	}
	declarer := p.turn.SameSide(p.decl)
	if declarer && !partnerUp && s == led && c.Rank() == Ace && p.holdUp(s, plan) {
		return -100 - cost
	}
	if declarer && len(p.current) == 2 && p.current[0].seat == p.turn.Partner() &&
		s == led && Rank(r) == p.tenace(p.hands[p.turn], s) && plan.winners < plan.need && plan.spare > 0 {
		return 850 - cost
	}
	if !declarer && len(p.current) == 1 && s == led && !p.cover(c) {
		// Second hand low, except to take a certain winner which will
		// otherwise disappear (a singleton, or dummy can ruff next time).
		if p.hands[p.turn].length(s) > 1 && !p.ruffRisk(s) {
			return -100 - cost
		}
	}
	if declarer && len(p.current) == 1 && s == led {
		// Let the fourth hand take the trick when it has the master;
		// second hand need not spend another winner from the same side.
		other := p.hands[p.turn.Partner()]
		if other[s] != 0 && other.top(s) > best.card.Rank() && p.enemies(s)&almiranteHigher(other.top(s)) == 0 {
			return -100 - cost
		}
	}
	// Third hand as high as necessary; in fourth hand every winner is
	// safe, so the same rule spends the cheapest winning rank.
	return 650 - 18*p.threatsAfter(c) - cost
}

// Break only genuine strategic ties. The order of host lists or Go maps
// never matters; a new instance with the same public seed gives the same card.
func almiranteTie(seed int64, c Card) uint64 {
	x := uint64(seed) + (uint64(c)+1)*0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func (p *almirantePosition) choose(offered []Card) (Card, error) {
	for who := range p.hands {
		for s := Clubs; s <= Spades; s++ {
			p.hands[who][s] &^= p.spent[s]
		}
	}
	plan := p.plan()
	rollouts := p.rolloutScores(offered)
	var choice Card
	var best int
	var tie uint64
	found := false
	for _, c := range offered {
		if !p.hands[p.turn].has(c.Suit(), c.Rank()) {
			continue // neither an unseen hand nor a spent card may supply a play
		}
		var score int
		switch {
		case len(p.current) > 0:
			score = p.follow(c, plan)
		case p.turn.SameSide(p.decl):
			score = p.declarerLead(c, plan)
		default:
			var ok bool
			if score, ok = p.defensiveLead(c); !ok {
				continue
			}
		}
		// Rollouts refine planning; in the small endgame exact double-dummy
		// outcomes dominate positional heuristics.
		weight := 1
		if 13-p.done <= 2 {
			weight = 1000
		}
		score += weight * rollouts[c]
		t := almiranteTie(p.seed, c)
		if !found || score > best || score == best && t > tie {
			choice, best, tie, found = c, score, t, true
		}
	}
	if !found {
		return 0, fmt.Errorf("no unspent, visible card for the planned play in host offer %v", offered)
	}
	return choice, nil
}
