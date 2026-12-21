package sueca

import "fmt"

// BotView builds the state a Sueca bot is allowed to reason from: its own hand,
// the trump suit, the trick in progress and every completed trick (lead, winner
// and the plays). Production (`live.Session.buildSuecaBotView`) and the test
// harness (`botViewAndLegalForTest`) both call this one function, and that is the
// point: Gitea #104 found that the live view gave BotGPTS less than the harness
// fed it, so we were shipping a weaker bot than the one we measured. With a
// single builder that disagreement cannot come back.
//
// Nothing hidden is in here: an opponent's hand never appears, only what the
// table has already played. The completed-trick history is what Paulo's rule asks
// for — «no Sueca player worth salt plays without knowing the card play history».
func BotView(table *Table, seat int, phase string) (map[string]any, error) {
	if table == nil {
		return nil, fmt.Errorf("sueca: no table to build a bot view from")
	}
	if seat < 0 || seat >= Seats {
		return nil, fmt.Errorf("sueca: seat %d out of range", seat)
	}
	view := map[string]any{
		"you":     seat,
		"phase":   phase,
		"trump":   string(table.Trump),
		"hand":    []any{},
		"history": []any{},
	}
	hand := make([]any, 0, len(table.Hands[seat]))
	for _, card := range table.Hands[seat] {
		hand = append(hand, card.String())
	}
	view["hand"] = hand
	history := make([]any, 0, len(table.Tricks))
	for _, trick := range table.Tricks {
		history = append(history, trickView(trick))
	}
	view["history"] = history
	if phase == "playing" {
		view["dealer"] = table.Dealer
		view["risks_total"] = table.Risks
	}
	// Gitea #149: the dealer's turned card is face up until played.
	if table.TrumpCard != (Card{}) && !table.TurnedCardPlayed() {
		view["trump_card"] = table.TrumpCard.String()
		view["dealer"] = table.Dealer
	}
	if len(table.Current) > 0 {
		plays := make([]any, 0, len(table.Current))
		for _, play := range table.Current {
			plays = append(plays, playView(play))
		}
		view["trick"] = map[string]any{"lead": table.Leader, "plays": plays}
	}
	return view, nil
}

func trickView(trick Trick) map[string]any {
	plays := make([]any, 0, len(trick.Plays))
	for _, play := range trick.Plays {
		plays = append(plays, playView(play))
	}
	return map[string]any{"lead": trick.Lead, "winner": trick.Winner, "plays": plays}
}

func playView(play Play) map[string]any {
	return map[string]any{"seat": play.Seat, "card": play.Card.String()}
}
