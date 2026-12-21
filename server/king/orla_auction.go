package king

import (
	"fmt"
	"math"
	"math/bits"
)

// orlaAuction evaluates legal voices on common sampled hands. Subsequent calls
// are made by seat-local policies and the engine owns all auction transitions.
func orlaAuction(v, l map[string]any, seed int64) (map[string]any, error) {
	you, ok := astraInt(v["you"], 0, 3)
	declarer, decOK := astraInt(v["declarer"], -1, 3)
	raw, auctionOK := v["auction"].(map[string]any)
	owner, ownerOK := astraInt(raw["dono"], 0, 3)
	hand, mask, err := astraCards(v["hand"])
	if !ok || !decOK || !auctionOK || !ownerOK || err != nil || len(hand) != 13 {
		return nil, fmt.Errorf("bot_orla: auction: invalid view")
	}
	context := orlaObservation{owner: owner}
	if err := context.readContext(v); err != nil {
		return nil, fmt.Errorf("bot_orla: auction: %w", err)
	}
	a, err := astraAuctionState(raw, owner, you, declarer)
	if err != nil {
		return nil, fmt.Errorf("bot_orla: auction: %w", err)
	}
	bidder := -1
	if a.Leader != nil {
		bidder = *a.Leader
	}
	belief, err := orlaNegotiationBelief(context, you, bidToken(a.Best), bidder)
	if err != nil {
		return nil, err
	}
	if replay := belief.replayed; replay != nil {
		if belief.ownerTerminal || replay.EightPlusOffered != a.EightPlusOffered ||
			replay.AfterCurto != a.AfterCurto || replay.EightOrNulosPending != a.EightOrNulosPending ||
			(declarer < 0 && replay.Current() != you) || (declarer >= 0 && !replay.Closed()) {
			return nil, fmt.Errorf("bot_orla: auction: transcript disagrees with public state")
		}
		for _, seat := range a.Bidders {
			if replay.IsActive(seat) != a.IsActive(seat) {
				return nil, fmt.Errorf("bot_orla: auction: transcript disagrees with active bidders")
			}
		}
		a = replay
	} else if declarer < 0 {
		// Legacy compact views have no lastSpoke. The addressed seat is the
		// next speaker, so reconstruct the cursor before a transition.
		active := a.Active()
		for i, seat := range active {
			if seat == you {
				previous := active[(i+len(active)-1)%len(active)]
				a.lastSpoke = &previous
				break
			}
		}
	}
	type action struct {
		bid   *Bid
		voice string
	}
	var actions []action
	if declarer == you {
		voices, ok := l["auction_decision"].([]any)
		if !ok {
			return nil, fmt.Errorf("bot_orla: auction: missing owner voices")
		}
		var expected []string
		if a.CanRetake() {
			expected = []string{"frustrado", "cartear"}
			if !a.EightPlusOffered {
				expected = append(expected, "nulos")
			}
		} else {
			expected = []string{"accept", "curto"}
			if a.CanEightOrNulos() {
				expected = append(expected, "eight_or_nulos")
			}
		}
		seen := make(map[string]bool, len(voices))
		for _, x := range voices {
			voice, ok := x.(string)
			if !ok || seen[voice] {
				return nil, fmt.Errorf("bot_orla: auction: invalid or duplicate voice")
			}
			seen[voice] = true
		}
		if len(seen) != len(expected) {
			return nil, fmt.Errorf("bot_orla: auction: incomplete owner menu")
		}
		for _, voice := range expected {
			if !seen[voice] {
				return nil, fmt.Errorf("bot_orla: auction: illegal owner menu")
			}
			actions = append(actions, action{voice: voice})
		}
	} else {
		pass, ok := l["pass"].(bool)
		menu, valid := l["bid"].([]any)
		if !ok || !pass || !valid {
			return nil, fmt.Errorf("bot_orla: auction: invalid bidder menu")
		}
		actions = append(actions, action{voice: "pass"})
		var seen [16]bool
		for _, x := range menu {
			bid, err := astraBid(x)
			if err != nil || !a.BidAccepted(you, bid) || seen[LadderPos(bid)] {
				return nil, fmt.Errorf("bot_orla: auction: illegal bid %v", x)
			}
			seen[LadderPos(bid)] = true
		}
		for i, bid := range Ladder {
			if a.BidAccepted(you, bid) != seen[i] {
				return nil, fmt.Errorf("bot_orla: auction: incomplete bid menu")
			}
			if seen[i] {
				b := bid
				actions = append(actions, action{bid: &b})
			}
		}
	}
	if len(actions) == 0 {
		return nil, fmt.Errorf("bot_orla: auction: empty menu")
	}
	var unseen [39]uint8
	for c, n := 0, 0; c < 52; c++ {
		if mask&(uint64(1)<<c) == 0 {
			unseen[n] = uint8(c)
			n++
		}
	}
	seed = mixSeed(seed, int64(mask)^int64(you+4*owner)<<52)
	if a.Best != nil {
		seed = mixSeed(seed, int64(LadderPos(*a.Best)+1))
	}
	for _, seat := range a.Active() {
		seed = mixSeed(seed, int64(seat+1))
	}
	if a.AfterCurto {
		seed = mixSeed(seed, 491)
	}
	if a.EightOrNulosPending {
		seed = mixSeed(seed, 492)
	}
	for _, event := range belief.bids {
		voice := int64(event.menu) | int64(event.choice)<<17 | int64(event.seat)<<22 | int64(event.floor)<<24
		if event.owner {
			voice |= 1 << 40
		}
		seed = mixSeed(seed, voice)
	}
	const worlds = 96
	var deals [worlds][4]uint64
	var weights [worlds]float64
	var styles [worlds][4][4]float64
	for world := range deals {
		cards := unseen
		for i := len(cards) - 1; i > 0; i-- {
			j := int(uint64(mixSeed(seed, int64(1+world*39+i))) % uint64(i+1))
			cards[i], cards[j] = cards[j], cards[i]
		}
		deals[world][you] = mask
		for i, c := range cards {
			deals[world][(you+1+i/13)%4] |= uint64(1) << c
		}
	}
	if err := orlaBidWeights(belief, deals[:], weights[:], styles[:]); err != nil {
		return nil, err
	}
	var sums, pairedSquares [17]float64
	var weightSquares float64
	for world, hands := range deals {
		weight := weights[world]
		weightSquares += weight * weight
		w := newOrlaAuctionWorld(hands, owner)
		for seat := range hands {
			if seat == you {
				continue // our later choices use the same actor-local policy
			}
			x := float64(uint64(mixSeed(seed, int64(491000+world*4+seat)))>>11) / (1 << 53)
			for style, p := range styles[world][seat] {
				x -= p
				if x < 0 || style == 3 {
					w.styles[seat] = uint8(style)
					break
				}
			}
		}
		var passScore float64
		for i, action := range actions {
			branch := *a
			branch.Passed = make(map[int]bool, len(a.Passed))
			for s, passed := range a.Passed {
				branch.Passed[s] = passed
			}
			var result orlaOutcome
			if action.bid != nil {
				err = branch.Place(you, *action.bid)
			} else if action.voice == "pass" {
				err = branch.PassBid(you)
			} else {
				result, err = w.ownerVoice(&branch, action.voice)
			}
			if err != nil {
				return nil, fmt.Errorf("bot_orla: auction: %w", err)
			}
			if action.bid != nil || action.voice == "pass" || action.voice == "curto" || action.voice == "eight_or_nulos" {
				result, err = w.finish(&branch)
				if err != nil {
					return nil, err
				}
			}
			score := orlaUtility(&context, result, you)
			sums[i] += weight * score
			if action.voice == "pass" {
				passScore = score
			} else if action.bid != nil {
				delta := score - passScore
				pairedSquares[i] += weight * delta * delta
			}
		}
	}
	best, bestScore := 0, sums[0]
	for i := 1; i < len(actions); i++ {
		score := sums[i]
		if actions[i].bid != nil {
			score -= 2 * orlaWeightedPushMargin(sums[i]-sums[0], pairedSquares[i], weightSquares)
		}
		if score > bestScore {
			best, bestScore = i, score
		}
	}
	if actions[best].bid != nil {
		return map[string]any{"bid": actions[best].bid.String()}, nil
	}
	if actions[best].voice == "pass" {
		return map[string]any{"pass": true}, nil
	}
	return map[string]any{"auction_decision": actions[best].voice}, nil
}

// orlaPushMargin is one paired standard error, expressed on the same summed
// scale as the auction scores. Differences always compare the same worlds.
func orlaPushMargin(sum, squares float64, n int) float64 {
	if n < 2 {
		return math.Inf(1)
	}
	return float64(n) * orlaWeightedPushMargin(sum/float64(n), squares/float64(n), 1/float64(n))
}

// orlaWeightedPushMargin is the paired standard error of a normalized weighted
// mean; concentrated posteriors have less effective information than the sampled deals.
func orlaWeightedPushMargin(mean, secondMoment, weightSquares float64) float64 {
	if weightSquares >= 1 {
		return math.Inf(1)
	}
	variance := math.Max(0, secondMoment-mean*mean)
	return math.Sqrt(variance * weightSquares / (1 - weightSquares))
}

// orlaSaleEstimate prices the owner's score, not the buyer's: gross tricks
// plus the transfer. Average positive modes because the buyer's declaration
// and private holding are not available to the owner.
func orlaSaleEstimate(e BidEvaluation, bid Bid) float64 {
	var gross float64
	var count int
	for _, c := range e.Candidates {
		if (bid.Direction == Down) == (c.Contract == FestaDown) {
			gross += c.Take
			count++
		}
	}
	if count == 0 {
		return float64(MaoTotal)/4 + float64(bid.Points())
	}
	return gross/float64(count) + float64(bid.Points())
}

type orlaAuctionWorld struct {
	hands [4]uint64
	owner int
	eval   [4]BidEvaluation
	bids   [4]BidEvaluation
	styles [4]uint8 // cautious, cheap, down-specialist, pressure, or neutral
	gross  [4][2]orlaOutcome
	ready [4][2]bool
}

func newOrlaAuctionWorld(hands [4]uint64, owner int) *orlaAuctionWorld {
	w := &orlaAuctionWorld{hands: hands, owner: owner, styles: [4]uint8{4, 4, 4, 4}}
	for seat, mask := range hands {
		var hand []Card
		for mask != 0 {
			c := bits.TrailingZeros64(mask)
			mask &= mask - 1
			hand = append(hand, astraDeck[c])
		}
		w.eval[seat] = astraOwnerEvaluation(hand)
		w.bids[seat] = EvaluateBids(hand, DefaultBidPolicyWeights())
	}
	return w
}

func (w *orlaAuctionWorld) leaf(declarer int, bid *Bid) orlaOutcome {
	down := bid != nil && bid.Direction == Down
	kind := 0
	if down {
		kind = 1
	}
	if !w.ready[declarer][kind] {
		contract, trump, opener := FestaUp, uint8(4), (declarer+1)%4
		if down {
			contract = FestaDown
		} else {
			best := -1
			for i, c := range w.eval[declarer].Candidates {
				if c.Contract != FestaDown && (best < 0 || c.Take > w.eval[declarer].Candidates[best].Take) {
					best = i
				}
			}
			c := w.eval[declarer].Candidates[best]
			if c.Contract == FestaNoTrump {
				contract, opener = FestaNoTrump, declarer
			} else {
				trump = uint8(suitOrderIndex(c.Trump))
			}
		}
		// Price is sunk and the rollout policy has the same marginal trick
		// incentives at every price, so only the gross vector is cached.
		w.gross[declarer][kind] = orlaEquity(w.hands, contract, trump, opener, declarer, w.owner, nil)
		w.ready[declarer][kind] = true
	}
	result := w.gross[declarer][kind]
	if bid != nil && declarer != w.owner {
		result[declarer] -= int16(bid.Points())
		result[w.owner] += int16(bid.Points())
	}
	return result
}

func (w *orlaAuctionWorld) ownerVoice(a *Auction, voice string) (orlaOutcome, error) {
	switch voice {
	case "accept":
		if a.Best == nil || a.Leader == nil || !a.IsActive(*a.Leader) {
			return orlaOutcome{}, fmt.Errorf("invalid acceptance")
		}
		return w.leaf(*a.Leader, a.Best), nil
	case "curto":
		return orlaOutcome{}, a.Curto()
	case "eight_or_nulos":
		return orlaOutcome{}, a.EightOrNulos()
	case "frustrado":
		base := trickBase(Frustrado, w.owner, nil)
		return orlaOutcome{int16(base[0]), int16(base[1]), int16(base[2]), int16(base[3])}, nil
	case "cartear":
		return w.leaf(w.owner, nil), nil
	case "nulos":
		b := Bid{1, Down}
		return w.leaf(w.owner, &b), nil
	}
	return orlaOutcome{}, fmt.Errorf("invalid owner voice %q", voice)
}

// finish uses only each speaker's own estimate to choose calls; outcomes are
// scored separately on the shared deal, including the actual transfer.
func (w *orlaAuctionWorld) finish(a *Auction) (orlaOutcome, error) {
	for step := 0; step < 96; step++ {
		if a.eightOrNulosRefused {
			return w.ownerVoice(a, "nulos")
		}
		if a.Closed() {
			if a.CanRetake() {
				best, voice := 100.0, "frustrado"
				for _, c := range w.eval[w.owner].Candidates {
					if c.Contract == FestaDown && a.EightPlusOffered {
						continue
					}
					if c.Take > best {
						best = c.Take
						if c.Contract == FestaDown {
							voice = "nulos"
						} else {
							voice = "cartear"
						}
					}
				}
				return w.ownerVoice(a, voice)
			}
			// Compare the owner's own expected gross plus the actual price to
			// retaking. The owner's estimate cannot inspect the buyer's cards.
			outside, down := 100.0, math.Inf(-1)
			for _, c := range w.eval[w.owner].Candidates {
				if c.Contract == FestaDown {
					down = c.Take
				}
				if (c.Contract != FestaDown || !a.EightPlusOffered) && c.Take > outside {
					outside = c.Take
				}
			}
			sale := orlaSaleEstimate(w.eval[w.owner], *a.Best)
			switch w.styles[w.owner] {
			case 0: // cautious owner takes a satisfactory guaranteed price
				outside = 100
			case 2: // a strong down hand can support an ultimatum
				if a.CanEightOrNulos() && down >= outside && down > sale+15 {
					if _, err := w.ownerVoice(a, "eight_or_nulos"); err != nil {
						return orlaOutcome{}, err
					}
					continue
				}
			case 3: // pressure owner demands a little more
				outside += 5
			}
			if sale >= outside {
				return w.ownerVoice(a, "accept")
			}
			if _, err := w.ownerVoice(a, "curto"); err != nil {
				return orlaOutcome{}, err
			}
			continue
		}
		seat := a.Current()
		if seat < 0 {
			return orlaOutcome{}, fmt.Errorf("bot_orla: auction: no speaker")
		}
		best := w.bidderVoice(a, seat)
		var err error
		if best < 0 {
			err = a.PassBid(seat)
		} else {
			err = a.Place(seat, Ladder[best])
		}
		if err != nil {
			return orlaOutcome{}, fmt.Errorf("bot_orla: auction: %w", err)
		}
	}
	return orlaOutcome{}, fmt.Errorf("bot_orla: auction: transition limit")
}

// bidderVoice models each opponent using only their own holding. In an
// ultimatum the outside option is free owner-nulos, not the ordinary pot share.
func (w *orlaAuctionWorld) bidderVoice(a *Auction, seat int) int {
	threshold := float64(MaoTotal) / 4
	if a.EightOrNulosPending {
		for _, candidate := range w.bids[seat].Candidates {
			if candidate.Contract == FestaDown {
				threshold = candidate.Take
				break
			}
		}
	}
	style := w.styles[seat]
	if style == 0 {
		threshold += 15
	} else if style == 3 {
		threshold -= 10
	}
	best, score := -1, threshold
	for i, bid := range Ladder {
		if !a.BidAccepted(seat, bid) {
			continue
		}
		value := w.bids[seat].Rungs[i].Net
		if style == 2 && bid.Direction == Down {
			value += 12
		}
		if value <= threshold {
			continue
		}
		if style == 1 { // cheapest bid with a positive estimated surplus
			return i
		}
		if style == 3 || value > score { // highest affordable or best value
			best, score = i, value
		}
	}
	return best
}
