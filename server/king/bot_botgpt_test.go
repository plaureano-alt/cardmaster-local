package king

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// viewBotGPTPosition is one internally consistent "playing" position: seat 1 to
// act on trick 4 of a festa_up (trumps ♠) contract, three tricks done, ♠A led and
// followed twice. Consistency matters now that BotGPTK refuses to guess: 10 cards
// in hand means this seat has played 3, and the other three seats' remaining
// counts (9+9+9) must match the 27 unseen cards exactly, or every deal the bot
// samples is impossible and it must report that instead of picking a card.
func viewBotGPTPosition() (map[string]any, map[string]any) {
	view := map[string]any{
		"phase":    "playing",
		"you":      1,
		"trump":    "S",
		"contract": map[string]any{"owner": 0, "buyer": 2, "bid": "6+"},
		"hand":     []any{"2C", "7C", "KC", "AD", "QD", "3D", "4D", "5D", "6D", "8H"},
		"trick": map[string]any{
			"lead": 2,
			"plays": []any{
				map[string]any{"seat": 2, "card": "AS"},
				map[string]any{"seat": 3, "card": "2S"},
				map[string]any{"seat": 0, "card": "3S"},
			},
		},
		"history": []any{
			map[string]any{"lead": 2, "plays": []any{
				map[string]any{"seat": 2, "card": "AH"}, map[string]any{"seat": 3, "card": "2H"},
				map[string]any{"seat": 0, "card": "3H"}, map[string]any{"seat": 1, "card": "4H"},
			}},
			map[string]any{"lead": 2, "plays": []any{
				map[string]any{"seat": 2, "card": "AC"}, map[string]any{"seat": 3, "card": "QC"},
				map[string]any{"seat": 0, "card": "8C"}, map[string]any{"seat": 1, "card": "9C"},
			}},
			map[string]any{"lead": 2, "plays": []any{
				map[string]any{"seat": 2, "card": "KH"}, map[string]any{"seat": 3, "card": "5H"},
				map[string]any{"seat": 0, "card": "6H"}, map[string]any{"seat": 1, "card": "7H"},
			}},
		},
	}
	legal := map[string]any{"play": []any{"2C", "7C", "KC"}}
	return view, legal
}

// Rollouts use the typed engine path, which must match wire play, including
// errors and trick completion, rather than bypassing legality checks.
func TestBotGPTRolloutTypedPlayMatchesWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		seat int
		card string
	}{
		{"duck", 0, "2H"},
		{"king", 0, "KH"},
		{"illegal suit", 0, "2C"},
		{"not held", 0, "AH"},
		{"wrong turn", 1, "2H"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newTable := func() *Table {
				return &Table{Contract: NoKingOfHearts, Leader: 1,
					Hands: [][]Card{gptkHand("2H KH 2C"), nil, nil, nil},
					Plays: gptkHand("3H 4H 5H")}
			}
			wire, typed := newTable(), newTable()
			card := gptkHand(tc.card)[0]
			wireErr := tablePlayCard(wire, tc.seat, card)
			typedErr := typed.playCard(tc.seat, card)
			if fmt.Sprint(wireErr) != fmt.Sprint(typedErr) || !reflect.DeepEqual(wire, typed) {
				t.Fatalf("wire: %+v, %v; typed: %+v, %v", wire, wireErr, typed, typedErr)
			}
		})
	}
}

func TestBotGPTKingFollowHeartsPolicy(t *testing.T) {
	for _, tc := range []struct{ lead, want string }{{"3H", "2H"}, {"AH", "KH"}} {
		table := &Table{Contract: NoKingOfHearts, Hands: [][]Card{gptkHand("KH 2H")}, Plays: gptkHand(tc.lead)}
		legal, err := table.LegalMoves(0)
		if err != nil {
			t.Fatal(err)
		}
		got := chooseBotGPTPolicyCard(table, 0, legal, botGPTDown, rand.New(rand.NewSource(523)))
		if got.String() != tc.want {
			t.Errorf("lead %s: got %s, want %s", tc.lead, got, tc.want)
		}
	}
}

func TestBotGPTUnsoldNulosAvoidsTrick(t *testing.T) {
	view := map[string]any{
		"phase": "playing", "you": 1, "trump": nil,
		"contract": map[string]any{"owner": 0, "buyer": nil, "bid": "", "kind": "nulos"},
		"hand":     []any{"AC", "2C", "3D", "4D", "5D", "6D", "7D", "8D", "9D", "10D", "JD", "QD", "KD"},
		"history":  []any{},
		"trick": map[string]any{"lead": 2, "plays": []any{
			map[string]any{"seat": 2, "card": "KC"},
			map[string]any{"seat": 3, "card": "QC"},
			map[string]any{"seat": 0, "card": "3C"},
		}},
	}
	for _, kind := range []string{"nulos", string(FestaDown)} {
		t.Run(kind, func(t *testing.T) {
			view["contract"].(map[string]any)["kind"] = kind
			state, err := parseBotGPTState(view)
			if err != nil || state.contract != FestaDown || state.kind != botGPTDown {
				t.Fatalf("state contract = %q, kind = %v, err = %v; want nulos/down", state.contract, state.kind, err)
			}
			bot, err := NewBotProvider().NewBot("bot_gptk", 1)
			if err != nil {
				t.Fatal(err)
			}
			move, err := bot.Decide(view, map[string]any{"play": []any{"AC", "2C"}})
			if err != nil || move["play"] != "2C" {
				t.Fatalf("move = %v, err = %v; want losing 2C", move, err)
			}
		})
	}

	// A free sempas hand still uses the positive rollout policy.
	view["contract"].(map[string]any)["kind"] = string(FestaNoTrump)
	state, err := parseBotGPTState(view)
	if err != nil || state.contract != FestaNoTrump || state.kind != botGPTUp {
		t.Fatalf("sempas state contract = %q, kind = %v, err = %v; want sempas/up", state.contract, state.kind, err)
	}
}

func TestBotGPTDeterministicForSameSeedAndState(t *testing.T) {
	provider := NewBotProvider()
	botA, err := provider.NewBot("bot_gptk", 77)
	if err != nil {
		t.Fatalf("new bot A: %v", err)
	}
	botB, err := provider.NewBot("bot_gptk", 77)
	if err != nil {
		t.Fatalf("new bot B: %v", err)
	}
	view, legal := viewBotGPTPosition()
	moveA, err := botA.Decide(view, legal)
	if err != nil {
		t.Fatalf("bot A decide: %v", err)
	}
	moveB, err := botB.Decide(view, legal)
	if err != nil {
		t.Fatalf("bot B decide: %v", err)
	}
	if moveA["play"] != moveB["play"] {
		t.Fatalf("determinism broken: %v vs %v", moveA, moveB)
	}
}

// TestBotGPTReasonsFromPublicRecord drives whole hands through the real engine
// with a view built the way the production host builds it, and fails on the first
// decision BotGPTK cannot back with the public record. Paulo, 2026-11-23:
// «I want to know if there is ANY occasion where it fails to choose a move based
// on card history played so far in the game, and what hands are on the table».
// Before the hard-error rule the same positions silently produced `legal[0]`.
func TestBotGPTReasonsFromPublicRecord(t *testing.T) {
	provider := NewBotProvider()
	bot, err := provider.NewBot("bot_gptk", 19)
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	player, ok := bot.(*botPlayer)
	if !ok {
		t.Fatalf("bot is %T, expected *botPlayer", bot)
	}
	rng := rand.New(rand.NewSource(19))
	contracts := []Contract{NoTricks, NoHearts, NoQueens, NoKingsJacks, NoKingOfHearts, LastTwoTricks, FestaUp, FestaDown, FestaNoTrump}
	decisions := 0
	for i := 0; i < 60; i++ {
		deck := shuffledDeck(rng)
		hands := make([][]Card, NSeats)
		for seat := 0; seat < NSeats; seat++ {
			hands[seat] = append([]Card(nil), deck[seat*13:(seat+1)*13]...)
		}
		contract := contracts[i%len(contracts)]
		var trump *Suit
		if contract == FestaUp {
			s := []Suit{Clubs, Diamonds, Hearts, Spades}[i%4]
			trump = &s
		}
		table := &Table{Hands: hands, Contract: contract, Trump: trump, Leader: i % NSeats}
		firstLead := table.Leader
		for step := 0; step < 40; step++ {
			seat := table.TurnSeat()
			legalCards, err := table.LegalMoves(seat)
			if err != nil || len(legalCards) == 0 {
				t.Fatalf("legal moves: %v", err)
			}
			view, legal := botViewAndLegalForTest(table, seat, firstLead)
			decisions++
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("contract %s hand %d trick %d seat %d: %v\nview=%v",
					contract, i, len(table.Tricks), seat, err, view)
			}
			play, _ := move["play"].(string)
			card, err := ParseCard(play)
			if err != nil {
				t.Fatalf("parse move card %q: %v", play, err)
			}
			if !slices.Contains(legalCards, card) {
				t.Fatalf("bot played illegal card %s (legal=%v)", card, legalCards)
			}
			if err := tablePlayCard(table, seat, card); err != nil {
				t.Fatalf("apply move: %v", err)
			}
			if len(table.Tricks) == 13 {
				break
			}
		}
	}
	d := player.Diag()
	t.Logf("bot_gptk reasoning coverage: hands=60 decisions=%d hard_errors=0 view_failures=%d "+
		"deal_rejections=%d rollout_failures=%d partial_evidence_decisions=%d no_candidate=%d",
		d.decisions, d.viewFailures, d.sampleFailures, d.rolloutFailures, d.partialFailures, d.noCandidateCases)
	if d.decisions != decisions {
		t.Fatalf("diagnostics counted %d decisions, harness made %d", d.decisions, decisions)
	}
	if d.viewFailures != 0 || d.noCandidateCases != 0 {
		t.Fatalf("bot could not read the public record: %+v", d)
	}
}

// TestBotGPTNeverPicksFromTheLegalListWithoutEvidence is Paulo's rule written as
// a test: when the view does not describe a table the bot can reason about, it
// must return an error, not a card off the legal list. Each case is a mutation of
// a real production view.
func TestBotGPTNeverPicksFromTheLegalListWithoutEvidence(t *testing.T) {
	provider := NewBotProvider()
	// base is the consistent production-shaped view from the determinism test;
	// each case breaks exactly one part of the public record.
	base := func() map[string]any {
		view, _ := viewBotGPTPosition()
		return view
	}
	_, legal := viewBotGPTPosition()

	cases := []struct {
		name   string
		mutate func(view map[string]any)
	}{
		{"no history field", func(v map[string]any) { delete(v, "history") }},
		{"history is not a list", func(v map[string]any) { v["history"] = "AH,2H,3H,4H" }},
		{"card on the table is not an object", func(v map[string]any) {
			v["trick"] = map[string]any{"lead": 2, "plays": []any{"AS"}}
		}},
		{"card token on the table is the C bot's ten", func(v map[string]any) {
			v["trick"] = map[string]any{"lead": 2, "plays": []any{map[string]any{"seat": 2, "card": "TC"}}}
		}},
		{"history trick truncated to three plays", func(v map[string]any) {
			v["history"] = []any{map[string]any{"lead": 2, "plays": []any{
				map[string]any{"seat": 2, "card": "AH"}, map[string]any{"seat": 3, "card": "2H"},
				map[string]any{"seat": 0, "card": "3H"},
			}}}
		}},
		{"history lead seat out of range", func(v map[string]any) {
			v["history"] = []any{map[string]any{"lead": 7, "plays": []any{
				map[string]any{"seat": 2, "card": "AH"}, map[string]any{"seat": 3, "card": "2H"},
				map[string]any{"seat": 0, "card": "3H"}, map[string]any{"seat": 1, "card": "4H"},
			}}}
		}},
		{"hand shorter than the record implies", func(v map[string]any) {
			v["hand"] = []any{"2C", "7C", "KC", "AD", "QD"}
		}},
		{"hand replays a card already on the table", func(v map[string]any) {
			v["hand"] = []any{"AS", "7C", "KC", "AD", "QD", "3D", "4D", "5D", "6D", "8H"}
		}},
		{"history replays a card from our hand", func(v map[string]any) {
			v["history"] = []any{map[string]any{"lead": 2, "plays": []any{
				map[string]any{"seat": 2, "card": "AH"}, map[string]any{"seat": 3, "card": "2H"},
				map[string]any{"seat": 0, "card": "3H"}, map[string]any{"seat": 1, "card": "KC"},
			}}}
		}},
		{"table shows a card twice", func(v map[string]any) {
			v["trick"] = map[string]any{"lead": 2, "plays": []any{
				map[string]any{"seat": 2, "card": "AS"}, map[string]any{"seat": 3, "card": "2S"},
				map[string]any{"seat": 0, "card": "AS"},
			}}
		}},
		{"missing hand", func(v map[string]any) { delete(v, "hand") }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view := base()
			tc.mutate(view)
			bot, err := provider.NewBot("bot_gptk", 5)
			if err != nil {
				t.Fatalf("new bot: %v", err)
			}
			move, err := bot.Decide(view, legal)
			if err == nil {
				t.Fatalf("bot answered %v for a view it cannot read; it must return an error", move)
			}
			if move != nil {
				t.Fatalf("bot returned both a move %v and an error %v", move, err)
			}
			if !strings.Contains(err.Error(), "bot_gptk") {
				t.Fatalf("error does not name the tier: %v", err)
			}
			t.Logf("%s -> %v", tc.name, err)
		})
	}
}

func botViewAndLegalForTest(table *Table, seat int, firstLead int) (map[string]any, map[string]any) {
	view := map[string]any{
		"phase":    "playing",
		"you":      seat,
		"contract": string(table.Contract),
		"history":  []any{},
		"hand":     cardsToAny(table.Hands[seat]),
		"trump":    nil,
		"trick":    nil,
	}
	if table.Trump != nil {
		view["trump"] = string(*table.Trump)
	}
	if len(table.Plays) > 0 {
		plays := make([]any, 0, len(table.Plays))
		for i, c := range table.Plays {
			plays = append(plays, map[string]any{"seat": (table.Leader + i) % NSeats, "card": c.String()})
		}
		view["trick"] = map[string]any{"lead": table.Leader, "plays": plays}
	}
	// Completed tricks belong in the view. This harness used to send an empty
	// history, which left the bot with more unseen cards than slots: every deal
	// it sampled was rejected and it played the first legal card. The hard-error
	// rule (Paulo, 2026-11-23) turned that silent blindness into a test failure,
	// so the harness now reports the record the way `live.buildBotView` does.
	view["history"] = historyForTest(table, firstLead)
	legalCards, _ := table.LegalMoves(seat)
	legal := map[string]any{"play": cardsToAny(legalCards)}
	return view, legal
}

// historyForTest rebuilds the public trick record for a table in play, using the
// same shape the production host sends: {"lead": seat, "plays": [{"seat","card"}]}.
func historyForTest(table *Table, firstLead int) []any {
	history := make([]any, 0, len(table.Tricks))
	lead := firstLead
	for _, trick := range table.Tricks {
		plays := make([]any, 0, len(trick.Plays))
		for i, c := range trick.Plays {
			plays = append(plays, map[string]any{"seat": (lead + i) % NSeats, "card": c.String()})
		}
		history = append(history, map[string]any{"lead": lead, "plays": plays})
		lead = (lead + TrickWinner(trick.Plays, table.Trump)) % NSeats
	}
	return history
}

func cardsToAny(cards []Card) []any {
	out := make([]any, 0, len(cards))
	for _, c := range cards {
		out = append(out, c.String())
	}
	return out
}

func shuffledDeck(rng *rand.Rand) []Card {
	deck := make([]Card, 0, 52)
	for _, suit := range []Suit{Clubs, Diamonds, Hearts, Spades} {
		for _, rank := range []Rank{Two, Three, Four, Five, Six, Seven, Eight, Nine, Ten, Jack, Queen, King, Ace} {
			deck = append(deck, Card{Rank: rank, Suit: suit})
		}
	}
	rng.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
	return deck
}
