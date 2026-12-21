package sueca

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

// TestBotViewPublishesHistoryAndNoHiddenCards is the invariant behind Gitea
// #104: the bot view must carry the whole public record (every completed trick)
// and must never carry a card that has not been played. History without leaks is
// what lets BotGPTS reason about hidden cards honestly.
func TestBotViewPublishesHistoryAndNoHiddenCards(t *testing.T) {
	seenTricks := 0
	for seed := int64(1); seed <= 12; seed++ {
		rng := rand.New(rand.NewSource(seed))
		table, err := NewTable(int(seed % Seats))
		if err != nil {
			t.Fatalf("new table: %v", err)
		}
		if err := table.StartHand(ShuffledDeck(rng)); err != nil {
			t.Fatalf("start hand: %v", err)
		}
		for table.HandResult() == nil {
			seat := table.Turn
			for probe := 0; probe < Seats; probe++ {
				view, err := BotView(table, probe, "playing")
				if err != nil {
					t.Fatalf("view seat %d: %v", probe, err)
				}
				blob, err := json.Marshal(view)
				if err != nil {
					t.Fatalf("marshal view: %v", err)
				}
				// Only the probe's own hand and played cards may appear.
				allowed := map[string]bool{}
				for _, card := range table.Hands[probe] {
					allowed[card.String()] = true
				}
				for _, trick := range table.Tricks {
					for _, play := range trick.Plays {
						allowed[play.Card.String()] = true
					}
				}
				for _, play := range table.Current {
					allowed[play.Card.String()] = true
				}
				if !table.TurnedCardPlayed() {
					// Public turned card (Gitea #149), published as trump_card.
					allowed[table.TrumpCard.String()] = true
					if view["trump_card"] != table.TrumpCard.String() {
						t.Fatalf("seed %d: trump_card = %v, want %s", seed, view["trump_card"], table.TrumpCard)
					}
				} else if _, has := view["trump_card"]; has {
					t.Fatalf("seed %d: trump_card published after it was played", seed)
				}
				for _, card := range FullDeck() {
					token := card.String()
					if allowed[token] {
						continue
					}
					if strings.Contains(string(blob), `"`+token+`"`) {
						t.Fatalf("seed %d view seat %d leaks unplayed card %s", seed, probe, token)
					}
				}
				history, ok := view["history"].([]any)
				if !ok || len(history) != len(table.Tricks) {
					t.Fatalf("seed %d seat %d history = %v, want %d tricks", seed, probe, view["history"], len(table.Tricks))
				}
			}
			legal, err := table.LegalMoves(seat)
			if err != nil || len(legal) == 0 {
				t.Fatalf("legal moves seat %d: %v (%d cards)", seat, err, len(legal))
			}
			if err := table.Play(seat, legal[rng.Intn(len(legal))]); err != nil {
				t.Fatalf("play: %v", err)
			}
			seenTricks = len(table.Tricks)
		}
	}
	if seenTricks < 9 {
		t.Fatalf("scripted play never reached a long trick history (last len %d)", seenTricks)
	}
}

func TestBotViewPlayingMatchContextIsValueCopy(t *testing.T) {
	table, _ := NewTable(0)
	table.Risks = [2]int{3, 2}
	if err := table.StartHand(FullDeck()); err != nil {
		t.Fatal(err)
	}
	view, err := BotView(table, table.Turn, "playing")
	if err != nil {
		t.Fatal(err)
	}
	table.Risks[0] = 1
	if view["dealer"] != 0 || view["risks_total"] != ([2]int{3, 2}) {
		t.Fatal("context missing or aliased")
	}
	for i := 0; i < 4; i++ {
		moves, _ := table.LegalMoves(table.Turn)
		card := moves[0]
		if table.Turn == table.Dealer {
			card = table.TrumpCard
		}
		if err := table.Play(table.Turn, card); err != nil {
			t.Fatal(err)
		}
	}
	view, err = BotView(table, table.Turn, "playing")
	if err != nil {
		t.Fatal(err)
	}
	if view["dealer"] != 0 || view["risks_total"] != ([2]int{1, 2}) {
		t.Fatal("context disappeared after turn")
	}
	if _, ok := view["trump_card"]; ok {
		t.Fatal("played turn still visible")
	}
}

func TestBotViewRejectsBadSeat(t *testing.T) {
	table, err := NewTable(0)
	if err != nil {
		t.Fatalf("new table: %v", err)
	}
	for _, seat := range []int{-1, Seats} {
		if _, err := BotView(table, seat, "playing"); err == nil {
			t.Fatalf("seat %d accepted", seat)
		}
	}
	if _, err := BotView(nil, 0, "playing"); err == nil {
		t.Fatal("nil table accepted")
	}
}
