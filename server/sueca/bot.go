package sueca

import (
	"fmt"
	"sort"

	"cardmaster-local/server/plugin"
)

const (
	BotTierLegalFirst = "h0"
	BotTierCaptureMax = "h1"
	BotTierASTRS      = "bot_astrs"
	// BotTierBotGPT is Sueca's BotGPT port. Its in-game name is **BotGPTS**
	// (Paulo, 2026-11-23: one name per bot per game), so the tier id is
	// Sueca-only and can never be seated in a King or Bridge room.
	// Label key: `bot.gpts_label`.
	BotTierBotGPT = "bot_gpts"
)

type botProvider struct{}

type bot struct {
	tier string
	seed int64
}

func NewBotProvider() plugin.BotProvider { return &botProvider{} }

func (p *botProvider) NewBot(tier string, seed int64) (plugin.BotPlayer, error) {
	if tier == BotTierASTRS {
		return &astrsBot{seed: seed}, nil
	}
	if tier != BotTierLegalFirst && tier != BotTierCaptureMax && tier != BotTierBotGPT && tier != BotTierMestre {
		return nil, plugin.ErrUnknownTier
	}
	return &bot{tier: tier, seed: seed}, nil
}

func (b *bot) Decide(view any, legal any) (map[string]any, error) {
	v, ok := view.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid view")
	}
	l, ok := legal.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("invalid legal")
	}
	playRaw, _ := l["play"].([]any)
	if len(playRaw) == 0 {
		return nil, fmt.Errorf("no legal move")
	}
	legalCards := make([]Card, 0, len(playRaw))
	for _, item := range playRaw {
		token, ok := item.(string)
		if !ok {
			continue
		}
		card, err := ParseCard(token)
		if err == nil {
			legalCards = append(legalCards, card)
		}
	}
	if len(legalCards) == 0 {
		return nil, fmt.Errorf("no legal move")
	}
	if b.tier == BotTierMestre {
		return decideMestre(v, legalCards)
	}
	if b.tier == BotTierBotGPT {
		return b.decidePlayBotGPT(v, legalCards)
	}
	if b.tier == BotTierLegalFirst {
		return map[string]any{"play": legalCards[0].String()}, nil
	}
	return map[string]any{"play": chooseCaptureMax(v, legalCards).String()}, nil
}

func chooseCaptureMax(view map[string]any, legal []Card) Card {
	trump := Suit("")
	if raw, ok := view["trump"].(string); ok {
		trump = Suit(raw)
	}
	current := []Play{}
	if trick, ok := view["trick"].(map[string]any); ok && trick != nil {
		plays, _ := trick["plays"].([]any)
		for _, item := range plays {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			seat := asInt(row["seat"])
			token, _ := row["card"].(string)
			card, err := ParseCard(token)
			if err == nil {
				current = append(current, Play{Seat: seat, Card: card})
			}
		}
	}
	you := asInt(view["you"])
	if len(current) == 0 {
		// Lead: keep trumps for ruffing; lead the lowest side card.
		return lowestCheap(legal, trump)
	}
	partner := (you + 2) % Seats
	winner := TrickWinner(current, trump)
	if winner == partner {
		// Partner already holds the trick: never ruff or overtake. Duck low;
		// only when we play last (nobody can still beat partner) feed points
		// with a side card.
		if len(current) == Seats-1 {
			if card, ok := richestSide(legal, trump); ok {
				return card
			}
		}
		return lowestCheap(legal, trump)
	}
	pot := 0
	for _, p := range current {
		pot += CardPoints(p.Card)
	}
	// Capture with the cheapest winning card: side suits before trumps, then
	// lowest rank. Card points are NOT a reason to spend a high card when a
	// low one wins as well (AS/7S over 2S).
	var best Card
	found := false
	for _, candidate := range legal {
		sim := append(append([]Play(nil), current...), Play{Seat: you, Card: candidate})
		if TrickWinner(sim, trump) != you {
			continue
		}
		if candidate.Suit == trump && pot == 0 && !(current[0].Card.Suit == trump) {
			// Do not spend a trump on an empty trick.
			continue
		}
		if !found || cheaper(candidate, best, trump) {
			best, found = candidate, true
		}
	}
	if found {
		return best
	}
	return lowestCheap(legal, trump)
}

// cheaper orders cards by what they cost to give up: side cards before trumps,
// then by rank strength, then suit (deterministic).
func cheaper(a, b Card, trump Suit) bool {
	at, bt := a.Suit == trump, b.Suit == trump
	if at != bt {
		return bt
	}
	return lessCard(a, b)
}

// lowestCheap returns the cheapest card to give up (see cheaper).
func lowestCheap(cards []Card, trump Suit) Card {
	best := cards[0]
	for _, c := range cards[1:] {
		if cheaper(c, best, trump) {
			best = c
		}
	}
	return best
}

// richestSide returns the highest-point non-trump legal card, if any scores.
func richestSide(cards []Card, trump Suit) (Card, bool) {
	var best Card
	found := false
	for _, c := range cards {
		if c.Suit == trump || CardPoints(c) == 0 {
			continue
		}
		if !found || CardPoints(c) > CardPoints(best) || (CardPoints(c) == CardPoints(best) && lessCard(c, best)) {
			best, found = c, true
		}
	}
	return best, found
}

func lowestCard(cards []Card) Card {
	cp := append([]Card(nil), cards...)
	sort.Slice(cp, func(i, j int) bool { return lessCard(cp[i], cp[j]) })
	return cp[0]
}

func lessCard(a, b Card) bool {
	if rankStrength[a.Rank] != rankStrength[b.Rank] {
		return rankStrength[a.Rank] < rankStrength[b.Rank]
	}
	return suitIndex(a.Suit) < suitIndex(b.Suit)
}

func suitIndex(s Suit) int {
	switch s {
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

func asInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return 0
	}
}
