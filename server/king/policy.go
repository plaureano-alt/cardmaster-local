package king

import (
	"fmt"
	"sort"

	"cardmaster-local/server/plugin"
)

const (
	PolicyLegacyH0      = "legacy_h0"
	PolicyLegacyH1      = "legacy_h1"
	PolicyCaptureValue  = "capture_value"
	PolicyDangerAvoider = "danger_avoider"
	PolicyTrumpControl  = "trump_control"
	PolicySafeLead      = "safe_lead"
)

func liveTierPlayPolicy(tier string) string {
	switch tier {
	case botTierH0:
		return PolicySafeLead
	case botTierH1:
		return PolicyDangerAvoider
	default:
		return ""
	}
}

func DecidePlayPolicyCard(policy string, view map[string]any, legalCards []Card) (Card, error) {
	cards := append([]Card(nil), legalCards...)
	if len(cards) == 0 {
		return Card{}, errNoLegalPlay
	}
	switch policy {
	case PolicyLegacyH0:
		return decideLegacyH0Play(view, cards), nil
	case PolicyLegacyH1:
		return decideLegacyH1Play(view, cards)
	case PolicyCaptureValue:
		ctx := parsePolicyContext(view)
		return captureValueChoice(ctx, cards), nil
	case PolicyDangerAvoider:
		ctx := parsePolicyContext(view)
		return dangerAvoiderChoice(ctx, cards), nil
	case PolicyTrumpControl:
		ctx := parsePolicyContext(view)
		return trumpControlChoice(ctx, cards), nil
	case PolicySafeLead:
		ctx := parsePolicyContext(view)
		return safeLeadChoice(ctx, cards), nil
	default:
		return Card{}, plugin.ErrUnknownTier
	}
}

func decideLegacyH0Play(v map[string]any, cards []Card) Card {
	sortCardsByStrength(cards)
	trick, ok := v["trick"].(map[string]any)
	if !ok {
		return cards[0]
	}
	lead := asInt(trick["lead"])
	yourSeat := asInt(v["you"])
	if lead == yourSeat {
		return cards[0]
	}
	plays, _ := trick["plays"].([]any)
	if len(plays) == 0 {
		return cards[0]
	}
	firstPlay, ok := plays[0].(map[string]any)
	if !ok {
		return cards[0]
	}
	cardStr, _ := firstPlay["card"].(string)
	ledCard, err := ParseCard(cardStr)
	if err != nil {
		return cards[0]
	}
	ledSuit := ledCard.Suit
	for _, card := range cards {
		if card.Suit == ledSuit {
			return card
		}
	}
	trump, _ := v["trump"].(string)
	if trump != "" {
		trumpSuit := Suit(trump)
		for _, card := range cards {
			if card.Suit == trumpSuit {
				return card
			}
		}
	}
	return cards[0]
}

func decideLegacyH1Play(v map[string]any, cards []Card) (Card, error) {
	b := &botPlayer{}
	move, err := b.decidePlayH1(v, nil, cards)
	if err != nil {
		return Card{}, err
	}
	play, _ := move["play"].(string)
	card, err := ParseCard(play)
	if err != nil {
		return Card{}, fmt.Errorf("legacy_h1 parse play: %w", err)
	}
	return card, nil
}

type policyTrickPlay struct {
	Card Card
}

type policyPlayContext struct {
	you             int
	trump           *Suit
	contract        Contract
	currentTrick    []policyTrickPlay
	completedTricks int
	kingHeartsSafe  bool // KH is held by us or already public, so AH is not a magnet
}

func parsePolicyContext(view map[string]any) policyPlayContext {
	ctx := policyPlayContext{you: asInt(view["you"])}
	if trumpStr, ok := view["trump"].(string); ok && trumpStr != "" {
		suit := Suit(trumpStr)
		ctx.trump = &suit
	}
	ctx.contract = inferPolicyContract(view, ctx.trump)
	if hand, ok := view["hand"].([]any); ok {
		for _, token := range hand {
			ctx.kingHeartsSafe = ctx.kingHeartsSafe || token == "KH"
		}
	}
	if history, ok := view["history"].([]any); ok {
		for _, raw := range history {
			if _, plays, err := parseHistoryTrick(raw); err == nil {
				ctx.kingHeartsSafe = ctx.kingHeartsSafe || holdsKingOfHearts(plays)
			}
		}
	}
	ctx.completedTricks = policyTricksCompleted(view["tricks_won"])
	if trick, ok := view["trick"].(map[string]any); ok {
		if rawPlays, ok := trick["plays"].([]any); ok {
			for _, raw := range rawPlays {
				playMap, ok := raw.(map[string]any)
				if !ok {
					continue
				}
				token, _ := playMap["card"].(string)
				card, err := ParseCard(token)
				if err != nil {
					continue
				}
				ctx.currentTrick = append(ctx.currentTrick, policyTrickPlay{Card: card})
				ctx.kingHeartsSafe = ctx.kingHeartsSafe || card == (Card{Rank: King, Suit: Hearts})
			}
		}
	}
	return ctx
}

func inferPolicyContract(view map[string]any, trump *Suit) Contract {
	switch raw := view["contract"].(type) {
	case string:
		return Contract(raw)
	case map[string]any:
		bidStr, _ := raw["bid"].(string)
		bid, err := ParseBid(bidStr)
		if err == nil && bid.Direction == Down {
			return FestaDown
		}
		if trump != nil {
			return FestaUp
		}
		// A free award has no bid; its kind distinguishes nulos from sempas.
		if err != nil && (raw["kind"] == string(FestaDown) || raw["kind"] == "nulos") {
			return FestaDown
		}
		return FestaNoTrump
	default:
		if trump == nil {
			return FestaNoTrump
		}
		return FestaUp
	}
}

func policyTricksCompleted(raw any) int {
	bySeat, ok := raw.(map[string]any)
	if !ok {
		return 0
	}
	total := 0
	for _, key := range []string{"0", "1", "2", "3"} {
		total += asInt(bySeat[key])
	}
	return total
}

func captureValueChoice(ctx policyPlayContext, cards []Card) Card {
	if len(ctx.currentTrick) == 0 {
		if isPositiveCaptureContract(ctx.contract) {
			return strongest(cards)
		}
		return weakest(cards)
	}
	winners, losers := splitPolicyWinners(ctx, cards)
	if len(winners) == 0 {
		return weakest(cards)
	}
	bestWinner := winners[0]
	bestValue := immediateTrickValue(ctx, appendPolicyCurrent(ctx, bestWinner))
	for _, candidate := range winners[1:] {
		value := immediateTrickValue(ctx, appendPolicyCurrent(ctx, candidate))
		if value > bestValue || (value == bestValue && weaker(candidate, bestWinner)) {
			bestWinner = candidate
			bestValue = value
		}
	}
	if bestValue > 0 {
		return bestWinner
	}
	if len(losers) > 0 {
		return weakest(losers)
	}
	return bestWinner
}

func dangerAvoiderChoice(ctx policyPlayContext, cards []Card) Card {
	if isPositiveCaptureContract(ctx.contract) {
		return captureValueChoice(ctx, cards)
	}
	if len(ctx.currentTrick) == 0 {
		return safestLead(ctx, cards)
	}
	winners, losers := splitPolicyWinners(ctx, cards)
	if len(losers) > 0 {
		sort.Slice(losers, func(i, j int) bool {
			di := dangerScore(ctx, losers[i], false)
			dj := dangerScore(ctx, losers[j], false)
			if di != dj {
				return di > dj
			}
			return stronger(losers[i], losers[j])
		})
		return losers[0]
	}
	// Last to play and forced to win: the capture is certain, so cash the
	// highest liability without adding penalties to this trick. A low winner
	// is still useful as an escape on a later lead.
	if len(ctx.currentTrick) == NSeats-1 {
		best := winners[0]
		for _, c := range winners[1:] {
			value := immediateTrickValue(ctx, appendPolicyCurrent(ctx, c))
			bestValue := immediateTrickValue(ctx, appendPolicyCurrent(ctx, best))
			if value > bestValue || value == bestValue && stronger(c, best) {
				best = c
			}
		}
		return best
	}
	sort.Slice(winners, func(i, j int) bool {
		di := dangerScore(ctx, winners[i], true)
		dj := dangerScore(ctx, winners[j], true)
		if di != dj {
			return di < dj
		}
		return weaker(winners[i], winners[j])
	})
	return winners[0]
}

func trumpControlChoice(ctx policyPlayContext, cards []Card) Card {
	if ctx.trump == nil || (ctx.contract != FestaUp && ctx.contract != FestaNoTrump && ctx.contract != FestaDown) {
		return captureValueChoice(ctx, cards)
	}
	trumps, nonTrumps := splitPolicyBySuit(cards, *ctx.trump)
	if len(ctx.currentTrick) == 0 {
		if ctx.contract == FestaDown {
			if len(nonTrumps) > 0 {
				return weakest(nonTrumps)
			}
			return weakest(cards)
		}
		if len(trumps) >= 4 {
			return strongest(trumps)
		}
		if len(nonTrumps) > 0 {
			return strongest(nonTrumps)
		}
		return strongest(cards)
	}
	if ctx.contract == FestaDown {
		if len(nonTrumps) > 0 {
			return weakest(nonTrumps)
		}
		return weakest(cards)
	}
	winners, losers := splitPolicyWinners(ctx, cards)
	if len(winners) == 0 {
		return weakest(cards)
	}
	winningTrumps := make([]Card, 0, len(winners))
	for _, c := range winners {
		if c.Suit == *ctx.trump {
			winningTrumps = append(winningTrumps, c)
		}
	}
	if len(winningTrumps) > 0 {
		return weakest(winningTrumps)
	}
	if len(losers) > 0 {
		return weakest(losers)
	}
	return weakest(winners)
}

func safeLeadChoice(ctx policyPlayContext, cards []Card) Card {
	if len(ctx.currentTrick) == 0 {
		return safestLead(ctx, cards)
	}
	winners, losers := splitPolicyWinners(ctx, cards)
	if len(losers) > 0 {
		return weakest(losers)
	}
	if len(winners) > 0 {
		return weakest(winners)
	}
	return weakest(cards)
}

func safestLead(ctx policyPlayContext, cards []Card) Card {
	type suitStat struct {
		suit   Suit
		count  int
		min    Card
		danger int
	}
	stats := map[Suit]*suitStat{}
	for _, c := range cards {
		stat := stats[c.Suit]
		if stat == nil {
			stats[c.Suit] = &suitStat{
				suit:   c.Suit,
				count:  1,
				min:    c,
				danger: dangerScore(ctx, c, false),
			}
			continue
		}
		stat.count++
		stat.danger += dangerScore(ctx, c, false)
		if weaker(c, stat.min) {
			stat.min = c
		}
	}

	candidates := make([]suitStat, 0, len(stats))
	for _, stat := range stats {
		if heartsLeadBlocked(ctx.contract) && stat.suit == Hearts && len(stats) > 1 {
			continue
		}
		candidates = append(candidates, *stat)
	}
	if len(candidates) == 0 {
		return weakest(cards)
	}
	sort.Slice(candidates, func(i, j int) bool {
		if ctx.contract == NoTricks || ctx.contract == FestaDown || ctx.contract == LastTwoTricks {
			// Every trick carries the same liability, regardless of suit length.
			// Prefer a low exit with cover over a short suit headed by an ace.
			ri, rj := rankStrength[candidates[i].min.Rank], rankStrength[candidates[j].min.Rank]
			if ri != rj {
				return ri < rj
			}
			if candidates[i].count != candidates[j].count {
				return candidates[i].count > candidates[j].count
			}
		} else {
			// In card-penalty hands, shed short safe suits to create discards.
			if candidates[i].danger != candidates[j].danger {
				return candidates[i].danger < candidates[j].danger
			}
			if candidates[i].count != candidates[j].count {
				return candidates[i].count < candidates[j].count
			}
		}
		return weaker(candidates[i].min, candidates[j].min)
	})
	return candidates[0].min
}

func heartsLeadBlocked(contract Contract) bool {
	return contract == NoHearts || contract == NoKingOfHearts
}

func dangerScore(ctx policyPlayContext, c Card, forcedWin bool) int {
	switch ctx.contract {
	case NoHearts:
		if c.Suit == Hearts {
			return 20
		}
	case NoQueens:
		if c.Rank == Queen {
			return 50
		}
	case NoKingsJacks:
		if c.Rank == King || c.Rank == Jack {
			return 30
		}
	case NoKingOfHearts:
		if c.Rank == King && c.Suit == Hearts {
			return 160
		}
		if c.Rank == Ace && c.Suit == Hearts && !ctx.kingHeartsSafe {
			return 120 // catches the unseen KH; shed it whenever it can lose
		}
	case LastTwoTricks:
		if ctx.completedTricks >= 11 {
			return 90
		}
	case NoTricks:
		return 20
	case FestaDown:
		return 75
	}
	if forcedWin {
		return 5
	}
	return 0
}

func immediateTrickValue(ctx policyPlayContext, trick []Card) int {
	switch ctx.contract {
	case FestaUp, FestaNoTrump:
		return 25
	case FestaDown:
		return -75
	case NoTricks:
		return -20
	case NoHearts:
		return -20 * policyCountCards(trick, func(c Card) bool { return c.Suit == Hearts })
	case NoQueens:
		return -50 * policyCountCards(trick, func(c Card) bool { return c.Rank == Queen })
	case NoKingsJacks:
		return -30 * policyCountCards(trick, func(c Card) bool { return c.Rank == King || c.Rank == Jack })
	case NoKingOfHearts:
		for _, c := range trick {
			if c.Suit == Hearts && c.Rank == King {
				return -160
			}
		}
		return 0
	case LastTwoTricks:
		if ctx.completedTricks >= 11 {
			return -90
		}
		return 0
	default:
		return 0
	}
}

func isPositiveCaptureContract(contract Contract) bool {
	return contract == FestaUp || contract == FestaNoTrump
}

func appendPolicyCurrent(ctx policyPlayContext, card Card) []Card {
	out := make([]Card, 0, len(ctx.currentTrick)+1)
	for _, play := range ctx.currentTrick {
		out = append(out, play.Card)
	}
	out = append(out, card)
	return out
}

func splitPolicyWinners(ctx policyPlayContext, cards []Card) (winners []Card, losers []Card) {
	if len(ctx.currentTrick) == 0 {
		return append([]Card(nil), cards...), nil
	}
	for _, card := range cards {
		trick := appendPolicyCurrent(ctx, card)
		if TrickWinner(trick, ctx.trump) == len(trick)-1 {
			winners = append(winners, card)
		} else {
			losers = append(losers, card)
		}
	}
	return winners, losers
}

func splitPolicyBySuit(cards []Card, suit Suit) (matching []Card, other []Card) {
	for _, c := range cards {
		if c.Suit == suit {
			matching = append(matching, c)
		} else {
			other = append(other, c)
		}
	}
	return matching, other
}

func policyCountCards(cards []Card, pred func(Card) bool) int {
	total := 0
	for _, c := range cards {
		if pred(c) {
			total++
		}
	}
	return total
}

func weakest(cards []Card) Card {
	cp := append([]Card(nil), cards...)
	sort.Slice(cp, func(i, j int) bool { return weaker(cp[i], cp[j]) })
	return cp[0]
}

func strongest(cards []Card) Card {
	cp := append([]Card(nil), cards...)
	sort.Slice(cp, func(i, j int) bool { return stronger(cp[i], cp[j]) })
	return cp[0]
}

func weaker(a, b Card) bool {
	ra := rankStrength[a.Rank]
	rb := rankStrength[b.Rank]
	if ra != rb {
		return ra < rb
	}
	return policySuitOrder(a.Suit) < policySuitOrder(b.Suit)
}

func stronger(a, b Card) bool {
	ra := rankStrength[a.Rank]
	rb := rankStrength[b.Rank]
	if ra != rb {
		return ra > rb
	}
	return policySuitOrder(a.Suit) > policySuitOrder(b.Suit)
}

func policySuitOrder(suit Suit) int {
	switch suit {
	case Clubs:
		return 0
	case Diamonds:
		return 1
	case Hearts:
		return 2
	case Spades:
		return 3
	default:
		return 4
	}
}
