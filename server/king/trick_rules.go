package king

import "math/bits"

const orlaSuitMask uint64 = (1 << 13) - 1

// trickLegalMask implements the follow, heart-lead and KH obligations.
// led is the suit index, or 4 on an opening lead.
func trickLegalMask(hand uint64, led int, contract Contract) uint64 {
	if led == 4 {
		if contract == NoHearts || contract == NoKingOfHearts {
			if nonHearts := hand &^ (orlaSuitMask << 26); nonHearts != 0 {
				return nonHearts
			}
		}
		return hand
	}
	follow := hand & (orlaSuitMask << (13 * led))
	if contract == NoKingOfHearts && hand&(uint64(1)<<37) != 0 && follow == 0 {
		return uint64(1) << 37
	}
	if follow != 0 {
		return follow
	}
	return hand
}

// trickPenaltyMask is the inventory of penalties that end a hand early.
func trickPenaltyMask(contract Contract) uint64 {
	switch contract {
	case NoHearts:
		return orlaSuitMask << 26
	case NoQueens:
		return 1<<10 | 1<<23 | 1<<36 | 1<<49
	case NoKingsJacks:
		return 1<<9 | 1<<11 | 1<<22 | 1<<24 | 1<<35 | 1<<37 | 1<<48 | 1<<50
	case NoKingOfHearts:
		return 1 << 37
	default:
		return 0
	}
}

// trickPoints scores one completed trick; completed is the zero-based index.
func trickPoints(contract Contract, completed int, cards uint64) int {
	switch contract {
	case NoTricks:
		return -20
	case NoHearts:
		return -20 * bits.OnesCount64(cards&trickPenaltyMask(contract))
	case NoQueens:
		return -50 * bits.OnesCount64(cards&trickPenaltyMask(contract))
	case NoKingsJacks:
		return -30 * bits.OnesCount64(cards&trickPenaltyMask(contract))
	case NoKingOfHearts:
		return -160 * bits.OnesCount64(cards&trickPenaltyMask(contract))
	case LastTwoTricks:
		if completed >= 11 {
			return -90
		}
		return 0
	case FestaDown:
		return -75
	default:
		return 25
	}
}

// trickBase includes the down base or frustrated mark and any actual sale.
func trickBase(contract Contract, beneficiado int, award *AuctionResult) [4]int {
	var scores [4]int
	if contract == Frustrado {
		for i := range scores {
			scores[i] = 75
		}
		scores[beneficiado] = 100
		return scores
	}
	if contract == FestaDown {
		for i := range scores {
			scores[i] = MaoTotal
		}
	}
	if award != nil && award.Buyer != nil && award.Bid != nil {
		unit := 25
		if contract == FestaDown {
			unit = 75
		}
		amount := award.Bid.Tricks * unit
		scores[*award.Buyer] -= amount
		scores[beneficiado] += amount
	}
	return scores
}
