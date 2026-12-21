package king

import (
	"reflect"
	"strings"
	"testing"
)

func TestBidPolicyRealCardEstimates(t *testing.T) {
	for _, tc := range []struct {
		name, hand, best string
		trump            Suit
		tricks, nulos    float64
	}{
		{"flat_no_fit", "2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S 4S", "", Clubs, 0, 3.25},
		{"five_hearts_honours", "AH KH QH 2H 3H 2C 3C 4C 2D 3D 4D 2S 3S", "2+", Hearts, 6.25, 3.25},
		{"spade_void_nulos", "2C 3C 4C 5C 6C 2D 3D 4D 5D 2H 3H 4H 5H", "1-", Clubs, 5, 1.25},
		{"all_clubs_cap", "AC KC QC JC 10C 9C 8C 7C 6C 5C 4C 3C 2C", "6+", Clubs, 13, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cards []Card
			for _, token := range strings.Fields(tc.hand) {
				card, err := ParseCard(token)
				if err != nil {
					t.Fatal(err)
				}
				cards = append(cards, card)
			}
			e := EvaluateBids(cards, DefaultBidPolicyWeights())
			if len(cards) != 13 || len(e.Candidates) != 6 || len(e.Rungs) != len(Ladder) {
				t.Fatalf("incomplete evaluation: %+v", e)
			}
			for _, c := range e.Candidates {
				if c.Trump == tc.trump && c.Tricks != tc.tricks || c.Contract == FestaDown && c.Tricks != tc.nulos {
					t.Fatalf("candidate %+v, want trump tricks %g, nulos %g", c, tc.tricks, tc.nulos)
				}
				if c.Take+3*c.OpponentTake != MaoTotal {
					t.Fatalf("pot not conserved: %+v", c)
				}
			}
			if got := bidToken(supportedAuctionBid(auctionHand{Cards: cards})); got != tc.best {
				t.Fatalf("best = %s, want %s", got, tc.best)
			}
		})
	}
}

func TestBidPolicyTributeAndRelativeNet(t *testing.T) {
	var cards []Card
	for _, token := range strings.Fields("AH KH QH 2H 3H 2C 3C 4C 2D 3D 4D 2S 3S") {
		c, _ := ParseCard(token)
		cards = append(cards, c)
	}
	e := EvaluateBids(cards, DefaultBidPolicyWeights())
	for _, r := range e.Rungs {
		c := e.Candidates[r.Candidate]
		if r.Net != c.Take-float64(r.Bid.Points()) || r.Tribute != float64(r.Bid.Points()) || r.OwnerNet != c.OpponentTake+r.Tribute || r.OtherNet != c.OpponentTake {
			t.Fatalf("incorrect tribute accounting: %+v, %+v", r, c)
		}
		if r.Net+r.OwnerNet+2*r.OtherNet != MaoTotal {
			t.Fatalf("net pot not conserved: %+v", r)
		}
		if r.Bid == (Bid{2, Up}) && (!r.Affordable || r.Net != 106.25 || r.Net != r.OwnerNet) {
			t.Fatalf("level with owner must be affordable: %+v", r)
		}
		if r.Bid == (Bid{3, Up}) && (r.Affordable || r.Net != 81.25 || r.Net >= r.OwnerNet) {
			t.Fatalf("positive alone is insufficient: %+v", r)
		}
		if r.Bid.Direction == Down && r.Tribute != float64(75*r.Bid.Tricks) {
			t.Fatalf("nulos tribute: %+v", r)
		}
	}
}

func TestBidPolicyEveryBotBidIsAffordable(t *testing.T) {
	for _, hand := range []string{
		"2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S 4S",
		"AH KH QH 2H 3H 2C 3C 4C 2D 3D 4D 2S 3S",
		"2C 3C 4C 5C 6C 2D 3D 4D 5D 2H 3H 4H 5H",
		"AC KC QC JC 10C 9C 8C 7C 6C 5C 4C 3C 2C",
	} {
		var cards []Card
		for _, token := range strings.Fields(hand) {
			c, _ := ParseCard(token)
			cards = append(cards, c)
		}
		e := EvaluateBids(cards, DefaultBidPolicyWeights())
		for _, tier := range []string{"h0", "h1"} {
			for current := -1; current < len(Ladder); current++ {
				view := map[string]any{"phase": "auction", "you": 1, "hand": interfaceSlice(strings.Fields(hand))}
				if current >= 0 {
					view["auction"] = map[string]any{"current_bid": Ladder[current].String(), "eight_plus_offered": Ladder[current].Direction == Up && Ladder[current].Tricks >= 8}
				}
				var legal []any
				var highest *Bid
				for _, r := range e.Rungs {
					legal = append(legal, r.Bid.String())
					if r.Affordable && (current < 0 || Outranks(r.Bid, Ladder[current])) && (highest == nil || Outranks(r.Bid, *highest)) {
						bid := r.Bid
						highest = &bid
					}
				}
				bot, _ := NewBotProvider().NewBot(tier, 1)
				move, err := bot.Decide(view, map[string]any{"bid": legal, "pass": true})
				if err != nil {
					t.Fatal(err)
				}
				if highest == nil {
					if move["pass"] != true {
						t.Fatalf("%s must pass: %v", tier, move)
					}
					continue
				}
				if move["bid"] != highest.String() {
					t.Fatalf("%s move %v, want highest affordable %s", tier, move, highest)
				}
				for _, r := range e.Rungs {
					if r.Bid == *highest && (!r.Affordable || r.Net <= 0 || r.Net < r.OwnerNet || r.Net < r.OtherNet) {
						t.Fatalf("bid fails its own evaluator: %+v", r)
					}
				}
			}
		}
	}
}

func TestBidPolicyBeneficiadoSevenAndForcedEight(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		for _, tc := range []struct {
			bid    string
			accept bool
		}{{"7+", false}, {"8+", true}, {"9+", true}, {"13+", true}} {
			bot, _ := NewBotProvider().NewBot(tier, 1)
			view := map[string]any{"phase": "auction", "you": 0, "declarer": 0,
				"hand":    interfaceSlice(strings.Fields("2C 3C 4C 5C 6C 2D 3D 4D 5D 2H 3H 4H 5H")),
				"auction": map[string]any{"current_bid": tc.bid, "eight_plus_offered": tc.bid != "7+"}}
			move, err := bot.Decide(view, map[string]any{"bid": []any{tc.bid}, "pass": true})
			if err != nil || tc.accept && move["bid"] != tc.bid || !tc.accept && move["pass"] != true {
				t.Fatalf("%s dono %s: %v, %v", tier, tc.bid, move, err)
			}
		}
	}
}

func TestBidPolicyNulosUsesShortness(t *testing.T) {
	for _, tc := range []struct {
		hand string
		want float64
	}{
		{"2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S 4S", 3.25},
		{"2C 3C 4C 5C 6C 2D 3D 4D 5D 2H 3H 4H 5H", 1.25},
		{"2C 3C 4C 5C 6C 7C 2D 3D 4D 5D 6D 7D 2H", .25},
	} {
		var cards []Card
		for _, token := range strings.Fields(tc.hand) {
			c, _ := ParseCard(token)
			cards = append(cards, c)
		}
		e := EvaluateBids(cards, DefaultBidPolicyWeights())
		c := e.Candidates[5]
		if c.Contract != FestaDown || c.Tricks != tc.want || c.Take != MaoTotal-75*tc.want || e.OwnerTake != c.Take {
			t.Fatalf("nulos %s: %+v, owner %g", tc.hand, c, e.OwnerTake)
		}
	}
}

func TestBidPolicyNoTrumpHonours(t *testing.T) {
	var cards []Card
	for _, token := range strings.Fields("AC KC QC JC AD KD QD AH KH QH AS KS QS") {
		c, _ := ParseCard(token)
		cards = append(cards, c)
	}
	e := EvaluateBids(cards, DefaultBidPolicyWeights())
	c := e.Candidates[4]
	if c.Contract != FestaNoTrump || c.Trump != "" || c.Tricks != 9.25 || c.Take != 231.25 {
		t.Fatalf("no-trump honours: %+v", c)
	}
	for _, r := range e.Rungs {
		if r.Bid.Direction == Up && e.Candidates[r.Candidate].Contract != FestaNoTrump {
			t.Fatalf("balanced honours should choose no trump: %+v", r)
		}
	}
}

func TestBidPolicyWeightsCanBeCalibrated(t *testing.T) {
	var cards []Card
	for _, token := range strings.Fields("AH KH QH 2H 3H 2C 3C 4C 2D 3D 4D 2S 3S") {
		c, _ := ParseCard(token)
		cards = append(cards, c)
	}
	w := DefaultBidPolicyWeights()
	before := EvaluateBids(cards, w)
	w.TrumpBonus += .25
	after := EvaluateBids(cards, w)
	if before.Candidates[2].Tricks+.25 != after.Candidates[2].Tricks || before.Candidates[4] != after.Candidates[4] || after.Weights != w {
		t.Fatalf("weights not exposed or not applied: %+v, %+v", before, after)
	}
}

func TestBidPolicyPureAndOrderIndependent(t *testing.T) {
	var cards []Card
	for _, token := range strings.Fields("AH KH QH 2H 3H 2C 3C 4C 2D 3D 4D 2S 3S") {
		c, _ := ParseCard(token)
		cards = append(cards, c)
	}
	copyOfCards := append([]Card(nil), cards...)
	first := EvaluateBids(cards, DefaultBidPolicyWeights())
	if !reflect.DeepEqual(cards, copyOfCards) {
		t.Fatal("evaluator mutated the hand")
	}
	for i, j := 0, len(cards)-1; i < j; i, j = i+1, j-1 {
		cards[i], cards[j] = cards[j], cards[i]
	}
	if second := EvaluateBids(cards, DefaultBidPolicyWeights()); !reflect.DeepEqual(first, second) {
		t.Fatal("card order changed the evaluation")
	}
}

func TestBidPolicyNoPositiveNetAtTop(t *testing.T) {
	var cards []Card
	for _, token := range strings.Fields("AC KC QC JC 10C 9C 8C 7C 6C 5C 4C 3C 2C") {
		c, _ := ParseCard(token)
		cards = append(cards, c)
	}
	e := EvaluateBids(cards, DefaultBidPolicyWeights())
	top := e.Rungs[len(e.Rungs)-1]
	if top.Bid != MaxBid || top.Net != 0 || top.Affordable {
		t.Fatalf("the entire pot cannot be profitable tribute: %+v", top)
	}
}

func TestBidPolicyAuctionStopsAfterModestBid(t *testing.T) {
	for _, tier := range []string{"h0", "h1"} {
		a := NewAuction(0)
		hands := map[int]string{
			1: "AH KH QH 2H 3H 2C 3C 4C 2D 3D 4D 2S 3S",
			2: "5C 6C 7C 8C 5D 6D 7D 4H 5H 6H 4S 5S 6S",
			3: "9C 10C JC QC 8D 9D 10D 7H 8H 9H 7S 8S 9S",
		}
		passes, bids := 0, 0
		for steps := 0; !a.Closed(); steps++ {
			if steps >= 6 {
				t.Fatal("auction did not terminate")
			}
			seat := a.Current()
			var legal []any
			for _, bid := range Ladder {
				if a.BidAccepted(seat, bid) {
					legal = append(legal, bid.String())
				}
			}
			bot, _ := NewBotProvider().NewBot(tier, 1)
			move, err := bot.Decide(map[string]any{"phase": "auction", "you": seat,
				"hand":    interfaceSlice(strings.Fields(hands[seat])),
				"auction": map[string]any{"current_bid": bidToken(a.Best)}},
				map[string]any{"bid": legal, "pass": true})
			if err != nil {
				t.Fatal(err)
			}
			if token, ok := move["bid"].(string); ok {
				bid, _ := ParseBid(token)
				if err := a.Place(seat, bid); err != nil {
					t.Fatal(err)
				}
				bids++
			} else {
				if move["pass"] != true {
					t.Fatalf("not a bid or pass: %v", move)
				}
				if err := a.PassBid(seat); err != nil {
					t.Fatal(err)
				}
				passes++
			}
		}
		if bidToken(a.Best) != "2+" || passes != 2 || bids != 1 || a.EightPlusOffered {
			t.Fatalf("%s auction: bid %s, bids %d, passes %d", tier, bidToken(a.Best), bids, passes)
		}
	}
}
