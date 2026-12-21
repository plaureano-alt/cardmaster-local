package king

import (
	"fmt"
	"sort"

	"cardmaster-local/server/plugin"
)

// botTierH0 is the heuristic-0 tier name.
const botTierH0 = "h0"

// botTierH1 is the heuristic-1 tier name.
const botTierH1 = "h1"

// botTierBotGPT is King's BotGPT port. Its in-game name is **BotGPTK**
// (Paulo, 2026-11-23: one name per bot per game — «Rename the king bot to
// BotGPTK and the sueca bot to BotGPTS. There is no way one of the bots can
// play both games»), so the tier id is King-only and can never be seated in a
// Sueca or Bridge room. Label key: `bot.gptk_label`.
const botTierBotGPT = "bot_gptk"

const botTierBotAstra = "bot_astra"
const botTierOrla = "bot_orla"

// botPlayer is a heuristic-0, heuristic-1 or BotGPTK bot instance.
type botPlayer struct {
	seed int64
	tier string

	// diag records how often BotGPTK could not reason from the public record.
	// Only the bot_gptk tier writes it; see bot_botgpt.go.
	diag botGPTDiagnostics
}

// NewBotProvider returns the King bot provider (heuristic-0 and heuristic-1).
func NewBotProvider() plugin.BotProvider {
	return &botProvider{}
}

// botProvider implements plugin.BotProvider for King.
type botProvider struct{}

func (p *botProvider) NewBot(tier string, seed int64) (plugin.BotPlayer, error) {
	if tier == botTierOrla {
		return &orlaPlayer{search: orlaSearch{seed: seed}}, nil
	}
	if tier != botTierH0 && tier != botTierH1 && tier != botTierBotGPT && tier != botTierBotAstra {
		return nil, plugin.ErrUnknownTier
	}
	return &botPlayer{seed: seed, tier: tier}, nil
}

// asInt converts a numeric value (int, int64, or float64) to int.
func asInt(v any) int {
	switch val := v.(type) {
	case int:
		return val
	case int64:
		return int(val)
	case float64:
		return int(val)
	default:
		return 0
	}
}

// Decide implements plugin.BotPlayer.Decide for heuristic-0 and heuristic-1.
func (b *botPlayer) Decide(view any, legal any) (map[string]any, error) {
	if v, ok := view.(map[string]any); ok && v["phase"] == "declaration" {
		l, ok := legal.(map[string]any)
		if !ok {
			return nil, errInvalidLegal
		}
		if _, owner := l["declare"]; owner {
			return b.declareOwner(v, l)
		}
		switch b.tier {
		case botTierBotAstra:
			return b.declareAstra(v, l)
		case botTierBotGPT:
			return b.declareBotGPT(v, l)
		case botTierH0:
			return b.declareH0(v, l)
		case botTierH1:
			return b.declareH1(v, l)
		default:
			return nil, fmt.Errorf("declaration: bot tier %q has no declaration implementation", b.tier)
		}
	}
	if b.tier == botTierBotAstra {
		move, err := b.decideAstra(view, legal)
		if err != nil {
			return nil, fmt.Errorf("bot_astra: %w", err)
		}
		return move, nil
	}
	v, ok := view.(map[string]any)
	if !ok {
		return nil, errInvalidView
	}
	l, ok := legal.(map[string]any)
	if !ok {
		return nil, errInvalidLegal
	}

	phase, _ := v["phase"].(string)

	switch phase {
	case "auction":
		if b.tier == botTierBotGPT {
			return b.decideAuctionBotGPT(v, l)
		}
		return b.decideAuction(v, l)
	case "playing":
		return b.decidePlay(v, l)
	default:
		return nil, errUnknownPhase
	}
}

func (b *botPlayer) decideAuction(v map[string]any, l map[string]any) (map[string]any, error) {
	// Both tiers share the net-profit doctrine; play policies stay distinct.
	handRaw, _ := v["hand"].([]any)
	hand := make([]Card, 0, len(handRaw))
	for _, item := range handRaw {
		if token, ok := item.(string); ok {
			if card, err := ParseCard(token); err == nil {
				hand = append(hand, card)
			}
		}
	}
	auction, _ := v["auction"].(map[string]any)
	evaluation := EvaluateBids(hand, DefaultBidPolicyWeights())
	if move := ultimatumResponse(auction, l, evaluation); move != nil {
		return move, nil
	}

	// Check if this is the beneficiado's answer phase
	declarer, hasDeclarer := v["declarer"]
	if hasDeclarer {
		declarerSeat := asInt(declarer)
		yourSeat := asInt(v["you"])

		if yourSeat == declarerSeat {
			if move := ownerUltimatum(auction, l, hand); move != nil {
				return move, nil
			}
			return beneficiadoAuctionDecision(auction, l, evaluation)
		}
		// We're not the declarer, but declarer is present - this shouldn't happen
		// in normal operation, but if it does, we should still bid normally
	}

	// Both tiers choose the highest affordable rung, never a preference tie.
	var bestBid string
	if bidList, ok := l["bid"].([]any); ok && len(bidList) > 0 {
		// Find the highest affordable legal rung above the current bid.
		// Never bid a preference rung: a seat that can only re-tie the current
		// bid passes, so the auction always terminates.
		for _, item := range bidList {
			bidStr, ok := item.(string)
			if !ok {
				continue
			}
			bid, err := ParseBid(bidStr)
			if err != nil {
				continue
			}
			// Legal lists normally enforce this gate, but keep the pure policy
			// safe even when handed an over-inclusive list.
			eightPlus, _ := auction["eight_plus_offered"].(bool)
			if eightPlus && bid.Direction == Down && bid.Tricks == 3 {
				continue
			}
			for _, rung := range evaluation.Rungs {
				if rung.Bid != bid || !rung.Affordable || !outranksCurrent(v, bid) {
					continue
				}
				if bestBid == "" {
					bestBid = bidStr
				} else if previous, _ := ParseBid(bestBid); Outranks(bid, previous) {
					bestBid = bidStr
				}
			}
		}
	}
	if bestBid != "" {
		return map[string]any{"bid": bestBid}, nil
	}

	// No legal bid available, pass if allowed.
	if pass, ok := l["pass"].(bool); ok && pass {
		return map[string]any{"pass": true}, nil
	}

	// Neither a bid nor a pass is legal: say so instead of dressing the
	// illegal pass up as a move.  The host's validation used to hide this.
	return nil, errNoLegalBid
}

func (b *botPlayer) decidePlay(v map[string]any, l map[string]any) (map[string]any, error) {
	if b.tier == botTierBotGPT {
		return b.decidePlayBotGPT(v, l)
	}
	if playList, ok := l["play"].([]any); ok && len(playList) > 0 {
		cards := make([]Card, 0, len(playList))
		for _, p := range playList {
			if cardStr, ok := p.(string); ok {
				card, err := ParseCard(cardStr)
				if err == nil {
					cards = append(cards, card)
				}
			}
		}
		if len(cards) == 0 {
			return nil, errNoLegalPlay
		}
		policy := liveTierPlayPolicy(b.tier)
		chosen, err := DecidePlayPolicyCard(policy, v, cards)
		if err != nil {
			return nil, err
		}
		return map[string]any{"play": chosen.String()}, nil
	}
	return nil, errNoLegalPlay
}

// decidePlayH1 implements the h1 play policy.
func (b *botPlayer) decidePlayH1(v map[string]any, l map[string]any, cards []Card) (map[string]any, error) {
	trick, ok := v["trick"].(map[string]any)
	yourSeat := asInt(v["you"])

	if !ok || trick == nil {
		// Leading: h1 leading policy
		return b.decideLeadH1(v, cards)
	}

	lead := asInt(trick["lead"])
	if lead == yourSeat {
		// Leading: h1 leading policy
		return b.decideLeadH1(v, cards)
	}

	// Following: determine if we can win and choose accordingly
	// Get the led suit
	ledSuit := cards[0].Suit // We know we have at least one card of led suit if following
	if len(trick["plays"].([]any)) > 0 {
		if firstPlay, ok := trick["plays"].([]any)[0].(map[string]any); ok {
			if cardStr, ok := firstPlay["card"].(string); ok {
				ledCard, _ := ParseCard(cardStr)
				ledSuit = ledCard.Suit
			}
		}
	}

	// Check if we are void of the led suit
	weAreVoid := true
	for _, card := range cards {
		if card.Suit == ledSuit {
			weAreVoid = false
			break
		}
	}

	// Determine contract info (handle nil gracefully)
	contract := v["contract"]
	var contractMap map[string]any
	if contract != nil {
		contractMap, _ = contract.(map[string]any)
	}
	buyer := -1
	if contractMap != nil {
		if buyerVal, ok := contractMap["buyer"]; ok {
			buyer = asInt(buyerVal)
		}
	}

	// Determine tricks won
	tricksWon := v["tricks_won"]
	var tricksWonMap map[string]any
	if tricksWon != nil {
		tricksWonMap, _ = tricksWon.(map[string]any)
	}
	yourTricks := 0
	if tricksWonMap != nil {
		if yourTricksVal, ok := tricksWonMap[fmt.Sprintf("%d", asInt(v["you"]))]; ok {
			yourTricks = asInt(yourTricksVal)
		}
	}

	// Find winning cards
	winningCards := make([]Card, 0)
	losingCards := make([]Card, 0)

	// Get trump suit
	trumpStr, _ := v["trump"].(string)
	var trumpSuit *Suit
	if trumpStr != "" {
		s := Suit(trumpStr)
		trumpSuit = &s
	}

	for _, card := range cards {
		// Simulate playing this card
		simPlays := make([]Card, len(trick["plays"].([]any))+1)
		for i, p := range trick["plays"].([]any) {
			if playMap, ok := p.(map[string]any); ok {
				if cardStr, ok := playMap["card"].(string); ok {
					c, _ := ParseCard(cardStr)
					simPlays[i] = c
				}
			}
		}
		simPlays[len(simPlays)-1] = card

		winnerIdx := TrickWinner(simPlays, trumpSuit)
		if winnerIdx == len(simPlays)-1 {
			winningCards = append(winningCards, card)
		} else {
			losingCards = append(losingCards, card)
		}
	}

	// Determine if winning helps, hurts, or is neutral
	winningHelps := false
	winningHurts := false

	if contractMap != nil && contractMap["bid"] != nil {
		bidStr := contractMap["bid"].(string)
		bid, _ := ParseBid(bidStr)

		if buyer == yourSeat {
			// We are the buyer
			if bid.Direction == Up {
				// N+ contract: we want to make tricks
				if yourTricks < bid.Tricks {
					winningHelps = true
				} else {
					winningHurts = true
				}
			} else {
				// N- contract: we want to avoid tricks
				winningHurts = true
			}
		} else {
			// We are not the buyer
			if bid.Direction == Up {
				// N+ contract: buyer wants tricks, we don't care
				winningHelps = true
			} else {
				// N- contract: buyer wants to avoid tricks, we don't care
				winningHurts = true
			}
		}
	} else {
		// No settled contract yet - winning is neutral
		winningHelps = true
	}

	// Apply h1 policy
	if winningHelps {
		// Play the cheapest winning card
		// Trump only counts as a winner when void of led suit
		if weAreVoid {
			// All cards are potential winners (trumps or void follow)
			if len(winningCards) > 0 {
				return map[string]any{"play": cheapestCard(winningCards).String()}, nil
			}
		}
		// We have the led suit, so trumps don't win unless we're void
		// Filter winning cards to only include led-suit cards (trumps don't win when holding led suit)
		ledSuitWinners := make([]Card, 0)
		for _, card := range winningCards {
			if card.Suit == ledSuit {
				ledSuitWinners = append(ledSuitWinners, card)
			}
		}
		if len(ledSuitWinners) > 0 {
			return map[string]any{"play": cheapestCard(ledSuitWinners).String()}, nil
		}
		// No led-suit winning cards, play cheapest
		return map[string]any{"play": cheapestCard(cards).String()}, nil
	}

	if winningHurts {
		// Play the cheapest card that cannot win; if every legal card wins, play the cheapest winner
		if len(losingCards) > 0 {
			return map[string]any{"play": cheapestCard(losingCards).String()}, nil
		}
		// Every card wins, play cheapest winner
		return map[string]any{"play": cheapestCard(cards).String()}, nil
	}

	// Neutral: shed the lowest card of the led suit; when void, keep trumps and shed the lowest card of your longest other suit
	if !weAreVoid {
		// Find lowest card of led suit
		for _, card := range cards {
			if card.Suit == ledSuit {
				return map[string]any{"play": card.String()}, nil
			}
		}
	}

	// Void of led suit - keep trumps, shed lowest from longest other suit
	// Count suits (excluding trumps)
	suitCounts := make(map[Suit]int)
	for _, card := range cards {
		if trumpSuit != nil && card.Suit == *trumpSuit {
			continue // Don't count trumps
		}
		suitCounts[card.Suit]++
	}

	// Find longest non-trump suit
	var longestSuit Suit
	maxCount := 0
	suitOrder := []Suit{Clubs, Diamonds, Hearts, Spades}
	for _, s := range suitOrder {
		if suitCounts[s] > maxCount {
			maxCount = suitCounts[s]
			longestSuit = s
		}
	}

	// Find lowest card of longest suit
	for _, card := range cards {
		if trumpSuit != nil && card.Suit == *trumpSuit {
			continue
		}
		if card.Suit == longestSuit {
			return map[string]any{"play": card.String()}, nil
		}
	}

	// Fallback: play lowest non-trump
	for _, card := range cards {
		if trumpSuit != nil && card.Suit == *trumpSuit {
			continue
		}
		return map[string]any{"play": card.String()}, nil
	}

	// Fallback: play lowest
	return map[string]any{"play": cards[0].String()}, nil
}

// decideLeadH1 implements the h1 leading policy.
func (b *botPlayer) decideLeadH1(v map[string]any, cards []Card) (map[string]any, error) {
	// Determine contract info (handle nil gracefully)
	contract := v["contract"]
	var contractMap map[string]any
	if contract != nil {
		contractMap, _ = contract.(map[string]any)
	}
	buyer := -1
	if contractMap != nil {
		if buyerVal, ok := contractMap["buyer"]; ok {
			buyer = asInt(buyerVal)
		}
	}

	// Determine tricks needed
	tricksNeeded := 0
	if contractMap != nil && contractMap["bid"] != nil {
		bidStr := contractMap["bid"].(string)
		bid, _ := ParseBid(bidStr)

		if buyer == asInt(v["you"]) && bid.Direction == Up {
			// We are buyer of N+ below target
			tricksWon := v["tricks_won"]
			var tricksWonMap map[string]any
			if tricksWon != nil {
				tricksWonMap, _ = tricksWon.(map[string]any)
			}
			yourTricks := 0
			if tricksWonMap != nil {
				if yourTricksVal, ok := tricksWonMap[fmt.Sprintf("%d", asInt(v["you"]))]; ok {
					yourTricks = asInt(yourTricksVal)
				}
			}
			tricksNeeded = bid.Tricks - yourTricks
		}
	}

	// Count suits
	suitCounts := make(map[Suit]int)
	for _, card := range cards {
		suitCounts[card.Suit]++
	}

	// Find longest suit(s)
	suitOrder := []Suit{Clubs, Diamonds, Hearts, Spades}
	maxCount := 0
	for _, s := range suitOrder {
		if suitCounts[s] > maxCount {
			maxCount = suitCounts[s]
		}
	}

	var longestSuits []Suit
	for _, s := range suitOrder {
		if suitCounts[s] == maxCount {
			longestSuits = append(longestSuits, s)
		}
	}

	// Get trump suit
	trumpStr, _ := v["trump"].(string)
	var trumpSuit *Suit
	if trumpStr != "" {
		s := Suit(trumpStr)
		trumpSuit = &s
	}

	if tricksNeeded > 0 {
		// Needing tricks: buyer of N+ below target
		// Lead the highest card of your longest suit, trumps excluded unless that is your only length
		if len(longestSuits) == 1 && trumpSuit != nil && longestSuits[0] == *trumpSuit {
			// Only trump suit - lead highest trump
			return map[string]any{"play": highestCard(cards).String()}, nil
		}

		// Find highest card of longest non-trump suit
		for _, s := range longestSuits {
			if trumpSuit != nil && s == *trumpSuit {
				continue
			}
			// Find highest card of this suit
			var highest Card
			highestRank := 0
			for _, card := range cards {
				if card.Suit == s && rankStrength[card.Rank] > highestRank {
					highest = card
					highestRank = rankStrength[card.Rank]
				}
			}
			if highestRank > 0 {
				return map[string]any{"play": highest.String()}, nil
			}
		}
	}

	if contractMap != nil && contractMap["bid"] != nil {
		bidStr := contractMap["bid"].(string)
		bid, _ := ParseBid(bidStr)

		if buyer == asInt(v["you"]) && bid.Direction == Down {
			// Avoiding tricks: buyer of N-
			// Lead the lowest card of your longest suit
			for _, s := range longestSuits {
				for _, card := range cards {
					if card.Suit == s {
						return map[string]any{"play": card.String()}, nil
					}
				}
			}
		}
	}

	// Neutral: lead the lowest card of your longest non-trump suit; ties broken by suitOrderIndex
	for _, s := range longestSuits {
		if trumpSuit != nil && s == *trumpSuit {
			continue
		}
		for _, card := range cards {
			if card.Suit == s {
				return map[string]any{"play": card.String()}, nil
			}
		}
	}

	// Fallback: if only trumps, use lowest
	if len(longestSuits) == 1 && trumpSuit != nil && longestSuits[0] == *trumpSuit {
		for _, card := range cards {
			if card.Suit == *trumpSuit {
				return map[string]any{"play": card.String()}, nil
			}
		}
	}

	// Fallback: play lowest
	return map[string]any{"play": cards[0].String()}, nil
}

// estimateTricks estimates how many tricks the hand can take.
// Formula: +1 for each ace, +1 for each king held with length >= 2 in that suit,
// +1 per card of your longest suit beyond 3, -1 for each void outside your longest suit.
// Clamp to 0..13.
func estimateTricks(v map[string]any) int {
	// Get hand from view
	handRaw, ok := v["hand"].([]any)
	if !ok || len(handRaw) == 0 {
		return 0
	}

	hand := make([]Card, 0, len(handRaw))
	for _, h := range handRaw {
		if cardStr, ok := h.(string); ok {
			card, err := ParseCard(cardStr)
			if err == nil {
				hand = append(hand, card)
			}
		}
	}

	if len(hand) == 0 {
		return 0
	}

	estimate := 0

	// Count suits
	suitCounts := make(map[Suit]int)
	for _, card := range hand {
		suitCounts[card.Suit]++
	}

	// Find longest suit
	var longestSuit Suit
	maxCount := 0
	suitOrder := []Suit{Clubs, Diamonds, Hearts, Spades}
	for _, s := range suitOrder {
		if suitCounts[s] > maxCount {
			maxCount = suitCounts[s]
			longestSuit = s
		}
	}

	// +1 for each ace
	for _, card := range hand {
		if card.Rank == Ace {
			estimate++
		}
	}

	// +1 for each king held with length >= 2 in that suit
	for _, card := range hand {
		if card.Rank == King && suitCounts[card.Suit] >= 2 {
			estimate++
		}
	}

	// +1 per card of your longest suit beyond 3
	if maxCount > 3 {
		estimate += (maxCount - 3)
	}

	// -1 for each void outside your longest suit
	for _, s := range suitOrder {
		if s != longestSuit && suitCounts[s] == 0 {
			estimate--
		}
	}

	// Clamp to 0..13
	if estimate < 0 {
		estimate = 0
	}
	if estimate > 13 {
		estimate = 13
	}

	return estimate
}

// cheapestCard returns the cheapest card (lowest rank, then lowest suit).
func cheapestCard(cards []Card) Card {
	sort.Slice(cards, func(i, j int) bool {
		ri := rankStrength[cards[i].Rank]
		rj := rankStrength[cards[j].Rank]
		if ri != rj {
			return ri < rj
		}
		si := suitOrderIndex(cards[i].Suit)
		sj := suitOrderIndex(cards[j].Suit)
		return si < sj
	})
	return cards[0]
}

// highestCard returns the highest card (highest rank, then highest suit).
func highestCard(cards []Card) Card {
	sort.Slice(cards, func(i, j int) bool {
		ri := rankStrength[cards[i].Rank]
		rj := rankStrength[cards[j].Rank]
		if ri != rj {
			return ri > rj
		}
		si := suitOrderIndex(cards[i].Suit)
		sj := suitOrderIndex(cards[j].Suit)
		return si > sj
	})
	return cards[0]
}

// sortCardsByStrength sorts cards by rank (lowest first), then by suit order.
func sortCardsByStrength(cards []Card) {
	sort.Slice(cards, func(i, j int) bool {
		ri := rankStrength[cards[i].Rank]
		rj := rankStrength[cards[j].Rank]
		if ri != rj {
			return ri < rj
		}
		// Tie-break by suit order
		si := suitOrderIndex(cards[i].Suit)
		sj := suitOrderIndex(cards[j].Suit)
		return si < sj
	})
}

func suitOrderIndex(suit Suit) int {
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

// outranksCurrent reports whether bid strictly outranks the auction's current
// bid.  An empty current bid (open auction) is outranked by any legal rung.
// Preference rungs - equal points, lower ladder position - do NOT outrank it.
func outranksCurrent(v map[string]any, bid Bid) bool {
	a, ok := v["auction"].(map[string]any)
	if !ok {
		return true
	}
	cur, _ := a["current_bid"].(string)
	if cur == "" {
		return true
	}
	cb, err := ParseBid(cur)
	if err != nil {
		return true
	}
	return Outranks(bid, cb)
}

// Error values for bot decisions.
var (
	errInvalidView      = errBot("invalid view: expected map[string]any")
	errInvalidLegal     = errBot("invalid legal: expected map[string]any")
	errUnknownPhase     = errBot("unknown phase")
	errNoLegalBid       = errBot("no legal bid available")
	errNoLegalPlay      = errBot("no legal play available")
	errInvalidBidValue  = errBot("invalid bid value")
	errInvalidPassValue = errBot("invalid pass value")
)

type errBot string

func (e errBot) Error() string { return string(e) }
