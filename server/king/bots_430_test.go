package king

import (
	"math/rand"
	"testing"
)

// auction430Hands completes a full deterministic deal without hidden fixtures.
func auction430Hands(own []Card) [][]Card {
	hands := make([][]Card, NSeats)
	hands[0] = append([]Card(nil), own...)
	for _, c := range astraDeck {
		if containsCard(own, c) {
			continue
		}
		for seat := 1; seat < NSeats; seat++ {
			if len(hands[seat]) < 13 {
				hands[seat] = append(hands[seat], c)
				break
			}
		}
	}
	return hands
}

func TestPolicy430SingletonAceLeads(t *testing.T) {
	cards := gptkHand("AC 2D 3D 4D 5D 6D 7D 8D 9D 10D JD QD KD")
	for _, contract := range []Contract{NoTricks, FestaDown, LastTwoTricks} {
		for _, policy := range []string{PolicySafeLead, PolicyDangerAvoider} {
			view := map[string]any{"contract": string(contract), "tricks_won": map[string]any{"0": 11}}
			got, err := DecidePlayPolicyCard(policy, view, cards)
			if err != nil || got != (Card{Rank: Two, Suit: Diamonds}) {
				t.Errorf("%s %s: %s %v", policy, contract, got, err)
			}
		}
	}
}

func TestPolicy430CardPenaltySafeLeads(t *testing.T) {
	for _, contract := range []Contract{NoHearts, NoKingOfHearts, NoQueens, NoKingsJacks} {
		for _, policy := range []string{PolicySafeLead, PolicyDangerAvoider} {
			view := map[string]any{"contract": string(contract)}
			got, err := DecidePlayPolicyCard(policy, view, gptkHand("2H 4C 9D AS 3S"))
			want := Card{Rank: Two, Suit: Hearts}
			if heartsLeadBlocked(contract) {
				want = Card{Rank: Four, Suit: Clubs}
			}
			if err != nil || got != want {
				t.Errorf("%s %s: %s %v; want safe short-suit exit %s", policy, contract, got, err, want)
			}
		}
	}
}

func TestPolicy430PositiveAndForcedWinners(t *testing.T) {
	for _, contract := range []Contract{FestaUp, FestaNoTrump} {
		ctx := policyPlayContext{contract: contract, currentTrick: []policyTrickPlay{{Card: Card{Rank: King, Suit: Clubs}}}}
		if got := dangerAvoiderChoice(ctx, gptkHand("2C AC")); got.Rank != Ace {
			t.Errorf("%s ducked: %s", contract, got)
		}
		ctx.currentTrick = nil
		if got := dangerAvoiderChoice(ctx, gptkHand("2C AC")); got.Rank != Ace {
			t.Errorf("%s low lead: %s", contract, got)
		}
	}
	for _, contract := range []Contract{NoKingOfHearts, NoQueens, NoTricks, FestaDown} {
		ctx := policyPlayContext{contract: contract, currentTrick: []policyTrickPlay{{Card: Card{Rank: Two, Suit: Clubs}}, {Card: Card{Rank: Three, Suit: Clubs}}, {Card: Card{Rank: Four, Suit: Clubs}}}}
		if got := dangerAvoiderChoice(ctx, gptkHand("5C AC")); got.Rank != Ace {
			t.Errorf("%s wasted a low winner: %s", contract, got)
		}
		if contract == NoQueens {
			if got := dangerAvoiderChoice(ctx, gptkHand("5C QC")); got.Rank != Five {
				t.Errorf("added a queen penalty: %s", got)
			}
		}
	}
}

func TestPolicy430AceHeartsDanger(t *testing.T) {
	view := map[string]any{"you": 0, "contract": string(NoKingOfHearts), "hand": []any{"AH", "AS"}, "history": []any{}, "trick": map[string]any{"lead": 1, "plays": []any{map[string]any{"card": "2C"}}}}
	cards := gptkHand("AH AS")
	ctx := parsePolicyContext(view)
	if got := dangerAvoiderChoice(ctx, cards); got.Suit != Hearts {
		t.Fatalf("did not shed AH: %s", got)
	}
	view["hand"] = []any{"AH", "AS", "KH"}
	if got := dangerScore(parsePolicyContext(view), cards[0], false); got != 0 {
		t.Fatalf("own KH still makes AH dangerous: %d", got)
	}
	view["hand"] = []any{"AH", "AS"}
	view["history"] = []any{map[string]any{"lead": 0, "plays": []any{map[string]any{"card": "2D"}, map[string]any{"card": "3D"}, map[string]any{"card": "KH"}, map[string]any{"card": "4D"}}}}
	if got := dangerScore(parsePolicyContext(view), cards[0], false); got != 0 {
		t.Fatalf("captured KH still makes AH dangerous: %d", got)
	}
}

func TestAstra430UpLadder(t *testing.T) {
	for n := 1; n <= 13; n++ {
		bid := Bid{n, Up}
		offer := astraSale(bid, 1, bid.String())
		if !offer.up || offer.award.Bid.Points() != 25*n {
			t.Fatalf("%s misclassified: %+v", bid, offer)
		}
		// No special 8+ rung is needed to select a positive declaration.
		e := BidEvaluation{Candidates: []ContractEstimate{{Contract: FestaNoTrump}}, Rungs: []RungEstimate{{Bid: bid, Candidate: 0}}}
		contract, trump, err := astraUpContract(e)
		if err != nil || contract != FestaNoTrump || trump != nil {
			t.Fatalf("%s declaration: %s %v %v", bid, contract, trump, err)
		}
	}
	if astraSale(Bid{2, Down}, 1, "2-").up {
		t.Fatal("down classified as up")
	}
}

func TestAstra430PositiveStyles(t *testing.T) {
	for _, contract := range []Contract{FestaUp, FestaNoTrump} {
		for _, style := range []int{astraSafe, astraDanger} {
			table := &Table{Contract: contract, Hands: [][]Card{gptkHand("2C AC"), nil, nil, nil}, Plays: gptkHand("KC")}
			if got := astraChoice(table, 0, table.Hands[0], style); got != (Card{Rank: Ace, Suit: Clubs}) {
				t.Errorf("%s style %d ducked: %s", contract, style, got)
			}
		}
	}
}

// TestPolicy430PositiveTrumpWinners exercises the shared positive continuation
// with real trump context: a rollout must beat a ruff, not duck or cash an ace
// of the led suit that can no longer win.
func TestPolicy430PositiveTrumpWinners(t *testing.T) {
	trump := Spades
	for _, tc := range []struct {
		name, hand, plays, want string
	}{
		{"ruff with the lowest winner", "2D 2S AS", "AC", "2S"},
		{"overruff rather than discard", "2D 2S AS", "AC KS", "AS"},
		{"do not play an off-suit ace over a ruff", "AD 2S AS", "KC KS", "AS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cards, plays := gptkHand(tc.hand), gptkHand(tc.plays)
			ctx := policyPlayContext{contract: FestaUp, trump: &trump}
			for _, c := range plays {
				ctx.currentTrick = append(ctx.currentTrick, policyTrickPlay{Card: c})
			}
			want := gptkHand(tc.want)[0]
			if got := dangerAvoiderChoice(ctx, cards); got != want {
				t.Errorf("h1: got %s, want %s", got, want)
			}
			for _, style := range []int{astraSafe, astraDanger} {
				table := &Table{Contract: FestaUp, Trump: &trump, Hands: [][]Card{cards, nil, nil, nil}, Plays: plays}
				got := astraChoice(table, 0, cards, style)
				trick := append(append([]Card(nil), plays...), got)
				if !containsCard(cards, got) || TrickWinner(trick, &trump) != len(plays) {
					t.Errorf("astra style %d ducked a winning trump: %s", style, got)
				}
			}
		})
	}
}

func TestAstra430NulosRanksAndHonours(t *testing.T) {
	hands := []string{
		"2C 3C 4C 5C 2D 3D 4D 5D 2H 3H 4H 2S 3S",
		"7C 8C 9C 10C 7D 8D 9D 10D 7H 8H 9H 7S 8S",
		"AC KC QC JC AD KD QD JD AH KH QH AS KS",
	}
	last := 326.0
	for _, hand := range hands {
		e := astraOwnerEvaluation(gptkHand(hand))
		if e.OwnerTake >= last {
			t.Fatalf("ranks do not reduce nulos value: %v >= %v", e.OwnerTake, last)
		}
		last = e.OwnerTake
	}
	// A void used to cancel all AKQ risk in the equal-share model.
	e := astraOwnerEvaluation(gptkHand("AC KC QC 2C 3C 4C 2D 3D 4D 5D 6D 7D 8D"))
	if e.OwnerTake > MaoTotal-75*2.25 {
		t.Fatalf("AKQ got a free pass: %+v", e)
	}
	legal := map[string]any{"auction_decision": []any{"accept", "curto"}}
	auction := map[string]any{"current_bid": "7+", "active_bidders": []any{1}, "eight_plus_offered": false}
	move, err := beneficiadoAuctionDecision(auction, legal, astraOwnerEvaluation(gptkHand(hands[1])))
	if err != nil || move["auction_decision"] != "accept" {
		t.Fatalf("spot hand at 225: %v %v", move, err)
	}
	move, err = beneficiadoAuctionDecision(auction, legal, astraOwnerEvaluation(gptkHand(hands[0])))
	if err != nil || move["auction_decision"] != "curto" {
		t.Fatalf("low hand at 225: %v %v", move, err)
	}
}

// TestAstra430NulosSpotAndHonourWeights keeps suit shape fixed so that each
// 6..10 liability and the full AKQ weights are tested independently of voids.
func TestAstra430NulosSpotAndHonourWeights(t *testing.T) {
	low := gptkHand("2C 3C 4C 5C 2D 3D 4D 5D 2H 3H 4H 2S 3S")
	previous := astraOwnerEvaluation(low).OwnerTake
	for _, rank := range []Rank{Six, Seven, Eight, Nine, Ten} {
		hand := append([]Card(nil), low...)
		hand[3].Rank = rank
		got := astraOwnerEvaluation(hand).OwnerTake
		if got >= previous {
			t.Errorf("%sC nulos value %v, want less than %v", rank, got, previous)
		}
		previous = got
	}
	weights := DefaultBidPolicyWeights()
	for _, tc := range []struct {
		rank   Rank
		weight float64
	}{{Ace, weights.Ace}, {King, weights.King}, {Queen, weights.Queen}} {
		t.Run(string(tc.rank), func(t *testing.T) {
			hand := append([]Card(nil), low...)
			hand[3].Rank = tc.rank
			got := astraOwnerEvaluation(hand).OwnerTake
			want := float64(MaoTotal) - 75*tc.weight
			if got != want {
				t.Errorf("%sC nulos value %v, want full honour liability %v", tc.rank, got, want)
			}
		})
	}
}

func TestGPTK430OwnerAfterCurtoPass(t *testing.T) {
	hand := gptkHand("2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S 4S")
	view := gptkAuctionView(0, hand, "1+", 1, 0, false)
	auction := view["auction"].(map[string]any)
	auction["active_bidders"], auction["after_curto"] = []any{}, true
	auction["current_bidder"] = 1
	legal := map[string]any{"auction_decision": []any{"frustrado", "cartear", "nulos"}}
	move, err := gptkDecide(t, 430, view, legal)
	if err != nil || move["auction_decision"] != "nulos" {
		t.Fatalf("retake after bidder passed: %v %v", move, err)
	}
	auction["current_bid"], auction["current_bidder"], auction["after_curto"] = nil, nil, false
	move, err = gptkDecide(t, 430, view, legal)
	if err != nil || move["auction_decision"] != "nulos" {
		t.Fatalf("all pass with no bid: %v %v", move, err)
	}
}

func TestGPTK430OwnerCurto(t *testing.T) {
	for _, hand := range []string{
		"AC KC QC JC 10C 9C AD KD QD AH KH AS KS",
		"2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S 4S",
	} {
		legal := map[string]any{"auction_decision": []any{"accept", "curto"}}
		move, err := gptkDecide(t, 3, gptkAuctionView(0, gptkHand(hand), "1+", 1, 0, false), legal)
		if err != nil || move["auction_decision"] != "curto" {
			t.Fatalf("cheap sale of %s: %v, %v", hand, move, err)
		}
	}
}

func TestGPTK430OwnerAlternatives(t *testing.T) {
	low := gptkHand("2C 3C 4C 5C 2D 3D 4D 2H 3H 4H 2S 3S 4S")
	hands := auction430Hands(low)
	ctx := botGPTAuctionContext{you: 0, dono: 0, hand: low}
	value := func(kind botGPTVoiceKind) float64 {
		t.Helper()
		v, err := botGPTVoiceValue(ctx, botGPTVoice{kind: kind}, hands, rand.New(rand.NewSource(430)))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := value(voiceFrustrado); got != 100 {
		t.Fatalf("4-3-3-3 = %v", got)
	}
	if got := value(voiceNulos); got <= 100 {
		t.Fatalf("low nulos = %v", got)
	}
	if got := value(voiceCurto); got != value(voiceNulos) {
		t.Fatalf("curto = %v, want nulos", got)
	}
	if got := value(voicePass); got != value(voiceNulos) {
		t.Fatalf("all pass = %v, want nulos", got)
	}
	ctx.eightPlus = true
	if got := value(voiceCurto); got < 100 || got == value(voiceNulos) {
		t.Fatalf("8+ outside option = %v", got)
	}
	ctx.you = 1
	if got := value(voiceFrustrado); got != 75 {
		t.Fatalf("opponent frustrado = %v", got)
	}
}

func TestGPTK430NoTrumpDeclarationInAuction(t *testing.T) {
	hand := gptkHand("AC KC QC AD KD QD AH KH QH AS KS QS JS")
	menu := []map[string]any{{"trump": "C"}, {"trump": "D"}, {"trump": "H"}, {"trump": "S"}, {"trump": nil, "first_leader": "self"}, {"trump": nil, "first_leader": "left"}}
	got := botGPTDeclarationChoice(hand, menu)
	if got["trump"] != nil || got["first_leader"] != "self" {
		t.Fatalf("declaration = %v", got)
	}
	v, err := botGPTVoiceValue(botGPTAuctionContext{you: 0, dono: 0}, botGPTVoice{kind: voiceRefuse}, auction430Hands(hand), rand.New(rand.NewSource(430)))
	if err != nil || v != 325 {
		t.Fatalf("cashing no trump = %v, %v", v, err)
	}
}

func TestGPTK430ParsedKingConstraintsReachSampler(t *testing.T) {
	kh := Card{Rank: King, Suit: Hearts}
	for _, history := range []bool{false, true} {
		view := map[string]any{"you": 0, "contract": string(NoKingOfHearts), "history": []any{}}
		hand := gptkHand("4C 5C 6C 7C 8C 9C 10C JC QC KC AC 2D 4D")
		view["trick"] = map[string]any{"lead": 1, "plays": []any{map[string]any{"card": "2C"}, map[string]any{"card": "3D"}}}
		if history {
			hand = gptkHand("6C 7C 8C 9C 10C JC QC KC AC 2D 4D 5D")
			view["trick"] = nil
			view["history"] = []any{map[string]any{"lead": 1, "plays": []any{"2C", "3D", "4C", "5C"}}}
		}
		raw := make([]any, 0, len(hand))
		for _, c := range hand {
			raw = append(raw, c.String())
		}
		view["hand"] = raw
		s, err := parseBotGPTState(view)
		if err != nil {
			t.Fatal(err)
		}
		if s.forbidden[2]&astraBit(kh) == 0 {
			t.Fatalf("history=%v did not exclude KH", history)
		}
		for seed := int64(0); seed < 16; seed++ {
			hands, ok := sampleBotGPTHands(s, rand.New(rand.NewSource(seed)))
			if !ok {
				t.Fatalf("history=%v seed=%d: feasible deal rejected", history, seed)
			}
			if containsCard(hands[2], kh) {
				t.Fatalf("history=%v sampled impossible KH", history)
			}
		}
	}
}

func TestGPTK430LegalMovesWitnesses(t *testing.T) {
	for _, contract := range []Contract{NoHearts, NoKingOfHearts} {
		v := map[string]any{"you": 0, "hand": []any{"2C"}, "contract": string(contract), "history": []any{}, "trick": map[string]any{"lead": 1, "plays": []any{map[string]any{"card": "2H"}}}}
		s, err := parseBotGPTState(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, suit := range []Suit{Clubs, Diamonds, Spades} {
			if !s.voids[1][suitIndex(suit)] {
				t.Errorf("%s: heart leader not void in %s", contract, suit)
			}
		}
	}
	kh := Card{Rank: King, Suit: Hearts}
	for _, tc := range []struct {
		led, played string
		forbidden   bool
	}{{"2H", "AH", false}, {"2C", "3D", true}} {
		s := botGPTState{contract: NoKingOfHearts}
		led, _ := ParseCard(tc.led)
		played, _ := ParseCard(tc.played)
		if err := s.observeLegalPlay(1, 1, led.Suit, played); err != nil {
			t.Fatal(err)
		}
		if got := s.forbidden[1]&astraBit(kh) != 0; got != tc.forbidden {
			t.Fatalf("%+v forbidden KH = %v", tc, got)
		}
		assigned, filled, visited := make([]Card, 1), make([]bool, 1), make([]bool, 1)
		if got := matchBotGPTCard(kh, []int{1}, assigned, filled, visited, s.voids, s.forbidden, rand.New(rand.NewSource(1))); got == tc.forbidden {
			t.Fatalf("%+v sampled KH = %v", tc, got)
		}
		if err := s.observeLegalPlay(1, 1, Hearts, kh); (err != nil) != tc.forbidden {
			t.Fatalf("%+v later KH: %v", tc, err)
		}
	}
}
