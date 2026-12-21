package king

import "fmt"

// orlaDeclaration compares complete declaration payloads on 48 deterministic
// balanced assignments. It does not consume a constructor or decision RNG.
func orlaDeclaration(v, l map[string]any) (map[string]any, error) {
	you, ok := astraInt(v["you"], 0, 3)
	declarer, valid := astraInt(v["declarer"], 0, 3)
	a, auctionOK := v["auction"].(map[string]any)
	owner, ownerOK := astraInt(a["dono"], 0, 3)
	if !ok || !valid || !auctionOK || !ownerOK || you != declarer || v["phase"] != "declaration" {
		return nil, fmt.Errorf("bot_orla: declaration: invalid actor or phase")
	}
	context := orlaObservation{owner: owner}
	if err := context.readContext(v); err != nil {
		return nil, fmt.Errorf("bot_orla: declaration: %w", err)
	}
	var sale *Bid
	if you != owner {
		award, ok := v["contract"].(map[string]any)
		buyer, valid := astraInt(award["buyer"], 0, 3)
		awardOwner, ownerValid := astraInt(award["owner"], 0, 3)
		bid, err := astraBid(award["bid"])
		if !ok || !valid || !ownerValid || buyer != you || awardOwner != you || err != nil || bid.Direction != Up || a["current_bid"] != bid.String() {
			return nil, fmt.Errorf("bot_orla: declaration: invalid sold award")
		}
		if rawBidder, present := a["current_bidder"]; present && rawBidder != nil {
			bidder, valid := astraInt(rawBidder, 0, 3)
			if !valid || bidder != buyer {
				return nil, fmt.Errorf("bot_orla: declaration: inconsistent bidder")
			}
		}
		sale = &bid
	}
	hand, own, err := astraCards(v["hand"])
	if err != nil || len(hand) != 13 {
		return nil, fmt.Errorf("bot_orla: declaration: invalid hand")
	}
	key := "set_trump"
	raw, exists := l[key]
	if other, has := l["declare"]; has {
		if exists || you != owner {
			return nil, fmt.Errorf("bot_orla: declaration: invalid owner menu")
		}
		key, raw = "declare", other
	}
	menu, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("bot_orla: declaration: missing menu")
	}
	gate, gateOK := a["eight_plus_offered"].(bool)
	if key == "declare" && !gateOK {
		return nil, fmt.Errorf("bot_orla: declaration: missing 8+ gate")
	}
	standing, bidder := "", -1
	if rawBid := a["current_bid"]; rawBid != nil {
		bid, err := astraBid(rawBid)
		if err != nil {
			return nil, fmt.Errorf("bot_orla: declaration: invalid standing bid")
		}
		standing = bid.String()
	}
	if rawBidder := a["current_bidder"]; rawBidder != nil {
		var valid bool
		bidder, valid = astraInt(rawBidder, 0, 3)
		if !valid || bidder == owner || standing == "" {
			return nil, fmt.Errorf("bot_orla: declaration: invalid standing bidder")
		}
	} else if sale != nil {
		bidder = you
	}
	belief, err := orlaNegotiationBelief(context, you, standing, bidder)
	if err != nil {
		return nil, err
	}
	if replay := belief.replayed; replay != nil && (!replay.Closed() || gateOK && replay.EightPlusOffered != gate) {
		return nil, fmt.Errorf("bot_orla: declaration: transcript disagrees with public state")
	}
	var candidates [7]map[string]any
	for _, item := range menu {
		payload, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("bot_orla: declaration: malformed payload")
		}
		index := -1
		if key == "set_trump" {
			if trump, exists := payload["trump"]; exists {
				if trump == nil && len(payload) == 2 {
					if payload["first_leader"] == "self" {
						index = 4
					}
					if payload["first_leader"] == "left" {
						index = 5
					}
				} else if len(payload) == 1 {
					if suit, ok := trump.(string); ok && suitOrderIndex(Suit(suit)) < 4 {
						index = suitOrderIndex(Suit(suit))
					}
				}
			}
		} else {
			switch payload["mode"] {
			case DeclareSuit:
				if len(payload) == 2 {
					if suit, ok := payload["suit"].(string); ok && suitOrderIndex(Suit(suit)) < 4 {
						index = suitOrderIndex(Suit(suit))
					}
				}
			case DeclareNoTrump:
				if len(payload) == 2 {
					if payload["opener"] == "self" {
						index = 4
					}
					if payload["opener"] == "left" {
						index = 5
					}
				}
			case DeclareNulos:
				if len(payload) == 1 && !gate {
					index = 6
				}
			}
		}
		if index < 0 || index >= len(candidates) || candidates[index] != nil {
			return nil, fmt.Errorf("bot_orla: declaration: illegal or duplicate payload")
		}
		candidates[index] = payload
	}
	count := 6
	if key == "declare" && !gate {
		count = 7
	}
	if len(menu) != count {
		return nil, fmt.Errorf("bot_orla: declaration: incomplete menu")
	}
	for i := 0; i < count; i++ {
		if candidates[i] == nil {
			return nil, fmt.Errorf("bot_orla: declaration: incomplete menu")
		}
	}
	var unseen [39]uint8
	for c, n := 0, 0; c < 52; c++ {
		if own&(uint64(1)<<c) == 0 {
			unseen[n] = uint8(c)
			n++
		}
	}
	permutations := [6][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
	var deals [48][4]uint64
	world := 0
	for block := 0; block < 8; block++ {
		cards := unseen
		// Eight fixed shuffles, each followed by all seat permutations.
		for i := len(cards) - 1; i > 0; i-- {
			j := int(uint64(mixSeed(int64(block+491), int64(i))) % uint64(i+1))
			cards[i], cards[j] = cards[j], cards[i]
		}
		for _, permutation := range permutations {
			deals[world][you] = own
			for i, c := range cards {
				seat := (you + 1 + permutation[i/13]) % 4
				deals[world][seat] |= uint64(1) << c
			}
			world++
		}
	}
	var weights [48]float64
	if err := orlaBidWeights(belief, deals[:], weights[:], nil); err != nil {
		return nil, err
	}
	var sums [7]float64
	for world, hands := range deals {
		for choice := 0; choice < count; choice++ {
			kind, trump, opener := FestaUp, uint8(choice), (you+1)%4
			if choice >= 4 {
				kind, trump = FestaNoTrump, 4
			}
			if choice == 4 {
				opener = you
			}
			if choice == 6 {
				kind = FestaDown
			}
			outcome := orlaEquity(hands, kind, trump, opener, you, owner, sale)
			sums[choice] += weights[world] * orlaUtility(&context, outcome, you)
		}
	}
	best := 0
	for i := 1; i < count; i++ {
		if sums[i] > sums[best] {
			best = i
		}
	}
	return map[string]any{key: candidates[best]}, nil
}
