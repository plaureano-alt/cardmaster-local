package sueca

import (
	"math/rand"
	"strings"
	"testing"
)

func gptsCard(t *testing.T, token string) Card {
	t.Helper()
	card, err := ParseCard(token)
	if err != nil {
		t.Fatal(err)
	}
	return card
}

func gptsPlays(t *testing.T, lead int, cards ...string) []Play {
	t.Helper()
	plays := make([]Play, 0, len(cards))
	for _, card := range cards {
		plays = append(plays, Play{Seat: lead, Card: gptsCard(t, card)})
		lead = rightOf(lead)
	}
	return plays
}

func gptsTrickView(lead, winner int, cards ...string) map[string]any {
	trick := playsView(lead, cards...)
	trick["winner"] = winner
	return trick
}

func TestBotGPTPolicyFourthSeatRuffAndSafeMirrors(t *testing.T) {
	seven, two := gptsCard(t, "7C"), gptsCard(t, "2C")
	base := func() *Table {
		table := &Table{Trump: Spades, Dealer: 1, TrumpCard: gptsCard(t, "AS"), Turn: 2, Leader: 0}
		table.Tricks = []Trick{{Lead: 0, Winner: 0, Plays: gptsPlays(t, 0, "KC", "3C", "4C", "2D")}}
		table.Current = gptsPlays(t, 0, "AC", "5C")
		table.Hands[2] = []Card{seven, two}
		return table
	}
	cases := []struct {
		name  string
		setup func(*Table)
		seat  int
		want  Card
	}{
		{"void dealer with exposed trump", func(*Table) {}, 2, two},
		{"void with unseen trump", func(table *Table) { table.TrumpCard = Card{} }, 2, two},
		{"unseen higher card in led suit", func(table *Table) {
			table.Tricks[0].Plays = gptsPlays(t, 0, "KC", "3C", "4C", "JC")
			table.Current = gptsPlays(t, 0, "QC", "5C")
		}, 2, two},
		{"void opponent already played", func(table *Table) {
			table.Tricks[0].Plays = gptsPlays(t, 0, "KC", "2D", "4C", "3C")
			table.Current = gptsPlays(t, 0, "AC", "3D")
		}, 2, seven},
		{"fourth in hand", func(table *Table) {
			table.Tricks[0].Plays = gptsPlays(t, 0, "KC", "3C", "4C", "JC")
			table.Current = gptsPlays(t, 0, "5C", "AC", "6C")
			table.Hands[1] = []Card{seven, two, gptsCard(t, "AS")}
			table.Turn = 1
		}, 1, seven},
		{"master trump", func(table *Table) {
			table.Dealer = 0
			table.Current = gptsPlays(t, 0, "AS", "2S")
		}, 2, seven},
		{"higher exposed trump held by partner who already played", func(table *Table) {
			table.Dealer = 0
			table.Current = gptsPlays(t, 0, "7S", "2S")
		}, 2, seven},
		{"higher exposed trump held by opponent still to play", func(table *Table) {
			table.Current = gptsPlays(t, 0, "7S", "2S")
		}, 2, two},
		{"all trumps exhausted", func(table *Table) {
			table.Dealer = 0
			table.Tricks = append(table.Tricks, Trick{Lead: 0, Winner: 0, Plays: gptsPlays(t, 0, "AS", "2S", "3S", "4S")})
			for _, rank := range rankOrder {
				card := Card{Rank: rank, Suit: Spades}
				if card != gptsCard(t, "AS") && card != gptsCard(t, "2S") && card != gptsCard(t, "3S") && card != gptsCard(t, "4S") {
					table.Hands[2] = append(table.Hands[2], card)
				}
			}
		}, 2, seven},
		{"all trumps publicly played", func(table *Table) {
			table.Dealer = 0
			table.Tricks = append(table.Tricks,
				Trick{Lead: 0, Winner: 0, Plays: gptsPlays(t, 0, "AS", "2S", "3S", "4S")},
				Trick{Lead: 0, Winner: 0, Plays: gptsPlays(t, 0, "7S", "KS", "QS", "JS")},
				Trick{Lead: 0, Winner: 0, Plays: gptsPlays(t, 0, "6S", "5S", "2H", "3H")},
			)
			table.Hands[2] = append(table.Hands[2], gptsCard(t, "4D"), gptsCard(t, "5D"), gptsCard(t, "6H"), gptsCard(t, "4H"))
		}, 2, seven},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table := base()
			tc.setup(table)
			got := chooseBotGPTPolicyCard(table, tc.seat, []Card{seven, two}, rand.New(rand.NewSource(1)))
			if got != tc.want {
				t.Fatalf("policy chose %s, want %s", got, tc.want)
			}
		})
	}
}

func TestBotGPTValidRuffPrefixUsesOnlyPublicEvidence(t *testing.T) {
	view := map[string]any{
		"you": 2, "dealer": 1, "trump": "S", "trump_card": "AS",
		"hand":    strs("7C", "2C", "2H", "3H", "4H", "5H", "6H", "2S", "3S"),
		"history": []any{gptsTrickView(0, 0, "KC", "3C", "4C", "2D")},
		"trick":   playsView(0, "AC", "5C"),
	}
	state, err := parseBotGPTState(view)
	if err != nil {
		t.Fatal(err)
	}
	hands, ok := sampleBotGPTHands(state, rand.New(rand.NewSource(4)))
	if !ok {
		t.Fatal("valid prefix could not be sampled")
	}
	table := &Table{Trump: state.trump, Dealer: state.dealer, TrumpCard: state.turnedCard, Hands: hands, Tricks: state.history, Current: state.table}
	seven, two := gptsCard(t, "7C"), gptsCard(t, "2C")
	for _, privateTrump := range []Card{gptsCard(t, "AS"), gptsCard(t, "2H")} {
		// Policy must not inspect the sampled fourth seat's private cards.
		table.Hands[1] = []Card{privateTrump}
		if got := chooseBotGPTPolicyCard(table, 2, []Card{seven, two}, rand.New(rand.NewSource(1))); got != two {
			t.Fatalf("policy fed %s despite public ruff threat", got)
		}
	}
}

// The exposed ace belongs to a seat that has already played, so the fourth
// seat cannot ruff. Without propagating that pin the rollout incorrectly ducks.
func TestBotGPTRolloutPropagatesTurnedCard(t *testing.T) {
	view := map[string]any{
		"you": 3, "dealer": 3, "trump": "S", "trump_card": "AS",
		"hand": strs("5C", "AS"), "trick": playsView(0, "AC"),
		"history": []any{
			gptsTrickView(0, 0, "KC", "3C", "4C", "2D"),
			gptsTrickView(0, 0, "KS", "QS", "JS", "2S"),
			gptsTrickView(0, 2, "4S", "5S", "6S", "3S"),
			gptsTrickView(2, 3, "2H", "3H", "4H", "7S"),
			gptsTrickView(3, 3, "JC", "6C", "3D", "QC"),
			gptsTrickView(3, 0, "4D", "5D", "6D", "KD"),
			gptsTrickView(0, 1, "KH", "7D", "5H", "AH"),
			gptsTrickView(1, 0, "JD", "AD", "QD", "6H"),
		},
	}
	state, err := parseBotGPTState(view)
	if err != nil {
		t.Fatal(err)
	}
	hands := [Seats][]Card{
		{gptsCard(t, "JH")},
		{gptsCard(t, "QH"), gptsCard(t, "7H")},
		{gptsCard(t, "7C"), gptsCard(t, "2C")},
		{gptsCard(t, "5C"), gptsCard(t, "AS")},
	}
	root := gptsCard(t, "5C")
	pinned, ok := rolloutBotGPT(state, hands, root, rand.New(rand.NewSource(1)))
	if !ok {
		t.Fatal("rollout with public pin failed")
	}
	state.hasTurned = false
	unpinned, ok := rolloutBotGPT(state, hands, root, rand.New(rand.NewSource(1)))
	if !ok || pinned >= unpinned {
		t.Fatalf("pin should let seat 2 feed partner: pinned=%v unpinned=%v ok=%v", pinned, unpinned, ok)
	}
}

func TestBotGPTRuffThreatPublicEvidence(t *testing.T) {
	table := &Table{Trump: Spades, Dealer: 1, TrumpCard: gptsCard(t, "AS")}
	table.Tricks = []Trick{{Lead: 0, Winner: 0, Plays: gptsPlays(t, 0, "KC", "3C", "4C", "2D")}}
	table.Current = gptsPlays(t, 0, "AC", "5C")
	// All trumps except the exposed ace are visible to the actor.
	for _, rank := range rankOrder {
		if rank != Ace {
			table.Hands[2] = append(table.Hands[2], Card{Rank: rank, Suit: Spades})
		}
	}
	ctx := newBotGPTPolicyCtx(table, 2)
	if !ctx.ruffThreat(table, 2, gptsCard(t, "AC")) {
		t.Fatal("exposed dealer trump was not considered a ruff threat")
	}
	if !ctx.ruffThreat(table, 2, gptsCard(t, "7S")) {
		t.Fatal("exposed higher trump was not considered an overruff threat")
	}
	if ctx.ruffThreat(table, 2, gptsCard(t, "AS")) {
		t.Fatal("master trump cannot be overruffed")
	}
	ctx.voids[1][suitIndex(Spades)] = true
	if ctx.ruffThreat(table, 2, gptsCard(t, "AC")) {
		t.Fatal("seat known void in trump cannot ruff")
	}
	// A lower unseen trump cannot overruff a higher winning trump.
	ctx.hasTurned = false
	ctx.voids[1][suitIndex(Spades)] = false
	ctx.seen[suitIndex(Spades)] |= rankBit(Ace)
	ctx.seen[suitIndex(Spades)] &^= rankBit(Two)
	if ctx.ruffThreat(table, 2, gptsCard(t, "7S")) {
		t.Fatal("lower trump cannot overruff")
	}
	table.Dealer = 3 // the exposed card belongs to a seat that has already acted
	if newBotGPTPolicyCtx(table, 2).ruffThreat(table, 2, gptsCard(t, "AC")) {
		t.Fatal("exposed trump was assigned to the wrong seat")
	}
	// A played turned card must not remain pinned during later rollout tricks.
	table.Dealer = 1
	table.Tricks = append(table.Tricks, Trick{Lead: 1, Winner: 1, Plays: gptsPlays(t, 1, "AS", "3S", "4S", "5S")})
	if newBotGPTPolicyCtx(table, 2).hasTurned {
		t.Fatal("played turned card remained exposed")
	}
}

func TestBotGPTPolicyObservesCurrentTrick(t *testing.T) {
	table := &Table{Trump: Spades, Dealer: 3, TrumpCard: gptsCard(t, "AS")}
	table.Current = gptsPlays(t, 0, "KC", "2D")
	ctx := newBotGPTPolicyCtx(table, 2)
	if !ctx.voids[3][suitIndex(Clubs)] || !ctx.hasTurned {
		t.Fatal("current show-out or unplayed exposed trump was lost")
	}
	if ctx.ruffThreat(table, 2, gptsCard(t, "KC")) {
		t.Fatal("a seat that already acted cannot ruff this trick")
	}

	table.Current = gptsPlays(t, 0, "2S", "AS")
	if newBotGPTPolicyCtx(table, 2).hasTurned {
		t.Fatal("turned card played in current trick remained exposed")
	}
}

func TestBotGPTTurnedCardConflicts(t *testing.T) {
	cases := []struct {
		name string
		view map[string]any
	}{
		{"non-dealer hand", map[string]any{"you": 2, "dealer": 1, "trump": "S", "trump_card": "AS", "hand": strs("AS", "2C")}},
		{"dealer missing card", map[string]any{"you": 1, "dealer": 1, "trump": "S", "trump_card": "AS", "hand": strs("2C")}},
		{"dealer has no cards left", map[string]any{"you": 2, "dealer": 3, "trump": "S", "trump_card": "AS", "hand": strs("2C"), "trick": playsView(0, "AC", "5C")}},
		{"already in current trick", map[string]any{"you": 2, "dealer": 1, "trump": "S", "trump_card": "AS", "hand": strs("2C"), "trick": playsView(0, "AS", "2S")}},
		{"already in history", map[string]any{"you": 2, "dealer": 1, "trump": "S", "trump_card": "AS", "hand": strs("2C", "3C", "4C", "5C", "6C", "7C", "JC", "QC", "KC"), "history": []any{gptsTrickView(1, 1, "AS", "2S", "3S", "4S")}}},
		{"dealer void in trump", map[string]any{"you": 2, "dealer": 1, "trump": "S", "trump_card": "AS", "hand": strs("2C", "3C", "4C", "5C", "6C", "7C", "JC", "QC", "KC"), "history": []any{gptsTrickView(0, 0, "KS", "3S", "4S", "2D")}}},
		{"dealer shows trump void in current trick", map[string]any{"you": 2, "dealer": 3, "trump": "S", "trump_card": "AS", "hand": strs("7C", "2C"), "trick": playsView(0, "2S", "3C")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := parseBotGPTState(tc.view)
			if err == nil || !strings.HasPrefix(err.Error(), "bot_gpts: trump_card conflicts") {
				t.Fatalf("expected bot_gpts trump_card conflict, got %v", err)
			}
			bot, err := NewBotProvider().NewBot(BotTierBotGPT, 1)
			if err != nil {
				t.Fatal(err)
			}
			_, err = bot.Decide(tc.view, map[string]any{"play": strs(tc.view["hand"].([]any)[0].(string))})
			if err == nil || !strings.HasPrefix(err.Error(), "bot_gpts: trump_card conflicts") {
				t.Fatalf("Decide must report the conflict, got %v", err)
			}
		})
	}
}

func TestBotGPTTurnedCardInDealerHand(t *testing.T) {
	view := map[string]any{"you": 1, "dealer": 1, "trump": "S", "trump_card": "AS", "hand": strs("AS", "2C")}
	state, err := parseBotGPTState(view)
	if err != nil {
		t.Fatalf("dealer's exposed card rejected: %v", err)
	}
	hands, ok := sampleBotGPTHands(state, rand.New(rand.NewSource(1)))
	if !ok || len(hands[1]) != 2 || hands[1][0] != gptsCard(t, "AS") {
		t.Fatalf("dealer's exposed card not preserved: %v, ok=%v", hands[1], ok)
	}
}

func TestBotGPTTurnedPinIntersectsDealerVoid(t *testing.T) {
	state := samplerState([]Card{{Two, Spades}, {Three, Diamonds}, {Three, Hearts}})
	state.hasTurned, state.turnedCard, state.dealer = true, Card{Two, Spades}, 2
	state.voids[2][suitIndex(Spades)] = true
	if _, ok := sampleBotGPTHands(state, rand.New(rand.NewSource(1))); ok {
		t.Fatal("dealer's void constraint was overwritten by the turned-card pin")
	}
}
