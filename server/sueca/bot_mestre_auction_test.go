package sueca

import "testing"

// TestBotMestreRejectsUnsupportedAuction pins the actual Sueca API while the
// requested 32/32/64 bid-cap review is blocked: BotView has no auction state,
// the provider accepts only legal.play, and decideMestre ranks []Card, not bids.
// These are concrete Sueca hands, not a second auction or card-points model.
func TestBotMestreRejectsUnsupportedAuction(t *testing.T) {
	cases := []struct {
		name   string
		hand   []string
		points int
	}{
		{"one king", []string{"KH", "2C", "3C", "4C", "5C", "6C", "2D", "3D", "4D", "5D"}, 4},
		{"ace and jack", []string{"AH", "JH", "2C", "3C", "4C", "5C", "6C", "2D", "3D", "4D"}, 14},
		{"forty plus with two trumps", []string{"AS", "7S", "KH", "QH", "JD", "AC", "2D", "3C", "4H", "5D"}, 41},
		{"seventy plus with ace and king of trumps", []string{"AS", "KS", "7S", "AH", "7H", "AD", "7D", "AC", "7C", "QH"}, 90},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table, err := NewTable(0)
			if err != nil {
				t.Fatal(err)
			}
			table.Trump = Spades
			cards := make([]Card, 0, len(tc.hand))
			plays := make([]any, 0, len(tc.hand))
			points := 0
			for _, token := range tc.hand {
				card, err := ParseCard(token)
				if err != nil {
					t.Fatal(err)
				}
				cards = append(cards, card)
				plays = append(plays, token)
				points += CardPoints(card)
			}
			if points != tc.points {
				t.Fatalf("fixture has %d Sueca honour points, want %d", points, tc.points)
			}
			table.Hands[0] = cards
			view, err := BotView(table, 0, "auction")
			if err != nil {
				t.Fatal(err)
			}
			if move, err := decideMestre(view, cards); err == nil || move != nil {
				t.Fatalf("decideMestre accepted unsupported auction: move=%v err=%v", move, err)
			}
			bot, err := NewBotProvider().NewBot(BotTierMestre, 91)
			if err != nil {
				t.Fatal(err)
			}
			if move, err := bot.Decide(view, map[string]any{"play": plays}); err == nil || move != nil {
				t.Fatalf("provider accepted unsupported auction: move=%v err=%v", move, err)
			}
			// Even a valid playing view cannot turn the provider's legal
			// card menu into a bid. There is no production bid menu to cap.
			view["phase"] = "playing"
			move, err := bot.Decide(view, map[string]any{"play": plays})
			if err != nil || len(move) != 1 || move["play"] == nil {
				t.Fatalf("expected a card-only decision: move=%v err=%v", move, err)
			}
			t.Logf("hand=%v honour_points=%d: auction rejected, playing move=%v", tc.hand, points, move)
		})
	}
}
