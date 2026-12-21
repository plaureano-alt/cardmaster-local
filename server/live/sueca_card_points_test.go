package live

import (
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/sueca"
)

// TestSuecaStatePublishesLiveCardPoints is Gitea #274: the table shows the
// card points per team as the hand goes on (e.g. 39/81), so the snapshot must
// carry them and they must always equal the points of the finished tricks.
func TestSuecaStatePublishesLiveCardPoints(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("sueca")
	if err != nil {
		t.Fatalf("hub.Create: %v", err)
	}
	s := New(room)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := s.Step(); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	state := s.suecaStateForLocked(0)
	s.mu.Unlock()
	if state.CardPoints == nil || *state.CardPoints != [2]int{0, 0} {
		t.Fatalf("fresh hand card_points = %v, want [0 0]", state.CardPoints)
	}

	for steps := 0; steps < 200 && len(s.sueca.Tricks) < 3; steps++ {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	state = s.suecaStateForLocked(0)
	var want [2]int
	for _, trick := range s.sueca.Tricks {
		for _, play := range trick.Plays {
			want[trick.Winner%2] += sueca.CardPoints(play.Card)
		}
	}
	s.mu.Unlock()
	if state.CardPoints == nil || *state.CardPoints != want {
		t.Fatalf("card_points = %v, want %v after %d tricks", state.CardPoints, want, len(s.sueca.Tricks))
	}
}
