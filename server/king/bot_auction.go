package king

import "fmt"

// beneficiadoAuctionDecision is the shared four-voice policy. Sell when the price
// beats playing our hand. Otherwise bluff with curto while somebody can raise.
// If the bluff fails, take the safe 100 (4-3-3-3) on a bad hand; play a better
// hand ourselves. 8+ only removes nulos, never the right to refuse.
func beneficiadoAuctionDecision(auction, legal map[string]any, e BidEvaluation) (map[string]any, error) {
	code, _ := auction["current_bid"].(string)
	if code == "" {
		if voices, modern := legal["auction_decision"].([]any); modern {
			choice, best := "frustrado", 100.0
			for _, candidate := range e.Candidates {
				if candidate.Take > best {
					best, choice = candidate.Take, "cartear"
					if candidate.Contract == FestaDown {
						choice = "nulos"
					}
				}
			}
			for _, allowed := range voices {
				if allowed == choice {
					return map[string]any{"auction_decision": choice}, nil
				}
			}
			return nil, fmt.Errorf("dono policy: no legal bid-less choice %s", choice)
		}
		if legal["pass"] == true {
			return map[string]any{"pass": true}, nil
		}
		return nil, errNoLegalBid
	}
	bid, err := ParseBid(code)
	if err != nil {
		return nil, err
	}
	// Older offline probes advertise only bid/pass. Preserve that wire shape
	// for accept/retake; the live host advertises all dedicated voices.
	voices, modern := legal["auction_decision"].([]any)
	// Compare only contracts we may actually retake. Once 8+ was offered,
	// a strong nulos holding is no longer an available outside option.
	gate, _ := auction["eight_plus_offered"].(bool)
	gate = gate || bid.Direction == Up && bid.Tricks >= 8
	choice := "cartear"
	expectation := -1.0
	for _, candidate := range e.Candidates {
		if gate && candidate.Contract == FestaDown {
			continue
		}
		if candidate.Take > expectation {
			expectation = candidate.Take
			choice = "cartear"
			if candidate.Contract == FestaDown {
				choice = "nulos"
			}
		}
	}
	if !modern && !gate {
		// Frozen bid/pass-only probes model the old nulos outside option.
		// Live advertises the four voices and uses the best legal contract.
		expectation = e.OwnerTake
		choice = "nulos"
	}
	canAccept := !modern
	for _, allowed := range voices {
		canAccept = canAccept || allowed == "accept"
	}
	if canAccept && float64(bid.Points()) > expectation {
		choice = "accept"
	} else {
		active, _ := auction["active_bidders"].([]any)
		if float64(bid.Points()) < expectation && len(active) > 0 {
			choice = "curto"
		} else if expectation < 100 {
			choice = "frustrado"
		}
	}
	if modern {
		// A strong negatives hand can force a profitable sale or keep nulos.
		if !gate && choice != "accept" {
			for _, candidate := range e.Candidates {
				if candidate.Contract == FestaDown && candidate.Take >= 100 && candidate.Take >= float64(bid.Points()) {
					for _, allowed := range voices {
						if allowed == "eight_or_nulos" {
							return map[string]any{"auction_decision": "eight_or_nulos"}, nil
						}
					}
				}
			}
		}
		// A standing bidder may still raise even when the price equals our
		// estimate. Playing is unavailable until that bidder has passed (#145).
		canCurto := false
		for _, allowed := range voices {
			canCurto = canCurto || allowed == "curto"
		}
		if canCurto && choice != "accept" {
			choice = "curto"
		}
		for _, allowed := range voices {
			if allowed == choice {
				return map[string]any{"auction_decision": choice}, nil
			}
		}
		return nil, fmt.Errorf("dono policy: voice %s not advertised", choice)
	}
	if choice == "accept" {
		return map[string]any{"bid": code}, nil
	}
	if legal["pass"] == true {
		return map[string]any{"pass": true}, nil
	}
	return nil, errNoLegalBid
}

// ownerUltimatum uses the spot-sensitive negatives estimate shared by the bots.
func ownerUltimatum(auction, legal map[string]any, hand []Card) map[string]any {
	move, err := beneficiadoAuctionDecision(auction, legal, astraOwnerEvaluation(hand))
	if err == nil && move["auction_decision"] == "eight_or_nulos" {
		return move
	}
	return nil
}

// ultimatumResponse bids only supported positive rungs; otherwise it refuses.
// All providers use the same public legal menu and net-profit evaluation here.
func ultimatumResponse(auction, legal map[string]any, e BidEvaluation) map[string]any {
	if auction["eight_or_nulos_pending"] != true {
		return nil
	}
	var best *Bid
	bids, _ := legal["bid"].([]any)
	for _, item := range bids {
		code, _ := item.(string)
		bid, err := ParseBid(code)
		if err != nil || bid.Direction != Up || bid.Tricks < 8 {
			continue
		}
		for _, rung := range e.Rungs {
			// Ultimatum refusal gives the owner nulos, not the standing sale.
			// Cover the price with >=200 predicted positive points and retain
			// more than an exchangeable opponent. Prefer the cheapest cover.
			supported := rung.Candidate >= 0 && rung.Candidate < len(e.Candidates) && e.Candidates[rung.Candidate].Take >= 200 && rung.Net > 0 && rung.Net >= rung.OtherNet
			if rung.Bid == bid && supported && (best == nil || Outranks(*best, bid)) {
				clone := bid
				best = &clone
			}
		}
	}
	if best != nil {
		return map[string]any{"bid": best.String()}
	}
	return map[string]any{"pass": true}
}

// auctionHand is the private hand and public auction context available to a bot.
type auctionHand struct {
	Cards   []Card
	Auction map[string]any
}

// supportedAuctionBid returns the highest profitable rung before legal-list
// filtering. It is also useful to offline probes of the public auction view.
func supportedAuctionBid(hand auctionHand) *Bid {
	evaluation := EvaluateBids(hand.Cards, DefaultBidPolicyWeights())
	eightPlus, _ := hand.Auction["eight_plus_offered"].(bool)
	var best *Bid
	for _, rung := range evaluation.Rungs {
		if !rung.Affordable || eightPlus && rung.Bid == (Bid{3, Down}) {
			continue
		}
		if best == nil || Outranks(rung.Bid, *best) {
			bid := rung.Bid
			best = &bid
		}
	}
	return best
}
