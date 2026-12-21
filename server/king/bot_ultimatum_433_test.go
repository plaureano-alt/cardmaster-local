package king

import "testing"

func TestBotsEightOrNulos433(t *testing.T) {
	low := gptkHand("2C 3C 4C 5C 2D 3D 4D 5D 2H 3H 4H 2S 3S")
	high := gptkHand("2C 3C 4C 5C 6C 7C 8C 9C 10C JC QC KC AC")
	for _, tier := range []string{"h0", "h1", "bot_gptk", "bot_astra"} {
		t.Run(tier, func(t *testing.T) {
			bot, err := NewBotProvider().NewBot(tier, 433)
			if err != nil {
				t.Fatal(err)
			}
			view := gptkAuctionView(0, low, "4+", 1, 0, false)
			legal := map[string]any{"pass": false, "bid": []any{"4+"}, "play": []any{}, "auction_decision": []any{"accept", "curto", "eight_or_nulos"}}
			move, err := bot.Decide(view, legal)
			if err != nil || move["auction_decision"] != "eight_or_nulos" {
				t.Fatalf("low owner: %v %v", move, err)
			}
			for _, tc := range []struct {
				hand []Card
				pass bool
			}{{low, true}, {high, false}} {
				view = gptkAuctionView(1, tc.hand, "4+", 1, -1, false)
				a := view["auction"].(map[string]any)
				a["active_bidders"], a["after_curto"], a["eight_or_nulos_pending"] = []any{1}, true, true
				view["bid_evaluation"] = EvaluateBids(tc.hand, DefaultBidPolicyWeights())
				legal = map[string]any{"pass": true, "bid": []any{"8+", "9+", "10+", "11+", "12+", "13+"}, "play": []any{}}
				move, err = bot.Decide(view, legal)
				if err != nil {
					t.Fatal(err)
				}
				if tc.pass {
					if move["pass"] != true {
						t.Fatalf("low bidder: %v", move)
					}
				} else {
					code, _ := move["bid"].(string)
					bid, err := ParseBid(code)
					if err != nil || bid.Direction != Up || bid.Tricks < 8 {
						t.Fatalf("strong bidder: %v", move)
					}
				}
			}
		})
	}
}
