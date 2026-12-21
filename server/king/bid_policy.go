package king

import "math"

// BidPolicyWeights describes the initial, untrained auction model in tricks.
// These are explicit heuristic priors, not learned strengths. Corpus outcomes
// can calibrate them without changing the evaluator's accounting or pass rule.
type BidPolicyWeights struct {
	Ace        float64 `json:"ace"`
	King       float64 `json:"king"`
	Queen      float64 `json:"queen"`
	Jack       float64 `json:"jack"`
	LongCard   float64 `json:"long_card"`
	TrumpBonus float64 `json:"trump_bonus"`
	ShortSuit  float64 `json:"short_suit"`
	NulosShort float64 `json:"nulos_short"`
}

// DefaultBidPolicyWeights returns the readable starting weights for both tiers.
func DefaultBidPolicyWeights() BidPolicyWeights {
	return BidPolicyWeights{
		Ace: 1, King: .75, Queen: .5, Jack: .25,
		LongCard: 1, TrumpBonus: 2, ShortSuit: .5, NulosShort: 1,
	}
}

// ContractEstimate is a seat-local prediction; opponents are exchangeable
// because no hidden hands are read. Points across all four seats sum to 325.
type ContractEstimate struct {
	Contract     Contract `json:"contract"`
	Trump        Suit     `json:"trump,omitempty"`
	Tricks       float64  `json:"tricks"`
	Take         float64  `json:"take"`
	OpponentTake float64  `json:"opponent_take"`
}

// RungEstimate exposes the contract chosen for a rung and its tribute-adjusted
// comparison. OwnerNet includes the tribute received by the beneficiado, so a buyer
// cannot call a bid profitable while predicting that the beneficiado earns more.
type RungEstimate struct {
	Bid        Bid     `json:"bid"`
	Candidate  int     `json:"candidate"`
	Tribute    float64 `json:"tribute"`
	Net        float64 `json:"net"`
	OwnerNet   float64 `json:"owner_net"`
	OtherNet   float64 `json:"other_net"`
	Affordable bool    `json:"affordable"`
}

// BidEvaluation exposes every intermediate prediction to offline learning.
// It contains only the seat's own cards' consequences, never opponents' cards.
type BidEvaluation struct {
	Weights    BidPolicyWeights   `json:"weights"`
	Candidates []ContractEstimate `json:"candidates"`
	Rungs      []RungEstimate     `json:"rungs"`
	OwnerTake  float64            `json:"owner_take"`
}

// EvaluateBids is pure: no clocks, randomness, table mutation or hidden cards.
// Up bids may choose a trump or no trump; down bids choose nulos. With no
// information about opponents, the residual pot is split equally among them.
func EvaluateBids(cards []Card, w BidPolicyWeights) BidEvaluation {
	e := BidEvaluation{Weights: w}
	var lengths [4]int
	honours := 0.0
	for _, c := range cards {
		i := suitOrderIndex(c.Suit)
		if i >= len(lengths) {
			continue
		}
		lengths[i]++
		switch c.Rank {
		case Ace:
			honours += w.Ace
		case King:
			honours += w.King
		case Queen:
			honours += w.Queen
		case Jack:
			honours += w.Jack
		}
	}
	add := func(contract Contract, trump Suit, tricks float64) {
		tricks = math.Max(0, math.Min(13, tricks))
		take := 25 * tricks
		if contract == FestaDown {
			take = MaoTotal - 75*tricks
		}
		e.Candidates = append(e.Candidates, ContractEstimate{
			Contract: contract, Trump: trump, Tricks: tricks,
			Take: take, OpponentTake: (MaoTotal - take) / 3,
		})
	}
	// Honours are cashing chances, not a rank-to-bid lookup. Long trumps
	// establish extra winners; short side suits allow ruffs (trunfo bonus).
	for i, suit := range []Suit{Clubs, Diamonds, Hearts, Spades} {
		tricks := honours
		if lengths[i] >= 5 {
			tricks += float64(lengths[i]-3)*w.LongCard + w.TrumpBonus
			for j, length := range lengths {
				if j != i && length < 2 {
					tricks += float64(2-length) * w.ShortSuit
				}
			}
		}
		add(FestaUp, suit, tricks)
	}
	add(FestaNoTrump, "", honours)
	// Balanced shape provides no special nulos control: start at an equal
	// share of tricks. Shortness/voids let the seat shed its strong cards;
	// honours are unavoidable winners rather than assets in this contract.
	shortness := 0.0
	for _, length := range lengths {
		shortness += math.Max(0, float64(2-length))
	}
	add(FestaDown, "", math.Max(13.0/4, honours)-shortness*w.NulosShort)
	e.OwnerTake = e.Candidates[len(e.Candidates)-1].Take
	for _, bid := range Ladder {
		r := RungEstimate{Bid: bid, Candidate: -1, Tribute: float64(bid.Points())}
		for i, c := range e.Candidates {
			if (bid.Direction == Down) != (c.Contract == FestaDown) {
				continue
			}
			if r.Candidate < 0 || c.Take > e.Candidates[r.Candidate].Take || c.Take == e.Candidates[r.Candidate].Take && c.Contract == FestaNoTrump {
				r.Candidate = i
			}
		}
		c := e.Candidates[r.Candidate]
		r.Net = c.Take - r.Tribute
		r.OtherNet = c.OpponentTake
		r.OwnerNet = c.OpponentTake + r.Tribute
		r.Affordable = len(cards) > 0 && r.Net > 0 && r.Net >= r.OwnerNet && r.Net >= r.OtherNet
		e.Rungs = append(e.Rungs, r)
	}
	return e
}
