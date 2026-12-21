package sueca

import (
	"math/rand"
	"testing"
)

// Gitea #429: strategy tests for the four Sueca bots. Every view is built from
// public information only (own hand, history, trick, trump).

func playsView(lead int, cards ...string) map[string]any {
	plays := make([]any, len(cards))
	for i, card := range cards {
		// Anti-clockwise: the next seat is rightOf(previous).
		seat := lead
		for j := 0; j < i; j++ {
			seat = rightOf(seat)
		}
		plays[i] = map[string]any{"seat": seat, "card": card}
	}
	return map[string]any{"lead": lead, "plays": plays}
}

func strs(cards ...string) []any {
	out := make([]any, len(cards))
	for i, c := range cards {
		out[i] = c
	}
	return out
}

func decide(t *testing.T, tier string, view map[string]any, legal ...string) string {
	t.Helper()
	bot, err := NewBotProvider().NewBot(tier, 7)
	if err != nil {
		t.Fatal(err)
	}
	move, err := bot.Decide(view, map[string]any{"play": strs(legal...)})
	if err != nil {
		t.Fatal(err)
	}
	return move["play"].(string)
}

// Play order is anti-clockwise: lead 0 -> 3 -> 2 (us) -> 1, so seat 1 is the
// only opponent still to act and seat 3 has already played.
func TestMestreChecksFourthSeatVoidNotSecondSeat(t *testing.T) {
	mk := func(history []any) map[string]any {
		return map[string]any{
			"phase": "playing", "you": 2, "trump": "S",
			"hand": strs("7C", "2C"), "history": history,
			"trick": playsView(0, "AC", "5C"),
		}
	}
	// Seat 1 (4th seat) showed out of clubs earlier: it will ruff, so do not smear.
	seat1Void := []any{mestreTestTrick(3, 0, "3C", "4C", "2D", "6C")}
	if got := decide(t, BotTierMestre, mk(seat1Void), "7C", "2C"); got != "2C" {
		t.Fatalf("smeared %s into a known-void 4th seat", got)
	}
	// Seat 3 (2nd seat, already played) was void: irrelevant now, smear the 7C.
	seat3Void := []any{mestreTestTrick(0, 0, "4C", "3C", "6C", "2D")}
	if got := decide(t, BotTierMestre, mk(seat3Void), "7C", "2C"); got != "7C" {
		t.Fatalf("2nd-seat void wrongly blocked the smear: got %s", got)
	}
	// No evidence: smear.
	if got := decide(t, BotTierMestre, mk([]any{}), "7C", "2C"); got != "7C" {
		t.Fatalf("no void evidence: want 7C, got %s", got)
	}
}

func TestMestreDoesNotOvertakePartnersAceWithTrumpAce(t *testing.T) {
	view := map[string]any{
		"phase": "playing", "you": 2, "trump": "S",
		"hand":    strs("AS", "2S"),
		"history": []any{},
		"trick":   playsView(0, "AC", "3C"),
	}
	if got := decide(t, BotTierMestre, view, "AS", "2S"); got != "2S" {
		t.Fatalf("overtook partner's AC with %s", got)
	}
}

func TestMestreDeadSuitIncludesExhaustion(t *testing.T) {
	m := mestreMemory{you: 0, trump: Spades, spent: map[Card]bool{}}
	for _, rank := range rankOrder[:9] {
		m.spent[Card{Rank: rank, Suit: Clubs}] = true
	}
	m.hand = []Card{{Rank: Ace, Suit: Clubs}}
	if !m.dead(Clubs) {
		t.Fatal("suit with every card spent or in hand must be dead")
	}
	if m.dead(Diamonds) {
		t.Fatal("untouched suit is live")
	}
}

func TestMestreDoesNotLeadTrumpMasterByDefault(t *testing.T) {
	view := map[string]any{
		"phase": "playing", "you": 0, "trump": "S",
		"hand":    strs("AS", "3C", "4D"),
		"history": []any{},
	}
	got := decide(t, BotTierMestre, view, "AS", "3C", "4D")
	if got == "AS" {
		t.Fatalf("burned the trump ace on lead with one trump vs 9 out")
	}
}

func TestCaptureMaxKeepsHighCardsAndPartnerTricks(t *testing.T) {
	// Both trumps win over AC: take with the 2, never the AS.
	view := map[string]any{"you": 1, "trump": "S", "trick": playsView(0, "AC", "2C")}
	if got := decide(t, BotTierCaptureMax, view, "2S", "AS"); got != "2S" {
		t.Fatalf("burned %s over 2S", got)
	}
	// Partner (seat 3 for you=1) winning: never ruff.
	view = map[string]any{"you": 1, "trump": "S", "trick": playsView(0, "2C", "AC")}
	// seat 0 led, seat 3 played AC: partner of seat 1 is 3.
	if got := decide(t, BotTierCaptureMax, view, "2S", "2D"); got != "2D" {
		t.Fatalf("ruffed partner's winner with %s", got)
	}
	// Do not lead the trump 2.
	view = map[string]any{"you": 0, "trump": "S"}
	if got := decide(t, BotTierCaptureMax, view, "2S", "4C", "5D"); got == "2S" {
		t.Fatalf("led the trump 2")
	}
}

func TestBotGPTHandRisksMatchSettleHand(t *testing.T) {
	cases := []struct {
		pts, tw [2]int
		want    [2]int
	}{
		{[2]int{60, 60}, [2]int{5, 5}, [2]int{0, 0}},
		{[2]int{61, 59}, [2]int{5, 5}, [2]int{1, 0}},
		{[2]int{91, 29}, [2]int{8, 2}, [2]int{2, 0}},
		{[2]int{29, 91}, [2]int{4, 6}, [2]int{0, 2}},
		{[2]int{120, 0}, [2]int{10, 0}, [2]int{4, 0}},
		{[2]int{50, 70}, [2]int{0, 10}, [2]int{0, 4}},
	}
	for _, tc := range cases {
		if got := botGPTHandRisks(tc.pts, tc.tw); got != tc.want {
			t.Fatalf("%v %v: got %v want %v", tc.pts, tc.tw, got, tc.want)
		}
	}
}

func TestBotGPTPolicyDoesNotSmearTrumpOrLeadUnprotectedSeven(t *testing.T) {
	table := &Table{Trump: Spades, Leader: 0, Turn: 2}
	table.Hands[2] = []Card{{Ace, Spades}, {Two, Spades}, {Two, Diamonds}}
	table.Current = []Play{{0, Card{Ace, Clubs}}, {3, Card{Three, Clubs}}}
	ctx := newBotGPTPolicyCtx(table, 2)
	rng := rand.New(rand.NewSource(1))
	as := botGPTPolicyScore(table, ctx, 2, Card{Ace, Spades}, rng)
	two := botGPTPolicyScore(table, ctx, 2, Card{Two, Diamonds}, rng)
	if as >= two {
		t.Fatalf("smeared AS on partner: AS %.1f >= 2D %.1f", as, two)
	}
	lead := &Table{Trump: Spades, Leader: 2, Turn: 2}
	lead.Hands[2] = []Card{{Seven, Clubs}, {Two, Clubs}}
	ctx = newBotGPTPolicyCtx(lead, 2)
	seven := botGPTPolicyScore(lead, ctx, 2, Card{Seven, Clubs}, rng)
	deuce := botGPTPolicyScore(lead, ctx, 2, Card{Two, Clubs}, rng)
	if seven >= deuce {
		t.Fatalf("led 7C into the unseen AC: %.1f >= %.1f", seven, deuce)
	}
}

func samplerState(unknown []Card) botGPTState {
	state := botGPTState{you: 0, trump: Spades, seen: map[Card]bool{}}
	for _, c := range FullDeck() {
		state.seen[c] = true
	}
	for _, c := range unknown {
		delete(state.seen, c)
	}
	state.hand = []Card{{Ace, Clubs}}
	state.left = [Seats]int{1, 1, 1, 1}
	return state
}

func TestBotGPTSamplerIsUniformAndHonoursPublicEvidence(t *testing.T) {
	unknown := []Card{{Two, Spades}, {Three, Diamonds}, {Three, Hearts}}
	// Unconstrained apart from the dealer: all 2 deals of the rest are equally likely.
	state := samplerState(unknown)
	state.hasTurned, state.turnedCard, state.dealer = true, Card{Two, Spades}, 2
	rng := rand.New(rand.NewSource(3))
	counts := map[Card]int{}
	const n = 4000
	for i := 0; i < n; i++ {
		hands, ok := sampleBotGPTHands(state, rng)
		if !ok {
			t.Fatal("feasible state rejected")
		}
		if hands[2][0] != (Card{Two, Spades}) {
			t.Fatalf("dealer must hold the turned card, got %v", hands[2])
		}
		counts[hands[1][0]]++
	}
	if d := counts[Card{Three, Diamonds}]; d < n*45/100 || d > n*55/100 {
		t.Fatalf("not uniform: seat 1 got 3D %d/%d times", d, n)
	}
	// A show-out void pins the deal.
	state.voids[1][suitIndex(Diamonds)] = true
	for i := 0; i < 200; i++ {
		hands, ok := sampleBotGPTHands(state, rng)
		if !ok || hands[1][0] != (Card{Three, Hearts}) || hands[3][0] != (Card{Three, Diamonds}) {
			t.Fatalf("void not honoured: %v %v", hands, ok)
		}
	}
	// Infeasible evidence is rejected, not forced.
	state.voids[3][suitIndex(Diamonds)] = true
	if _, ok := sampleBotGPTHands(state, rng); ok {
		t.Fatal("infeasible state accepted")
	}
}

func TestBotGPTViewTrumpCardIsPublicAndParsed(t *testing.T) {
	table, _ := NewTable(1)
	if err := table.StartHand(ShuffledDeck(rand.New(rand.NewSource(5)))); err != nil {
		t.Fatal(err)
	}
	view, err := BotView(table, table.Turn, "playing")
	if err != nil {
		t.Fatal(err)
	}
	state, err := parseBotGPTState(view)
	if err != nil {
		t.Fatal(err)
	}
	if !state.hasTurned || state.turnedCard != table.TrumpCard || state.dealer != 1 {
		t.Fatalf("trump_card not parsed: %+v", state)
	}
}

func TestBotGPTRolloutUsesRiskScale(t *testing.T) {
	// All 10 tricks to our team scores a capote (4 risks), far above any point margin.
	if got := botGPTHandRisks([2]int{120, 0}, [2]int{10, 0}); got[0] != 4 {
		t.Fatalf("capote risks = %v", got)
	}
}
