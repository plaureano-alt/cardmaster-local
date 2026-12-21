package king

import "math"

// astraOwnerEvaluation estimates the beneficiary's outside options, not bids.
// Nulos ranks are liabilities even below the shared equal-share prior: AKQ
// cannot disappear under a 3.25-trick floor, and 6..10 are not low escapes.
func astraOwnerEvaluation(hand []Card) BidEvaluation {
	base := EvaluateBids(hand, DefaultBidPolicyWeights())
	e := BidEvaluation{Weights: base.Weights, Candidates: base.Candidates}
	var lengths [4]int
	for _, c := range hand {
		lengths[suitOrderIndex(c.Suit)]++
	}
	honours, spots := 0.0, 0.0
	for _, c := range hand {
		switch c.Rank {
		case Ace:
			honours += e.Weights.Ace
		case King:
			honours += e.Weights.King
		case Queen:
			honours += e.Weights.Queen
		case Jack:
			honours += e.Weights.Jack
		default:
			if r := rankStrength[c.Rank]; r >= 6 {
				spots += float64(r-5) * .06
			}
		}
	}
	shortness := 0.0
	for _, length := range lengths {
		shortness += math.Max(0, float64(2-length))
	}
	// Voids help dispose of spots, but never erase cashing honour liabilities.
	tricks := math.Min(13, honours+spots/(1+shortness*e.Weights.NulosShort))
	for i := range e.Candidates {
		c := &e.Candidates[i]
		if c.Contract == FestaDown {
			c.Tricks = tricks
			c.Take = MaoTotal - 75*tricks
			c.OpponentTake = (MaoTotal - c.Take) / 3
			e.OwnerTake = c.Take
		}
	}
	return e
}
