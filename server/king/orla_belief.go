package king

import (
	"fmt"
	"math"
	"math/bits"
)

// orlaBelief owns the completion counts and the acting seat's holding.
type orlaBelief struct {
	sampler       *astraSampler
	you           int
	own           uint64
	count         int64
	observation   orlaObservation
	bids          []orlaBidEvent
	replayed      *Auction // nil when a legacy view has no transcript
	ownerTerminal bool
}

func newOrlaBelief(observation *orlaObservation) (*orlaBelief, error) {
	if observation == nil {
		return nil, fmt.Errorf("bot_orla: belief: missing observation")
	}
	p := &observation.position
	s, err := p.sampler()
	if err != nil {
		return nil, fmt.Errorf("bot_orla: belief: %w", err)
	}
	var own uint64
	for _, c := range p.hand {
		own |= astraBit(c)
	}
	b := &orlaBelief{sampler: s, you: p.you, own: own, count: s.ways[s.left[0]][s.left[1]][s.left[2]], observation: *observation}
	if err := b.readBids(); err != nil {
		return nil, fmt.Errorf("bot_orla: belief: %w", err)
	}
	return b, nil
}

// unrank bijectively maps a completion rank to remaining hands without
// allocating. The caller must supply 0 <= k < count.
func (b *orlaBelief) unrank(k int64) [4]uint64 {
	var hands [4]uint64
	if k < 0 || k >= b.count {
		return hands
	}
	hands[b.you] = b.own
	s := b.sampler
	left := s.left
	for i, card := range s.cards {
		for j, seat := range s.seat {
			if left[j] == 0 || s.allowed[i]&(1<<j) == 0 {
				continue
			}
			left[j]--
			ways := s.ways[left[0]][left[1]][left[2]]
			if k < ways {
				hands[seat] |= astraBit(card)
				break
			}
			k -= ways
			left[j]++
		}
	}
	return hands
}

// Bid events retain only the public menu and choice at the instant of speech.
// Bit 16 denotes pass; the other bits index the engine's canonical ladder.
type orlaBidEvent struct {
	seat, choice int
	menu         uint32
	floor        int
	owner        bool
}

var orlaStylePrior = [4]float64{0.125, 0.25, 0.25, 0.375}

func (b *orlaBelief) readBids() error {
	o := &b.observation
	if len(o.speeches) == 0 {
		if o.hasContext && o.standingBid != "" {
			return fmt.Errorf("standing bid without public transcript")
		}
		// A legacy view has no transcript. Use the standing offer once, never
		// invent passes or assume that the owner bought their own hand.
		if o.standingBid != "" && o.bidder >= 0 {
			bid, _ := astraBid(o.standingBid)
			b.bids = append(b.bids, orlaBidEvent{seat: o.bidder, choice: LadderPos(bid), menu: (1 << 17) - 1})
		}
		return nil
	}
	if IsNegativeContract(o.position.contract) {
		return fmt.Errorf("auction transcript on a fixed hand")
	}
	a := NewAuction(o.owner)
	terminal := false
	for _, speech := range o.speeches {
		if speech.Seat == nil || *speech.Seat < 0 || *speech.Seat >= NSeats || terminal {
			return fmt.Errorf("invalid public auction speech")
		}
		seat := *speech.Seat
		if speech.Curto || speech.Ultimatum || speech.Decision != "" {
			if seat != o.owner || !a.Closed() || a.Settled() {
				return fmt.Errorf("invalid public owner turn")
			}
			// Choices match the actual owner menu: accept/ask when an active
			// offer survives, otherwise mark, play up or play down.
			e := orlaBidEvent{seat: seat, owner: true}
			if a.Best != nil {
				e.floor = a.Best.Points()
			}
			if !a.CanRetake() {
				e.menu = 1<<0 | 1<<1
				if a.CanEightOrNulos() {
					e.menu |= 1 << 2
				}
			} else {
				e.menu = 1<<3 | 1<<4
				if !a.EightPlusOffered {
					e.menu |= 1 << 5
				}
			}
			switch {
			case speech.Curto:
				e.choice = 1
			case speech.Ultimatum:
				e.choice = 2
			case speech.Decision == "accept":
				e.choice = 0
			case speech.Decision == "frustrado":
				e.choice = 3
			case speech.Decision == "cartear":
				e.choice = 4
			case speech.Decision == "nulos":
				e.choice = 5
			case speech.Decision == "pass": // legacy retake; contract disambiguates it
				e.choice = 4
				if o.position.contract == FestaDown {
					e.choice = 5
				}
			default:
				return fmt.Errorf("invalid public owner decision")
			}
			if e.menu&(1<<e.choice) == 0 {
				return fmt.Errorf("owner decision outside public menu")
			}
			b.bids = append(b.bids, e)
			if speech.Curto || speech.Ultimatum {
				var err error
				if speech.Ultimatum {
					err = a.EightOrNulos()
				} else {
					err = a.Curto()
				}
				if err != nil {
					return fmt.Errorf("invalid public auction: %w", err)
				}
			} else {
				terminal = true
			}
			continue
		}
		if a.Current() != seat {
			return fmt.Errorf("invalid public auction speaker %d", seat)
		}
		e := orlaBidEvent{seat: seat, choice: 16, menu: 1 << 16}
		if a.Best != nil {
			e.floor = a.Best.Points()
		}
		for i, bid := range Ladder {
			if a.BidAccepted(seat, bid) {
				e.menu |= 1 << i
			}
		}
		var err error
		if speech.Pass {
			err = a.PassBid(seat)
		} else {
			bid, parseErr := astraBid(speech.Bid)
			if parseErr != nil {
				return parseErr
			}
			e.choice = LadderPos(bid)
			err = a.Place(seat, bid)
		}
		if err != nil {
			return fmt.Errorf("invalid public auction: %w", err)
		}
		b.bids = append(b.bids, e)
	}
	if o.position.contract != "" && !a.Closed() || bidToken(a.Best) != o.standingBid {
		return fmt.Errorf("public auction transcript disagrees with standing bid")
	}
	if o.bidder >= 0 && (a.Leader == nil || *a.Leader != o.bidder) {
		return fmt.Errorf("public auction transcript disagrees with bidder")
	}
	b.replayed, b.ownerTerminal = a, terminal
	return nil
}

// orlaBidValue estimates a bid from this actor's original holding, not from
// any other sampled hand. Possible trumps are marginalized before declaration.
func orlaBidValue(hand uint64, bid Bid, floor, style int) float64 {
	var high, low, lowRuns, short int
	var trumps float64
	for suit := 0; suit < 4; suit++ {
		cards := (hand >> (13 * suit)) & orlaSuitMask
		n := bits.OnesCount64(cards)
		if n <= 1 {
			short++
		}
		high += 3*bits.OnesCount64(cards&(1<<12)) + 2*bits.OnesCount64(cards&(1<<11)) + bits.OnesCount64(cards&(1<<10))
		low += bits.OnesCount64(cards & 31)
		lowRuns += bits.OnesCount64(cards & (cards << 1) & 31)
		controls := bits.OnesCount64(cards & (cards << 1) & (7 << 10))
		handTrump := 0.36*float64(n-3) + 0.12*float64(controls) + 0.10*float64(bits.OnesCount64(cards&(7<<10)))
		trumps += math.Exp(handTrump) / 4
	}
	// Scores are intentionally coarse, soft evidence, not deal constraints.
	var value float64
	if bid.Direction == Up {
		take := 1.0 + float64(high)*0.23 + math.Log(trumps) + float64(short)*0.18
		value = (take - float64(bid.Points())/25) * 0.55
	} else {
		take := 5.0 + float64(high)*0.13 - float64(low)*0.20 - float64(lowRuns)*0.08 - float64(short)*0.25
		value = (4.33 - take - float64(bid.Points())/75) * 0.55
	}
	value -= float64(bid.Points()-floor) / 250 // avoid implausible jumps
	value += [...]float64{-0.25, -0.05, 0.35, 0.05}[style]
	return value
}

// orlaOwnerValue compares an offer to the owner's own public-choice options.
func orlaOwnerValue(hand uint64, choice, floor, style int) float64 {
	up := orlaBidValue(hand, Bid{1, Up}, 0, style)
	down := orlaBidValue(hand, Bid{1, Down}, 0, style)
	switch choice {
	case 0: // accept
		return float64(floor)/100 - 0.4*up
	case 1: // curto
		return 0.5 - float64(floor)/200 + 0.15*up
	case 2: // eight or nulos
		return 0.2 - float64(floor)/200 + 0.2*down
	case 3: // mark
		return 0.7
	case 4: // play up
		return 0.5 * up
	default: // play down
		return down
	}
}

// orlaChoiceLog computes a normalized 90% softmax + 10% uniform likelihood.
// menus contains score vectors in canonical order and chosen is its index.
func orlaChoiceLog(scores *[17]float64, n, chosen int) float64 {
	if n <= 1 {
		return 0
	}
	max := scores[0]
	for i := 1; i < n; i++ {
		if scores[i] > max {
			max = scores[i]
		}
	}
	var sum float64
	for i := 0; i < n; i++ {
		sum += math.Exp(scores[i] - max)
	}
	return math.Log(0.9*math.Exp(scores[chosen]-max)/sum + 0.1/float64(n))
}

// orlaPlayValue uses only the acting hand and public current trick. Each style
// remains distinct even in positive contracts; a forced action has no evidence.
func orlaPlayValue(s *orlaState, hand uint64, card uint8, style int) float64 {
	rank, suit := int(card%13), int(card/13)
	length := bits.OnesCount64(hand & (orlaSuitMask << (13 * suit)))
	winning := false
	if s.length > 0 {
		best := s.trick[0]
		for i := uint8(1); i < s.length; i++ {
			c := s.trick[i]
			if c/13 == s.trump && best/13 != s.trump || c/13 == best/13 && c%13 > best%13 {
				best = c
			}
		}
		winning = (card/13 == s.trump && best/13 != s.trump) || (card/13 == best/13 && card%13 > best%13)
	}
	positive := s.kind == FestaUp || s.kind == FestaNoTrump
	penalty := trickPenaltyMask(s.kind)&(uint64(1)<<card) != 0
	if s.kind == NoTricks || s.kind == FestaDown || s.kind == LastTwoTricks && s.completed >= 11 {
		penalty = true
	}
	// Cautious cheaply discards; penalty-aware unloads only when safe;
	// aggressive spends high cards and trump; balanced trades exits/control.
	switch style {
	case 0:
		return -float64(rank)*0.16 - float64(length)*0.08
	case 1:
		v := float64(rank) * 0.08
		if penalty && !winning && s.length > 0 {
			v += 1.5
		}
		if winning && !positive {
			v -= 1.0
		}
		return v - float64(length)*0.10
	case 2:
		v := float64(rank)*0.15 + float64(length)*0.04
		if winning {
			v += 0.8
		}
		if suit == int(s.trump) {
			v += 0.4
		}
		return v
	default:
		v := -float64(length)*0.12 + float64(rank)*0.04
		if winning == positive && s.length > 0 {
			v += 0.8
		}
		if penalty && !winning && s.length > 0 {
			v += 0.7
		}
		return v
	}
}

// evidence replays the public prefix on a hard-consistent deal. The two log
// channels stay separate so ESS fallback can halve both exponents correctly.
// bidEvidence scores only public auction actions against each actor's own hand.
func (b *orlaBelief) bidEvidence(hands [4]uint64) (auction [4][4]float64, err error) {
	for _, event := range b.bids {
		if event.seat == b.you {
			continue
		}
		for style := 0; style < 4; style++ {
			var scores [17]float64
			n, choice := 0, -1
			for i := 0; i <= 16; i++ {
				if event.menu&(1<<i) == 0 {
					continue
				}
				if i == event.choice {
					choice = n
				}
				if event.owner {
					scores[n] = orlaOwnerValue(hands[event.seat], i, event.floor, style)
				} else if i < 16 {
					scores[n] = orlaBidValue(hands[event.seat], Ladder[i], event.floor, style)
				}
				n++
			}
			if choice < 0 {
				return auction, fmt.Errorf("bot_orla: belief: bid outside public menu")
			}
			auction[event.seat][style] += orlaChoiceLog(&scores, n, choice)
		}
	}
	return auction, nil
}

func (b *orlaBelief) evidence(rank int64) (auction, play [4][4]float64, err error) {
	if rank < 0 || rank >= b.count {
		return auction, play, fmt.Errorf("bot_orla: belief: rank out of range")
	}
	o := &b.observation
	hands := b.unrank(rank)
	for seat := range hands {
		for _, c := range o.position.played[seat] {
			hands[seat] |= astraBit(c)
		}
	}
	auction, err = b.bidEvidence(hands)
	if err != nil {
		return auction, play, err
	}
	// A declaration is public evidence of suit concentration/control. Up
	// declarations have four suited and two NT-opening alternatives.
	if o.declarer >= 0 && o.declarer != b.you && (o.position.contract == FestaUp || o.position.contract == FestaNoTrump) {
		hand := hands[o.declarer]
		for style := 0; style < 4; style++ {
			var scores [17]float64
			aces := 0
			for suit := 0; suit < 4; suit++ {
				cards := (hand >> (13 * suit)) & orlaSuitMask
				aces += bits.OnesCount64(cards & (1 << 12))
				scores[suit] = float64(bits.OnesCount64(cards))*0.35 + float64(bits.OnesCount64(cards&(7<<10)))*0.32
			}
			scores[4], scores[5] = float64(aces)*0.3, float64(aces)*0.3
			scores[4] += float64(aces-2) * 0.15
			choice := 5
			if o.position.contract == FestaUp {
				choice = suitOrderIndex(*o.position.trump)
			} else if o.position.first == o.declarer {
				choice = 4
			}
			auction[o.declarer][style] += orlaChoiceLog(&scores, 6, choice)
		}
	}
	s := orlaState{hands: hands, leader: uint8(o.position.first), kind: o.position.contract, trump: 4, penalties: trickPenaltyMask(o.position.contract)}
	if o.position.trump != nil {
		s.trump = uint8(suitOrderIndex(*o.position.trump))
	}
	for _, c := range o.position.record {
		card := uint8(astraIndex(c))
		actor := int((s.leader + s.length) % 4)
		menu := s.legal()
		if menu&(uint64(1)<<card) == 0 {
			return auction, play, fmt.Errorf("bot_orla: belief: public replay mismatch")
		}
		if actor != b.you && bits.OnesCount64(menu) > 1 {
			for style := 0; style < 4; style++ {
				var scores [17]float64
				n, choice := 0, -1
				for m := menu; m != 0; m &= m - 1 {
					candidate := uint8(bits.TrailingZeros64(m))
					if candidate == card {
						choice = n
					}
					scores[n] = orlaPlayValue(&s, s.hands[actor], candidate, style)
					n++
				}
				play[actor][style] += orlaChoiceLog(&scores, n, choice)
			}
		}
		s = s.after(card)
	}
	if len(o.legal) > 0 {
		var menu uint64
		for _, c := range o.legal {
			menu |= astraBit(c)
		}
		if s.legal() != menu || int((s.leader+s.length)%4) != b.you {
			return auction, play, fmt.Errorf("bot_orla: belief: public root mismatch")
		}
	}
	return auction, play, nil
}

// posterior fills caller-owned buffers with normalized proposal weights and,
// optionally, each seat's conditional style probabilities. It allocates
// nothing per draw. Uniform disables all behavioral and declaration evidence.
// scale reports ESS shrinkage (1 = original exponents; 0 = uniform fallback).
func (b *orlaBelief) posterior(ranks []int64, weights []float64, styles [][4][4]float64, uniform bool) (ess, scale float64, err error) {
	n := len(ranks)
	if n == 0 || len(weights) != n || styles != nil && len(styles) != n {
		return 0, 0, fmt.Errorf("bot_orla: belief: invalid posterior buffers")
	}
	scale = 1
	if uniform {
		scale = 0
	}
	for attempt := 0; ; attempt++ {
		maxLog := math.Inf(-1)
		for i, rank := range ranks {
			auction, play, e := b.evidence(rank)
			if e != nil {
				return 0, 0, e
			}
			var total float64
			for seat := 0; seat < 4; seat++ {
				var mixture, conditional [4]float64
				var sum float64
				for style := 0; style < 4; style++ {
					mixture[style] = orlaStylePrior[style] * math.Exp(scale*(0.5*auction[seat][style]+0.25*play[seat][style]))
					sum += mixture[style]
				}
				for style := range conditional {
					conditional[style] = mixture[style] / sum
				}
				if styles != nil {
					styles[i][seat] = conditional
				}
				total += math.Log(sum)
			}
			weights[i] = total
			if total > maxLog {
				maxLog = total
			}
		}
		var sum float64
		for i, log := range weights {
			weights[i] = math.Exp(math.Max(-6, log-maxLog))
			sum += weights[i]
		}
		var squares float64
		for i := range weights {
			weights[i] = 0.9*weights[i]/sum + 0.1/float64(n)
			squares += weights[i] * weights[i]
		}
		ess = 1 / squares
		if ess >= float64(n)/3 || scale == 0 {
			return ess, scale, nil
		}
		if attempt >= 11 {
			scale = 0
		} else {
			scale *= 0.5
		}
	}
}
