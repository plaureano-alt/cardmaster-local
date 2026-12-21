package king

import (
	"fmt"
	"math"
)

// orlaEquity evaluates one complete deal and declaration as a four-seat score
// vector. The opener and sale are public; a nil bid means a free retake.
func orlaEquity(hands [4]uint64, kind Contract, trump uint8, opener, declarer, owner int, bid *Bid) orlaOutcome {
	s := orlaState{
		hands: hands, leader: uint8(opener), opener: uint8(opener),
		declarer: uint8(declarer), owner: uint8(owner), buyer: 4, hasAward: true,
		kind: kind, trump: trump, penalties: trickPenaltyMask(kind),
	}
	var award *AuctionResult
	if bid != nil && declarer != owner {
		buyer := declarer
		s.buyer, s.price = uint8(buyer), int16(bid.Points())
		award = &AuctionResult{Buyer: &buyer, Bid: bid}
	}
	base := trickBase(kind, owner, award)
	for seat := range base {
		s.scores[seat] = int16(base[seat])
	}
	return orlaRollout(s, [4]uint8{3, 3, 3, 3})
}

// orlaNegotiationBelief replays a public auction prefix, or uses the standing
// bid as soft evidence when an older view has no transcript.
func orlaNegotiationBelief(context orlaObservation, you int, standing string, bidder int) (*orlaBelief, error) {
	context.standingBid, context.bidder = standing, bidder
	if len(context.speeches) == 0 {
		context.hasContext = false // no transcript; retain only the standing bid
	}
	belief := &orlaBelief{you: you, observation: context}
	if err := belief.readBids(); err != nil {
		return nil, fmt.Errorf("bot_orla: auction evidence: %w", err)
	}
	return belief, nil
}

// orlaBidWeights applies the same tempered, full-support style mixture used
// by play to common auction worlds and fixed declaration quadrature worlds.
func orlaBidWeights(b *orlaBelief, hands [][4]uint64, weights []float64, styles [][4][4]float64) error {
	const maxWorlds = 96
	if len(hands) == 0 || len(hands) > maxWorlds || len(weights) != len(hands) || styles != nil && len(styles) != len(hands) {
		return fmt.Errorf("bot_orla: invalid auction weight buffers")
	}
	var evidence [maxWorlds][4][4]float64
	for i, hand := range hands {
		var err error
		if evidence[i], err = b.bidEvidence(hand); err != nil {
			return err
		}
	}
	var logs [maxWorlds]float64
	scale := 1.0
	for attempt := 0; ; attempt++ {
		maxLog := math.Inf(-1)
		for i, world := range evidence[:len(hands)] {
			var total float64
			for actor, seat := range world {
				var mixture float64
				var conditional [4]float64
				for style, log := range seat {
					conditional[style] = orlaStylePrior[style] * math.Exp(scale*0.5*log)
					mixture += conditional[style]
				}
				if styles != nil {
					for style := range conditional {
						styles[i][actor][style] = conditional[style] / mixture
					}
				}
				total += math.Log(mixture)
			}
			logs[i] = total
			if total > maxLog {
				maxLog = total
			}
		}
		var sum float64
		for i, log := range logs[:len(hands)] {
			weights[i] = math.Exp(math.Max(-6, log-maxLog))
			sum += weights[i]
		}
		var squares float64
		for i := range weights {
			weights[i] = 0.9*weights[i]/sum + 0.1/float64(len(weights))
			squares += weights[i] * weights[i]
		}
		if 1/squares >= float64(len(weights))/3 || scale == 0 {
			return nil
		}
		if attempt >= 11 {
			scale = 0
		} else {
			scale *= 0.5
		}
	}
}
