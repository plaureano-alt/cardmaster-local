package king

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"sync"
)

func (b *botPlayer) decideAstra(view, legal any) (map[string]any, error) {
	v, ok := view.(map[string]any)
	l, menu := legal.(map[string]any)
	if !ok || !menu {
		return nil, fmt.Errorf("view: expected public view and legal objects")
	}
	you, ok := astraInt(v["you"], 0, NSeats-1)
	declarer, dec := astraInt(v["declarer"], -1, NSeats-1)
	a, auction := v["auction"].(map[string]any)
	beneficiado, owner := astraInt(a["dono"], 0, NSeats-1)
	if !ok || !dec || !auction || !owner {
		return nil, fmt.Errorf("view: invalid seat, declarer or beneficiado")
	}
	hand, mask, err := astraCards(v["hand"])
	if err != nil || len(hand) == 0 {
		return nil, fmt.Errorf("view: invalid hand %v (%v)", v["hand"], err)
	}
	pass, ok := l["pass"].(bool)
	bids, bidList := l["bid"].([]any)
	plays, playList := l["play"].([]any)
	if !ok || !bidList || !playList {
		return nil, fmt.Errorf("view: malformed legal menu")
	}
	p := astraPosition{you: you, hand: hand, seen: mask}
	seed := mixSeed(b.seed, int64(mask)^int64(you+4*beneficiado)<<52)
	switch v["phase"] {
	case "playing":
		if pass || len(bids) != 0 || declarer != -1 {
			return nil, fmt.Errorf("view: auction action during play")
		}
		cards, err := p.readPlay(v, l, beneficiado)
		if err != nil {
			return nil, fmt.Errorf("view: %w", err)
		}
		for _, c := range p.record {
			seed = mixSeed(seed, int64(astraIndex(c)+1))
		}
		return p.play(cards, rand.New(rand.NewSource(seed)))
	case "auction":
		history, h := v["history"].([]any)
		won, w := v["tricks_won"].(map[string]any)
		voices, _ := l["auction_decision"].([]any)
		if (!pass && (declarer != you || len(voices) == 0)) || len(plays) != 0 || len(hand) != 13 || !h || len(history) != 0 || !w || len(won) != 0 || v["trick"] != nil || v["contract"] != nil || v["trump"] != nil {
			return nil, fmt.Errorf("view: not an actionable auction turn")
		}
		if declarer == you {
			return beneficiadoAuctionDecision(a, l, astraOwnerEvaluation(hand))
		}
		if move := ultimatumResponse(a, l, EvaluateBids(hand, DefaultBidPolicyWeights())); move != nil {
			return move, nil
		}
		return p.auction(v, bids, beneficiado, declarer, rand.New(rand.NewSource(seed)))
	default:
		return nil, fmt.Errorf("view: unknown phase %v", v["phase"])
	}
}

// declareAstra compares its own hand's estimated positive trick yields. It
// breaks equal yields toward no trump, self-leading with two aces to cash;
// otherwise it asks its left to open. No sampled deal or random state is used.
func (b *botPlayer) declareAstra(v, l map[string]any) (map[string]any, error) {
	hand, menu, err := declarationInputs(v, l)
	if err != nil {
		return nil, err
	}
	e := EvaluateBids(hand, DefaultBidPolicyWeights())
	aces := 0
	for _, c := range hand {
		if c.Rank == Ace {
			aces++
		}
	}
	best, score := 0, -1e9
	for i, d := range menu {
		suit, suited := d["trump"].(string)
		value := -1e8
		for _, estimate := range e.Candidates {
			if estimate.Contract == FestaDown {
				continue
			}
			if string(estimate.Trump) == suit {
				value = estimate.Tricks * 100
				if !suited {
					value += 2
					if (aces >= 2) == (d["first_leader"] == "self") {
						value++
					}
				}
			}
		}
		if value > score {
			best, score = i, value
		}
	}
	return map[string]any{"set_trump": menu[best]}, nil
}

// A position contains only the addressed hand and attributed public plays.
// The flat record is replayed on EACH sampled deal before branching on moves.
type astraPosition struct {
	you, first int
	contract   Contract
	trump      *Suit
	hand       []Card
	record     []Card
	played     [NSeats][]Card
	seen       uint64
	forbidden  [NSeats]uint64 // cards the seat cannot still hold
}

var astraDeck = func() (deck [52]Card) {
	for i, suit := range []Suit{Clubs, Diamonds, Hearts, Spades} {
		for j, rank := range []Rank{Two, Three, Four, Five, Six, Seven, Eight, Nine, Ten, Jack, Queen, King, Ace} {
			deck[13*i+j] = Card{rank, suit}
		}
	}
	return
}()

func astraIndex(c Card) int  { return 13*suitOrderIndex(c.Suit) + rankStrength[c.Rank] - 2 }
func astraBit(c Card) uint64 { return 1 << astraIndex(c) }

// Which extra card in your hand would make this observed play illegal? Ask
// LegalMoves, including on leads and on KH's forced opportunities. One such
// witness suffices for King's card restrictions. Full engine replay checks
// the joint deal as well. The immutable probes contain no game-specific data.
var astraWitnesses = sync.OnceValue(func() map[Contract]*[5][52]uint64 {
	out := make(map[Contract]*[5][52]uint64)
	for _, c := range []Contract{NoTricks, NoHearts, NoQueens, NoKingsJacks, NoKingOfHearts, LastTwoTricks, FestaUp, FestaDown, FestaNoTrump} {
		m := new([5][52]uint64)
		t := Table{Contract: c, Hands: [][]Card{make([]Card, 2), nil, nil, nil}}
		for led := 0; led <= 4; led++ {
			t.Plays = nil
			if led < 4 {
				t.Plays = []Card{astraDeck[13*led]}
			}
			for i, played := range astraDeck {
				t.Hands[0][0] = played
				for j, extra := range astraDeck {
					t.Hands[0][1] = extra
					legal, _ := t.LegalMoves(0) // dealt, unsettled, valid seat
					if !containsCard(legal, played) {
						m[led][i] |= 1 << j
					}
				}
			}
		}
		out[c] = m
	}
	return out
})

func astraInt(v any, lo, hi int) (int, bool) {
	var n int
	switch x := v.(type) {
	case int:
		n = x
	case float64: // JSON round-trip; never coerce a fraction or a missing seat to 0.
		if x < float64(lo) || x > float64(hi) || float64(int(x)) != x {
			return 0, false
		}
		n = int(x)
	default:
		return 0, false
	}
	return n, n >= lo && n <= hi
}

func astraCard(v any) (Card, error) {
	s, ok := v.(string)
	if ok {
		if c, err := ParseCard(s); err == nil && c.String() == s {
			return c, nil
		}
	}
	return Card{}, fmt.Errorf("invalid canonical card %v", v)
}

func astraCards(raw any) ([]Card, uint64, error) {
	list, ok := raw.([]any)
	if !ok || len(list) > 13 {
		return nil, 0, fmt.Errorf("expected card list of length 0..13")
	}
	out := make([]Card, 0, len(list))
	var mask uint64
	for _, x := range list {
		c, err := astraCard(x)
		if err != nil {
			return nil, 0, err
		}
		if mask&astraBit(c) != 0 {
			return nil, 0, fmt.Errorf("duplicate %s", c)
		}
		mask |= astraBit(c)
		out = append(out, c)
	}
	return out, mask, nil
}

func astraBid(x any) (Bid, error) {
	s, ok := x.(string)
	if ok {
		if b, err := ParseBid(s); err == nil && b.String() == s {
			return b, nil
		}
	}
	return Bid{}, fmt.Errorf("invalid canonical bid %v", x)
}

func (p *astraPosition) readContract(v map[string]any, beneficiado int) error {
	x, exists := v["trump"]
	if !exists {
		return fmt.Errorf("missing trump")
	}
	if x != nil {
		s, ok := x.(string)
		suit := Suit(s)
		if !ok || suitOrderIndex(suit) >= 4 {
			return fmt.Errorf("invalid trump %v", x)
		}
		p.trump = &suit
	}
	award := AuctionResult{Owner: beneficiado}
	switch c := v["contract"].(type) {
	case string:
		p.contract = Contract(c)
		if !IsNegativeContract(p.contract) && !maoContracts[p.contract] {
			return fmt.Errorf("unknown contract %q", c)
		}
	case map[string]any:
		owner, ok := astraInt(c["owner"], 0, NSeats-1)
		buyer, given := c["buyer"]
		bid, isString := c["bid"].(string)
		if !ok || !given || !isString {
			return fmt.Errorf("malformed auction award")
		}
		award.Owner = owner
		if buyer == nil {
			if owner != beneficiado || bid != "" {
				return fmt.Errorf("invalid beneficiado retake")
			}
			p.contract = FestaDown
			if p.trump != nil {
				p.contract = FestaUp
			} else if c["kind"] == string(FestaNoTrump) {
				p.contract = FestaNoTrump
			}
		} else {
			seat, ok := astraInt(buyer, 0, NSeats-1)
			b, err := astraBid(bid)
			if !ok || seat != owner || seat == beneficiado || err != nil || v["auction"].(map[string]any)["current_bid"] != bid {
				return fmt.Errorf("inconsistent sold contract: %v", c)
			}
			award.Buyer = &seat
			p.contract = FestaDown
			if b.Direction == Up {
				p.contract = FestaNoTrump
				if p.trump != nil {
					p.contract = FestaUp
				}
			}
		}
	default:
		return fmt.Errorf("missing or invalid contract")
	}
	if (p.contract == FestaUp) != (p.trump != nil) {
		return fmt.Errorf("contract %s conflicts with trump", p.contract)
	}
	if first, ok := astraInt(v["first_leader"], 0, NSeats-1); ok {
		award.FirstLeader = &first
	}
	p.first = award.OpeningLeader(p.contract)
	return nil
}

// readTrick checks clockwise attribution and chronological impossibilities,
// including an observed discard followed later by a card in the led suit.
func (p *astraPosition) readTrick(raw any, leader, minPlays, maxPlays int) ([]Card, error) {
	m, ok := raw.(map[string]any)
	lead, valid := astraInt(m["lead"], 0, NSeats-1)
	plays, list := m["plays"].([]any)
	if !ok || !valid || lead != leader || !list || len(plays) < minPlays || len(plays) > maxPlays {
		return nil, fmt.Errorf("expected lead %d, %d..%d attributed plays", leader, minPlays, maxPlays)
	}
	out := make([]Card, 0, len(plays))
	led := 4
	probes := astraWitnesses()[p.contract]
	for i, x := range plays {
		play, ok := x.(map[string]any)
		seat, valid := astraInt(play["seat"], 0, NSeats-1)
		if !ok || !valid || seat != (lead+i)%NSeats {
			return nil, fmt.Errorf("invalid attribution at play %d", i)
		}
		c, err := astraCard(play["card"])
		if err != nil {
			return nil, err
		}
		bit := astraBit(c)
		if p.seen&bit != 0 || p.forbidden[seat]&bit != 0 {
			return nil, fmt.Errorf("seat %d cannot hold %s at play %d", seat, c, i)
		}
		p.seen |= bit
		p.forbidden[seat] |= probes[led][astraIndex(c)]
		p.played[seat] = append(p.played[seat], c)
		p.record = append(p.record, c)
		out = append(out, c)
		if i == 0 {
			led = suitOrderIndex(c.Suit)
		}
	}
	return out, nil
}

func (p *astraPosition) readPlay(v, l map[string]any, beneficiado int) ([]Card, error) {
	if err := p.readContract(v, beneficiado); err != nil {
		return nil, err
	}
	history, ok := v["history"].([]any)
	if !ok || len(history) > 12 {
		return nil, fmt.Errorf("missing or invalid trick history")
	}
	lead := p.first
	var won [NSeats]int
	for i, h := range history {
		cards, err := p.readTrick(h, lead, 4, 4)
		if err != nil {
			return nil, fmt.Errorf("trick %d: %w", i+1, err)
		}
		lead = (lead + TrickWinner(cards, p.trump)) % NSeats
		won[lead]++
	}
	counts, ok := v["tricks_won"].(map[string]any)
	var published [NSeats]int
	if !ok {
		return nil, fmt.Errorf("missing tricks_won")
	}
	for key, x := range counts {
		seat, err := strconv.Atoi(key)
		n, ok := astraInt(x, 0, 13)
		if err != nil || seat < 0 || seat >= NSeats || strconv.Itoa(seat) != key || !ok {
			return nil, fmt.Errorf("invalid tricks_won entry %q", key)
		}
		published[seat] = n
	}
	if won != published {
		return nil, fmt.Errorf("tricks_won %v disagrees with record %v", published, won)
	}
	t := Table{Hands: make([][]Card, NSeats), Leader: lead, Contract: p.contract, Trump: p.trump}
	if x := v["trick"]; x != nil {
		var err error
		t.Plays, err = p.readTrick(x, lead, 1, 3)
		if err != nil {
			return nil, fmt.Errorf("current trick: %w", err)
		}
	}
	if t.TurnSeat() != p.you || len(p.hand)+len(p.played[p.you]) != 13 {
		return nil, fmt.Errorf("record inconsistent with seat %d and its %d cards", p.you, len(p.hand))
	}
	for _, c := range p.hand {
		if p.forbidden[p.you]&astraBit(c) != 0 {
			return nil, fmt.Errorf("seat %d cannot still hold %s", p.you, c)
		}
	}
	t.Hands[p.you] = p.hand
	engine, err := t.LegalMoves(p.you)
	if err != nil {
		return nil, err
	}
	cards, mask, err := astraCards(l["play"])
	if err != nil {
		return nil, err
	}
	var engineMask uint64
	for _, c := range engine {
		engineMask |= astraBit(c)
	}
	if mask != engineMask {
		return nil, fmt.Errorf("play menu differs from engine: host %v, engine %v", cards, engine)
	}
	return cards, nil
}

// Count assignments of distinct unseen cards to the three hidden hands. At
// remaining capacities (a,b,c), the next card index is fixed by a+b+c. An
// edge is weighted by its number of feasible completions: sampling is uniform
// over consistent deals with no retry budget and no seat-order bias. Even
// the unconstrained opening count, 39!/(13!)^3, fits in int64.
type astraSampler struct {
	seat    [3]int
	left    [3]int
	cards   []Card
	allowed []uint8
	ways    [14][14][14]int64
}

func (p *astraPosition) sampler() (*astraSampler, error) {
	s := new(astraSampler)
	for j := range s.seat {
		seat := (p.you + 1 + j) % NSeats
		s.seat[j] = seat
		s.left[j] = 13 - len(p.played[seat])
	}
	for _, c := range astraDeck {
		bit := astraBit(c)
		if p.seen&bit != 0 {
			continue
		}
		var mask uint8
		for j, seat := range s.seat {
			if p.forbidden[seat]&bit == 0 {
				mask |= 1 << j
			}
		}
		s.cards = append(s.cards, c)
		s.allowed = append(s.allowed, mask)
	}
	a, b, c := s.left[0], s.left[1], s.left[2]
	if a+b+c != len(s.cards) {
		return nil, fmt.Errorf("%d hidden slots for %d unseen cards", a+b+c, len(s.cards))
	}
	s.ways[0][0][0] = 1
	for i := 0; i <= a; i++ {
		for j := 0; j <= b; j++ {
			for k := 0; k <= c; k++ {
				if i+j+k == 0 {
					continue
				}
				mask := s.allowed[len(s.cards)-i-j-k]
				var n int64
				if i > 0 && mask&1 != 0 {
					n += s.ways[i-1][j][k]
				}
				if j > 0 && mask&2 != 0 {
					n += s.ways[i][j-1][k]
				}
				if k > 0 && mask&4 != 0 {
					n += s.ways[i][j][k-1]
				}
				s.ways[i][j][k] = n
			}
		}
	}
	if s.ways[a][b][c] == 0 {
		return nil, fmt.Errorf("no deal satisfies remaining capacities %v and public plays", s.left)
	}
	return s, nil
}

func (s *astraSampler) deal(p *astraPosition, rng *rand.Rand) [][]Card {
	hands := make([][]Card, NSeats)
	for seat := range hands {
		hands[seat] = append(make([]Card, 0, 13), p.played[seat]...)
	}
	hands[p.you] = append(hands[p.you], p.hand...)
	left := s.left
	for i, c := range s.cards {
		x := rng.Int63n(s.ways[left[0]][left[1]][left[2]])
		for j, seat := range s.seat {
			if left[j] == 0 || s.allowed[i]&(1<<j) == 0 {
				continue
			}
			left[j]--
			w := s.ways[left[0]][left[1]][left[2]]
			if x < w {
				hands[seat] = append(hands[seat], c)
				break
			}
			x -= w
			left[j]++
		}
	}
	return hands
}

const (
	astraGoal   = iota // pursue this contract's scoring objective
	astraSafe          // cautious leads and small discards
	astraDanger        // actively shed danger
	astraModels
)

var astraPenalties = func() map[Contract]uint64 {
	m := map[Contract]uint64{}
	for c := range negativeContracts {
		for _, card := range PenaltyCards(c) {
			m[c] |= astraBit(card)
		}
	}
	return m
}()

// A cheap continuation policy, not a scoring or legality oracle. Cash honours
// in up games. In down games shed dangerous winners, create voids, and use a
// penalty-free last seat to unload an otherwise costly high card.
func astraChoice(t *Table, seat int, cards []Card, style int) Card {
	if len(cards) == 1 {
		return cards[0] // forced continuation, checked by playCard
	}
	// All continuation models compete for positive tricks. The negative safe
	// and danger policies must never act as cooperative ducking opponents.
	if isPositiveCaptureContract(t.Contract) {
		style = astraGoal
	}
	if style != astraGoal {
		var buf [NSeats]policyTrickPlay
		ctx := policyPlayContext{you: seat, trump: t.Trump, contract: t.Contract, completedTricks: len(t.Tricks), currentTrick: buf[:len(t.Plays)]}
		for i, c := range t.Plays {
			ctx.currentTrick[i].Card = c
		}
		ctx.kingHeartsSafe = holdsKingOfHearts(t.Hands[seat]) || holdsKingOfHearts(t.Plays)
		for _, trick := range t.Tricks {
			ctx.kingHeartsSafe = ctx.kingHeartsSafe || holdsKingOfHearts(trick.Plays)
		}
		if style == astraDanger {
			return dangerAvoiderChoice(ctx, cards)
		}
		return safeLeadChoice(ctx, cards)
	}
	var length [4]int
	for _, c := range t.Hands[seat] {
		length[suitOrderIndex(c.Suit)]++
	}
	penalties := astraPenalties[t.Contract]
	danger := t.Contract == NoTricks || t.Contract == FestaDown || t.Contract == LastTwoTricks && len(t.Tricks) >= 11
	for _, c := range t.Plays {
		danger = danger || penalties&astraBit(c) != 0
	}
	var buf [NSeats]Card
	n := copy(buf[:], t.Plays)
	positive := isPositiveCaptureContract(t.Contract)
	bestValue := -10000
	var best Card
	for _, c := range cards {
		r := rankStrength[c.Rank]
		l := length[suitOrderIndex(c.Suit)]
		penalty := penalties&astraBit(c) != 0
		buf[n] = c
		wins := n > 0 && TrickWinner(buf[:n+1], t.Trump) == n
		value := 0
		switch {
		case positive && n == 0:
			value = 5*r + l
			if t.Trump != nil && c.Suit == *t.Trump && l >= 4 {
				value += 12
			}
		case positive && wins:
			value = 100 + r
			if n == 3 {
				value = 100 - r
			}
		case positive:
			value = -r
			if t.Trump != nil && c.Suit == *t.Trump {
				value -= 16
			}
		case n == 0:
			value = -4*r - 3*l
			if penalty {
				value -= 32
			}
		case !wins:
			value = 4*r - 2*l
			if penalty {
				value += 80
			}
		case n == 3 && !danger && !penalty:
			value = 4*r - 2*l - 2
		case n == 3:
			value = -100 + r
			if penalty {
				value -= 60
			}
		default:
			value = -80 - r
			if penalty {
				value -= 60
			}
		}
		if value > bestValue || value == bestValue && weaker(c, best) {
			best, bestValue = c, value
		}
	}
	return best
}

// Infer opponents' continuation styles on the SAMPLED hands: moves that a
// style would not have chosen are evidence against it. Keep a mixture rather
// than assuming that all opponents maximize (or all avoid) tricks in a mão de leilão.
func (p *astraPosition) replay(hands [][]Card, rng *rand.Rand) (*Table, [NSeats]int, error) {
	t := &Table{Hands: hands, Contract: p.contract, Trump: p.trump, Leader: p.first}
	var misses [NSeats][astraModels]int
	var styles [NSeats]int
	for i, c := range p.record {
		s := t.TurnSeat()
		if s != p.you {
			legal, err := t.LegalMoves(s)
			if err != nil {
				return nil, styles, err
			}
			if len(legal) > 1 {
				for m := 0; m < astraModels; m++ {
					if astraChoice(t, s, legal, m) != c {
						misses[s][m]++
					}
				}
			}
		}
		if err := t.playCard(s, c); err != nil {
			return nil, styles, fmt.Errorf("replay play %d (%s): %w", i+1, c, err)
		}
	}
	for seat, ms := range misses {
		if seat == p.you {
			continue
		}
		low := slices.Min(ms[:])
		var w [astraModels]int
		for m, v := range ms {
			w[m] = 1 << max(0, 8-2*(v-low))
		}
		x := rng.Intn(w[0] + w[1] + w[2])
		for m, n := range w {
			if x < n {
				styles[seat] = m
				break
			}
			x -= n
		}
	}
	return t, styles, nil
}

func astraFinish(t *Table, styles [NSeats]int, you int) (int, error) {
	for len(t.Tricks) < 13 {
		seat := t.TurnSeat()
		legal, err := t.LegalMoves(seat)
		if err != nil {
			return 0, err
		}
		if len(legal) == 0 {
			return 0, fmt.Errorf("empty hand on turn %d", seat)
		}
		if err = t.playCard(seat, astraChoice(t, seat, legal, styles[seat])); err != nil {
			return 0, err
		}
	}
	return t.Scores()[you], nil
}

func (p *astraPosition) play(cards []Card, rng *rand.Rand) (map[string]any, error) {
	if len(cards) == 0 {
		return nil, fmt.Errorf("no candidate: empty play menu")
	}
	s, err := p.sampler()
	if err != nil {
		return nil, fmt.Errorf("deal: %w", err)
	}
	// Common random numbers: all candidates see the same deals AND opponent
	// policies. Equal sample counts mean we can compare sums without rounding.
	samples := max(6, min(24, 72/len(cards)))
	if len(cards) == 1 {
		samples = 1
	}
	sums := make([]int, len(cards))
	var root *Table
	for i := 0; i < samples; i++ {
		var styles [NSeats]int
		root, styles, err = p.replay(s.deal(p, rng), rng)
		if err != nil {
			return nil, fmt.Errorf("deal: %w", err)
		}
		for j, c := range cards {
			t := *root
			t.Hands = cloneHands(root.Hands)
			t.Plays = slices.Clone(root.Plays)
			t.Tricks = slices.Clone(root.Tricks)
			if err := t.playCard(p.you, c); err != nil {
				return nil, fmt.Errorf("rollout: root %s: %w", c, err)
			}
			value, err := astraFinish(&t, styles, p.you)
			if err != nil {
				return nil, fmt.Errorf("rollout: after %s: %w", c, err)
			}
			sums[j] += value
		}
	}
	best := slices.Max(sums)
	tied := make([]Card, 0, len(cards))
	for j, c := range cards {
		if sums[j] == best {
			tied = append(tied, c)
		}
	}
	return map[string]any{"play": astraChoice(root, p.you, tied, astraGoal).String()}, nil
}

// Restore only the public auction fields BidAccepted needs. The live view has
// no current_bidder: on a bidding turn the preceding STILL ACTIVE speaker
// made the standing offer (the intervening speakers passed and are locked
// out). At a closed auction that speaker is the sole surviving bidder.
func astraAuctionState(raw map[string]any, beneficiado, you, declarer int) (*Auction, error) {
	a := NewAuction(beneficiado)
	active, ok := raw["active_bidders"].([]any)
	gate, flag := raw["eight_plus_offered"].(bool)
	if !ok || !flag || len(active) > len(a.Bidders) || len(active) == 0 && declarer < 0 {
		return nil, fmt.Errorf("invalid active bidders or 8+ flag")
	}
	for _, seat := range a.Bidders {
		a.Passed[seat] = true
	}
	prev := -1
	for _, x := range active {
		s, ok := astraInt(x, 0, NSeats-1)
		i := a.indexOf(s)
		if !ok || i <= prev {
			return nil, fmt.Errorf("invalid speech order %v", active)
		}
		a.Passed[s] = false
		prev = i
	}
	a.EightPlusOffered = gate
	a.AfterCurto, _ = raw["after_curto"].(bool)
	answer := declarer >= 0
	a.curtoPending = a.AfterCurto && !answer
	a.EightOrNulosPending, _ = raw["eight_or_nulos_pending"].(bool)
	validSpeaker := func() bool {
		return answer && a.Closed() && declarer == beneficiado && you == beneficiado || !answer && !a.Closed() && a.IsActive(you)
	}
	x, present := raw["current_bid"]
	if !present {
		return nil, fmt.Errorf("missing current_bid")
	}
	seats := a.Active()
	if x == nil {
		if gate || raw["current_bidder"] != nil || !answer && (len(seats) == 0 || seats[0] != you) {
			return nil, fmt.Errorf("inconsistent opening auction")
		}
		if !validSpeaker() {
			return nil, fmt.Errorf("seat %d cannot speak", you)
		}
		return a, nil
	}
	b, err := astraBid(x)
	if err != nil {
		return nil, err
	}
	if gate != (b.Direction == Up && b.Tricks >= 8) {
		return nil, fmt.Errorf("standing bid %s disagrees with 8+ gate", b)
	}
	leader := -1
	if len(seats) > 0 {
		leader = seats[0]
	}
	if !answer {
		leader = seats[(slices.Index(seats, you)+len(seats)-1)%len(seats)]
	}
	if x, present := raw["current_bidder"]; present {
		seat, ok := astraInt(x, 0, NSeats-1)
		if !ok || seat == beneficiado || !a.AfterCurto && seat != leader {
			return nil, fmt.Errorf("standing bidder disagrees with speech order")
		}
		leader = seat
	}
	if leader < 0 {
		return nil, fmt.Errorf("standing offer without current_bidder")
	}
	a.Best = &b
	a.Leader = &leader
	if !validSpeaker() {
		return nil, fmt.Errorf("seat %d cannot speak", you)
	}
	return a, nil
}

// astraUpContract supplies Astra's own positive rollout estimate, not a
// declaration for another player. Net and Affordable remain bid-policy
// estimates; live Scores() includes the full buyer-to-beneficiado payment.
func astraUpContract(e BidEvaluation) (Contract, *Suit, error) {
	for _, r := range e.Rungs {
		if r.Bid.Direction != Up {
			continue
		}
		if r.Candidate < 0 || r.Candidate >= len(e.Candidates) {
			break
		}
		c := e.Candidates[r.Candidate]
		if c.Contract == FestaNoTrump && c.Trump == "" {
			return c.Contract, nil, nil
		}
		if c.Contract == FestaUp && suitOrderIndex(c.Trump) < 4 {
			s := c.Trump
			return c.Contract, &s, nil
		}
		break
	}
	return "", nil, fmt.Errorf("bid_evaluation has no usable positive contract")
}

type astraOffer struct {
	voice string // empty means pass
	award AuctionResult
	up    bool
}

func astraSale(b Bid, seat int, voice string) astraOffer {
	return astraOffer{voice: voice, award: AuctionResult{Owner: seat, Buyer: &seat, Bid: &b}, up: b.Direction == Up}
}

func (p *astraPosition) auction(v map[string]any, bids []any, beneficiado, declarer int, rng *rand.Rand) (map[string]any, error) {
	a, err := astraAuctionState(v["auction"].(map[string]any), beneficiado, p.you, declarer)
	if err != nil {
		return nil, fmt.Errorf("view: %w", err)
	}
	e, ok := v["bid_evaluation"].(BidEvaluation)
	if !ok { // The in-process host uses the struct; JSON clients see an object.
		raw, ok := v["bid_evaluation"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("view: missing bid_evaluation")
		}
		data, err := json.Marshal(raw)
		if err != nil || json.Unmarshal(data, &e) != nil {
			return nil, fmt.Errorf("view: malformed bid_evaluation")
		}
	}
	up, trump, err := astraUpContract(e)
	if err != nil {
		return nil, fmt.Errorf("view: %w", err)
	}
	standing := astraOffer{award: AuctionResult{Owner: beneficiado}} // no sale: live retakes down
	if a.Best != nil {
		standing = astraSale(*a.Best, *a.Leader, "")
	}
	menu := map[Bid]bool{}
	for _, x := range bids {
		b, err := astraBid(x)
		if err != nil || menu[b] {
			return nil, fmt.Errorf("view: invalid or repeated rung %v", x)
		}
		if declarer >= 0 && (a.Best == nil || b != *a.Best) || declarer < 0 && !a.BidAccepted(p.you, b) {
			return nil, fmt.Errorf("view: auction rejects advertised rung %s", b)
		}
		menu[b] = true
	}
	options := []astraOffer{standing}
	if declarer >= 0 {
		options[0] = astraOffer{award: AuctionResult{Owner: beneficiado}}
		if a.Best != nil && menu[*a.Best] {
			if a.EightPlusOffered {
				return map[string]any{"bid": a.Best.String()}, nil
			}
			standing.voice = a.Best.String()
			options = append(options, standing)
		}
	} else {
		// Only pay attention to voices that actually secure the desired
		// direction. Use the cheapest eligible down rung (including a legal
		// preference); bidding a higher price cannot improve the score.
		var haveDown bool
		for _, b := range Ladder {
			if menu[b] && (b.Direction == Up || b.Direction == Down && !haveDown) {
				options = append(options, astraSale(b, p.you, b.String()))
				haveDown = haveDown || b.Direction == Down
			}
		}
	}
	if len(options) == 1 {
		return map[string]any{"pass": true}, nil
	}
	s, err := p.sampler()
	if err != nil {
		return nil, fmt.Errorf("deal: %w", err)
	}
	const deals = 20
	sums := make([]int, len(options))
	for i := 0; i < deals; i++ {
		hands := s.deal(p, rng)
		var styles [NSeats]int
		for seat := range styles {
			if seat != p.you {
				styles[seat] = rng.Intn(astraModels)
			}
		}
		for j, opt := range options {
			t := Table{Hands: cloneHands(hands), Contract: FestaDown, Beneficiado: beneficiado, AuctionResult: &opt.award}
			if opt.up {
				t.Contract, t.Trump = up, trump
				if opt.award.Owner != p.you {
					t.Contract, t.Trump, err = astraUpContract(EvaluateBids(hands[opt.award.Owner], DefaultBidPolicyWeights()))
					if err != nil {
						return nil, fmt.Errorf("rollout: %w", err)
					}
				}
			}
			// Model the positive declaration explicitly inside this rollout.
			// Astra's no-trump policy self-leads with two aces, otherwise left.
			if t.Contract == FestaUp || t.Contract == FestaNoTrump {
				leader, aces := (opt.award.Owner+1)%NSeats, 0
				for _, card := range hands[opt.award.Owner] {
					if card.Rank == Ace {
						aces++
					}
				}
				if t.Contract == FestaNoTrump && aces >= 2 {
					leader = opt.award.Owner
				}
				t.AuctionResult.FirstLeader = &leader
			}
			t.Leader = t.AuctionResult.OpeningLeader(t.Contract)
			score, err := astraFinish(&t, styles, p.you)
			if err != nil {
				return nil, fmt.Errorf("rollout: auction: %w", err)
			}
			sums[j] += score
		}
	}
	best := 1
	for j := 2; j < len(options); j++ {
		if sums[j] > sums[best] {
			best = j
		}
	}
	// Within a small opening-lead margin, secure an above-average contract
	// rather than let a later speaker choose its direction. A beneficiado response
	// is final and needs no such allowance. Rollout Scores includes the full
	// bid-price transfer to the beneficiado, whether or not the buyer makes the tricks.
	secure := declarer < 0 && sums[best]*NSeats > deals*MaoTotal && sums[best]+deals*MaoTotal/32 >= sums[0]
	if sums[best] > sums[0] || secure {
		return map[string]any{"bid": options[best].voice}, nil
	}
	return map[string]any{"pass": true}, nil
}
