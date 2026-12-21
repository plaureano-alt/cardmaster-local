package live

import (
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/sueca"
)

func TestSuecaBotViewPublishesCompletedTrickHistory(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("sueca")
	if err != nil {
		t.Fatalf("hub.Create: %v", err)
	}
	s := New(room)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := s.Step(); err != nil { // Bot dealer chooses before cards exist.
		t.Fatal(err)
	}
	for len(s.sueca.Tricks) < 3 {
		seat := s.sueca.Turn
		legal, err := s.sueca.LegalMoves(seat)
		if err != nil {
			t.Fatalf("legal moves seat %d: %v", seat, err)
		}
		if len(legal) == 0 {
			t.Fatalf("seat %d has no legal play", seat)
		}
		s.mu.Lock()
		err = s.applySuecaPlayLocked(seat, legal[0].String())
		s.mu.Unlock()
		if err != nil {
			t.Fatalf("apply play seat %d: %v", seat, err)
		}
	}
	for seat := 0; seat < Seats; seat++ {
		view, err := s.buildSuecaBotView(seat)
		if err != nil {
			t.Fatalf("seat %d view: %v", seat, err)
		}
		history, ok := view["history"].([]any)
		if !ok {
			t.Fatalf("seat %d history type = %T", seat, view["history"])
		}
		if got, want := len(history), len(s.sueca.Tricks); got != want {
			t.Fatalf("seat %d history len=%d want=%d", seat, got, want)
		}
		for i, raw := range history {
			entry, ok := raw.(map[string]any)
			if !ok {
				t.Fatalf("seat %d trick %d type = %T", seat, i, raw)
			}
			trick := s.sueca.Tricks[i]
			if got := mustInt(entry["lead"]); got != trick.Lead {
				t.Fatalf("seat %d trick %d lead=%d want=%d", seat, i, got, trick.Lead)
			}
			if got := mustInt(entry["winner"]); got != trick.Winner {
				t.Fatalf("seat %d trick %d winner=%d want=%d", seat, i, got, trick.Winner)
			}
			plays, ok := entry["plays"].([]any)
			if !ok || len(plays) != len(trick.Plays) {
				t.Fatalf("seat %d trick %d plays=%v", seat, i, entry["plays"])
			}
			for j, rawPlay := range plays {
				play, ok := rawPlay.(map[string]any)
				if !ok {
					t.Fatalf("seat %d trick %d play %d type=%T", seat, i, j, rawPlay)
				}
				want := trick.Plays[j]
				if got := mustInt(play["seat"]); got != want.Seat {
					t.Fatalf("seat %d trick %d play %d seat=%d want=%d", seat, i, j, got, want.Seat)
				}
				card, _ := play["card"].(string)
				if card != want.Card.String() {
					t.Fatalf("seat %d trick %d play %d card=%q want=%q", seat, i, j, card, want.Card.String())
				}
			}
		}
	}
}

func TestASTRSBotViewLiveContextAfterTurnedCard(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("sueca")
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	s.sueca, _ = sueca.NewTable(0)
	s.sueca.Risks = [2]int{3, 2}
	if err := s.sueca.StartHand(sueca.FullDeck()); err != nil {
		t.Fatal(err)
	}
	s.phase = PhasePlaying
	for i := 0; i < 4; i++ {
		view, err := s.buildSuecaBotView(s.sueca.Turn)
		if err != nil {
			t.Fatal(err)
		}
		if view["dealer"] != 0 || view["risks_total"] != ([2]int{3, 2}) {
			t.Fatal("missing public match context")
		}
		if view["trump_card"] != s.sueca.TrumpCard.String() {
			t.Fatal("missing exposed card")
		}
		moves, _ := s.sueca.LegalMoves(s.sueca.Turn)
		move := moves[0]
		if s.sueca.Turn == 0 {
			move = s.sueca.TrumpCard
		}
		if err := s.sueca.Play(s.sueca.Turn, move); err != nil {
			t.Fatal(err)
		}
	}
	view, err := s.buildSuecaBotView(s.sueca.Turn)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := view["trump_card"]; ok {
		t.Fatal("played pin is still exposed")
	}
	if view["dealer"] != 0 || view["risks_total"] != ([2]int{3, 2}) {
		t.Fatal("context disappeared with pin")
	}
}

func mustInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	default:
		return -999
	}
}
