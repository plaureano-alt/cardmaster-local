package live

import (
	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// withKingBotContext returns a new view and copies all context inputs. It never
// inspects a table or a private hand. Owner responses are not bidder passes.
func withKingBotContext(view map[string]any, hand int, totals [4]int, speeches []protocol.AuctionSpeech) map[string]any {
	copyView := make(map[string]any, len(view)+1)
	for k, v := range view {
		copyView[k] = v
	}
	owner := -1
	if auction, ok := view["auction"].(map[string]any); ok {
		owner, _ = auction["dono"].(int)
	}
	voices := make([]map[string]any, 0, len(speeches))
	pending := false
	for _, speech := range speeches {
		voice := map[string]any{"seat": speech.Seat}
		switch {
		case speech.Ultimatum:
			voice["ultimatum"] = true
			pending = true
		case speech.Curto:
			voice["curto"] = true
		case speech.Seat == owner && pending && speech.Bid == "nulos":
			// Mandatory settlement after an unanswered ultimatum is not a voice.
			continue
		case speech.Seat == owner && speech.Passed:
			voice["decision"] = "pass"
		case speech.Seat == owner:
			if _, err := king.ParseBid(speech.Bid); err == nil {
				voice["decision"] = "accept"
			} else {
				voice["decision"] = speech.Bid
			}
		case speech.Passed:
			voice["pass"] = true
		default:
			voice["bid"] = speech.Bid
			pending = false
		}
		voices = append(voices, voice)
	}
	copyView["king_context_v1"] = map[string]any{"hand_index": hand, "prior_totals": totals, "speeches": voices}
	return copyView
}

// KingPlayViewWithContext is the offline public-prefix counterpart of the live
// ORLA projection. The base KingPlayView remains unchanged for legacy callers.
func KingPlayViewWithContext(table *king.Table, seat, firstLeader, beneficiado, hand int, totals [4]int, speeches []protocol.AuctionSpeech) (map[string]any, error) {
	view, err := KingPlayView(table, seat, firstLeader, beneficiado)
	if err != nil {
		return nil, err
	}
	return withKingBotContext(view, hand, totals, speeches), nil
}
