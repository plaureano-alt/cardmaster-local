package sueca

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"testing"
)

func TestBotMestreNeverPlaysAnIllegalCard(t *testing.T) {
	provider := NewBotProvider()
	for seed := int64(1); seed <= 32; seed++ {
		table, err := NewTable(int(seed % Seats))
		if err != nil {
			t.Fatal(err)
		}
		if err := table.StartHand(ShuffledDeck(rand.New(rand.NewSource(seed)))); err != nil {
			t.Fatal(err)
		}
		moves := 0
		for table.HandResult() == nil && moves < DeckSize {
			seat := table.Turn
			view, legal := botViewAndLegalForTest(table, seat)
			bot, err := provider.NewBot(BotTierMestre, seed)
			if err != nil {
				t.Fatal(err)
			}
			move, err := bot.Decide(view, legal)
			if err != nil {
				t.Fatalf("seed %d seat %d: %v", seed, seat, err)
			}
			card, err := ParseCard(move["play"].(string))
			if err != nil || !slices.Contains(legal["play"].([]any), any(card.String())) {
				t.Fatalf("seed %d: %v outside %v", seed, move, legal)
			}
			// Replaying a position with a different constructor seed and
			// reversed legal order must still give the same decision.
			replay, _ := provider.NewBot(BotTierMestre, seed+1000)
			reversed := slices.Clone(legal["play"].([]any))
			slices.Reverse(reversed)
			again, err := replay.Decide(view, map[string]any{"play": reversed})
			if err != nil || again["play"] != move["play"] {
				t.Fatalf("non-deterministic: %v / %v (%v)", move, again, err)
			}
			if err := table.Play(seat, card); err != nil {
				t.Fatalf("engine rejected seed %d seat %d card %s: %v", seed, seat, card, err)
			}
			moves++
		}
		if moves != DeckSize || table.HandResult() == nil || len(table.Tricks) != TricksPerHand {
			t.Fatalf("seed %d did not finish: moves=%d", seed, moves)
		}
	}
}

func mestreTestTrick(lead, winner int, cards ...string) map[string]any {
	plays := make([]any, len(cards))
	for i, card := range cards {
		plays[i] = map[string]any{"seat": (lead + i) % Seats, "card": card}
	}
	return map[string]any{"lead": lead, "winner": winner, "plays": plays}
}

func TestBotMestreUsesTrickHistory(t *testing.T) {
	cases := []struct {
		name        string
		hand        []any
		history     []any
		trick       any
		with, empty string
	}{
		{
			name:    "partner trumped a dead suit: preserve high trumps",
			hand:    []any{"AS", "KS", "2S"},
			history: []any{mestreTestTrick(0, 2, "4H", "4D", "QS", "5D")},
			trick:   mestreTestTrick(2, 2, "7S", "JS"),
			with:    "2S", empty: "2S", // never overtake partner's 7S with our AS
		},
		{
			name:    "lead a live suit instead of a suit dead for both opponents",
			hand:    []any{"2C", "3D"},
			history: []any{mestreTestTrick(0, 2, "4C", "4D", "AC", "5D")},
			with:    "3D", empty: "2C",
		},
		{
			name:    "spent ace establishes our second highest heart",
			hand:    []any{"7H", "KH", "2C"},
			history: []any{mestreTestTrick(0, 1, "4H", "AH", "3H", "5H")},
			with:    "KH", empty: "2C",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bot, err := NewBotProvider().NewBot(BotTierMestre, 91)
			if err != nil {
				t.Fatal(err)
			}
			view := map[string]any{"phase": "playing", "you": 0, "trump": "S", "hand": tc.hand, "history": tc.history}
			if tc.trick != nil {
				view["trick"] = tc.trick
			}
			legal := map[string]any{"play": tc.hand}
			for _, history := range []bool{true, false} {
				want := tc.with
				if !history {
					view["history"] = []any{}
					want = tc.empty
				}
				for repeat := 0; repeat < 3; repeat++ {
					move, err := bot.Decide(view, legal)
					if err != nil || move["play"] != want {
						t.Fatalf("history=%v: got %v (%v), want exactly %s", history, move, err, want)
					}
				}
				t.Logf("history=%v expected=%s", history, want)
			}
		})
	}
}

func TestBotMestreReadsNoHiddenInformation(t *testing.T) {
	// Extract actual published keys (including nested trick/play keys) from
	// the one production builder, rather than maintain a second schema here.
	fset := token.NewFileSet()
	builder, err := parser.ParseFile(fset, "botview.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	published := make(map[string]bool)
	publishedView := make(map[string]bool)
	recordKey := func(fields map[string]bool, expr ast.Expr) {
		if literal, ok := expr.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			key, _ := strconv.Unquote(literal.Value)
			fields[key] = true
		}
	}
	ast.Inspect(builder, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			recordKey(published, n.Key)
		case *ast.IndexExpr:
			recordKey(published, n.Index)
		case *ast.AssignStmt:
			if len(n.Lhs) != 1 || len(n.Rhs) != 1 {
				break
			}
			switch target := n.Lhs[0].(type) {
			case *ast.Ident:
				// Only keys of the builder's root view literal, not nested
				// trick/play literals, are legal view["field"] reads.
				if value, ok := n.Rhs[0].(*ast.CompositeLit); ok && target.Name == "view" {
					for _, element := range value.Elts {
						if field, ok := element.(*ast.KeyValueExpr); ok {
							recordKey(publishedView, field.Key)
						}
					}
				}
			case *ast.IndexExpr:
				if root, ok := target.X.(*ast.Ident); ok && root.Name == "view" {
					recordKey(publishedView, target.Index)
				}
			}
		}
		return true
	})
	source, err := os.ReadFile("bot_mestre.go")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := parser.ParseFile(fset, "bot_mestre.go", source, 0)
	if err != nil {
		t.Fatal(err)
	}
	unpublished := func(index *ast.IndexExpr) bool {
		literal, ok := index.Index.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return false
		}
		key, _ := strconv.Unquote(literal.Value)
		if root, ok := index.X.(*ast.Ident); ok && root.Name == "view" {
			return !publishedView[key]
		}
		return !published[key]
	}
	// Nested trick/play keys are not published at the view's top level.
	// Exercise the guard itself so a union of all builder keys cannot pass.
	for _, key := range []string{"seat", "card", "lead", "winner", "plays", "hands", "deck"} {
		probe, err := parser.ParseExpr("view[" + strconv.Quote(key) + "]")
		if err != nil {
			t.Fatal(err)
		}
		if !unpublished(probe.(*ast.IndexExpr)) {
			t.Errorf("source guard accepts unpublished top-level field %q", key)
		}
	}
	reads := make(map[string]bool)
	ast.Inspect(bot, func(n ast.Node) bool {
		if index, ok := n.(*ast.IndexExpr); ok {
			if literal, ok := index.Index.(*ast.BasicLit); ok && literal.Kind == token.STRING {
				key, _ := strconv.Unquote(literal.Value)
				reads[key] = true
				if unpublished(index) {
					t.Errorf("bot reads unpublished field %q at %v", key, fset.Position(index.Pos()))
				}
			}
		}
		// No alternate view builder, engine table/deck access, or BotGPT's
		// sampled hidden hands is permitted, even with all-public key names.
		if id, ok := n.(*ast.Ident); ok {
			switch id.Name {
			case "Table", "BotView", "NewTable", "FullDeck", "ShuffledDeck", "Hands", "Deck", "sampleBotGPTHands", "parseBotGPTState":
				t.Errorf("hidden-state/alternate-view dependency %s", id.Name)
			}
		}
		return true
	})
	for _, required := range []string{"phase", "you", "trump", "hand", "trick", "history"} {
		if !reads[required] {
			t.Errorf("bot does not read published field %q", required)
		}
	}
}

func TestBotMestreIsADifferentStyle(t *testing.T) {
	provider := NewBotProvider()
	positions, disagreements := 0, 0
	for seed := int64(41); seed <= 46; seed++ {
		table, err := NewTable(int(seed % Seats))
		if err != nil {
			t.Fatal(err)
		}
		rng := rand.New(rand.NewSource(seed))
		if err := table.StartHand(ShuffledDeck(rng)); err != nil {
			t.Fatal(err)
		}
		mestre, err := provider.NewBot(BotTierMestre, seed)
		if err != nil {
			t.Fatal(err)
		}
		gpts, err := provider.NewBot(BotTierBotGPT, seed)
		if err != nil {
			t.Fatal(err)
		}
		for table.HandResult() == nil {
			seat := table.Turn
			view, legal := botViewAndLegalForTest(table, seat)
			a, err := mestre.Decide(view, legal)
			if err != nil {
				t.Fatal(err)
			}
			b, err := gpts.Decide(view, legal)
			if err != nil {
				t.Fatal(err)
			}
			positions++
			if a["play"] != b["play"] {
				disagreements++
			}
			cards, err := table.LegalMoves(seat)
			if err != nil {
				t.Fatal(err)
			}
			// Drive independently of either policy: these are real public
			// positions, not rollouts used to grade the bot's strength.
			if err := table.Play(seat, cards[rng.Intn(len(cards))]); err != nil {
				t.Fatal(err)
			}
		}
	}
	share := float64(disagreements) / float64(positions)
	t.Logf("disagrees with bot_gpts: %d/%d = %.2f%%", disagreements, positions, 100*share)
	if positions < 200 || share <= .15 {
		t.Fatalf("need >=200 real positions and >15%% disagreement")
	}
}
