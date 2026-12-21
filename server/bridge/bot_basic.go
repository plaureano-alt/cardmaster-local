package bridge

import "fmt"

// bridgeBasicBot supplies Marvin's legal high/low play and Einstein's standard
// positional play. Neither tier borrows a random strategy from another game.
type bridgeBasicBot struct{ standard bool }

func (*bridgeBasicBot) convProfile() string { return bridgeConventionProfile }

func (b *bridgeBasicBot) Decide(raw, menu any) (map[string]any, error) {
	view, ok := raw.(map[string]any)
	legal, lok := menu.(map[string]any)
	if !ok || !lok {
		return nil, fmt.Errorf("bridge: missing view or legal block")
	}
	if view["phase"] == "auction" {
		move, _, err := conventionMove(view, legal)
		return move, err
	}
	if view["phase"] != "play" {
		return nil, fmt.Errorf("bridge: unknown phase")
	}
	h, err := timoneiroMakeHand(view["hand"])
	if err != nil {
		return nil, err
	}
	pos, err := timoneiroPositionFromView(view, h)
	if err != nil {
		return nil, err
	}
	cards, err := almiranteCards(legal["play"])
	if err != nil || len(cards) == 0 {
		return nil, fmt.Errorf("bridge: no legal cards")
	}
	best := cards[0]
	for _, card := range cards {
		if card.Rank() < best.Rank() {
			best = card
		}
	}
	if len(pos.current) == 0 {
		if b.standard {
			// Standard leads: top of a touching honor sequence, otherwise
			// fourth best in the longest non-trump suit.
			s := Clubs
			for suit := Clubs; suit <= Spades; suit++ {
				if suit != pos.trump && (s == pos.trump || pos.hand.length[suit] > pos.hand.length[s]) {
					s = suit
				}
			}
			ranks := []Card{}
			for r := Ace; r >= Two; r-- {
				if pos.hand.ranks[s][r] {
					ranks = append(ranks, NewCard(s, r))
				}
			}
			if len(ranks) > 0 {
				best = ranks[min(3, len(ranks)-1)]
				if len(ranks) >= 2 && ranks[0].Rank() >= Ten && ranks[0].Rank() == ranks[1].Rank()+1 {
					best = ranks[0]
				}
			}
		}
	} else {
		winning := pos.current[0]
		led := winning.card.Suit()
		for _, p := range pos.current[1:] {
			if beats(p.card, winning.card, led, pos.trump) {
				winning = p
			}
		}
		// Marvin wins cheaply; Einstein plays second hand low, third
		// hand high, and lets partner's winning card run (basic finesse).
		tryWin := !b.standard || len(pos.current) >= 2
		if winning.seat%2 != pos.turn%2 && tryWin {
			found := false
			for _, card := range cards {
				if beats(card, winning.card, led, pos.trump) && (!found || card.Rank() < best.Rank()) {
					best = card
					found = true
				}
			}
		}
		// When void, take the trick with the lowest available trump.
		if pos.hand.length[led] == 0 && winning.seat%2 != pos.turn%2 {
			found := false
			for _, card := range cards {
				if card.Suit() == pos.trump && beats(card, winning.card, led, pos.trump) && (!found || card.Rank() < best.Rank()) {
					best = card
					found = true
				}
			}
		}
	}
	for _, card := range cards {
		if card == best {
			return map[string]any{"play": best.String()}, nil
		}
	}
	return nil, fmt.Errorf("bridge: chosen card outside host offer")
}
