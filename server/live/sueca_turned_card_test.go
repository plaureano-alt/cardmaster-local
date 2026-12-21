package live

import (
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/sueca"
)

// TestSuecaStatePublishesTheTurnedCardUntilItIsPlayed is Gitea #149: Suecaria
// leaves the dealer's turned card face up on the table until somebody plays it,
// and the owner adopted that on 2026-11-25.  The snapshot has to carry the whole
// card while it is still on the table, and drop it once it has been played.
func TestSuecaStatePublishesTheTurnedCardUntilItIsPlayed(t *testing.T) {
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
	s.mu.Lock()
	turned := s.sueca.TrumpCard
	state := s.suecaStateForLocked(0)
	s.mu.Unlock()
	if state.TrumpCard != turned.String() {
		t.Fatalf("state trump_card = %q, want %q while the card is still on the table", state.TrumpCard, turned)
	}

	for !s.sueca.TurnedCardPlayed() {
		seat := s.sueca.Turn
		legal, err := s.sueca.LegalMoves(seat)
		if err != nil {
			t.Fatalf("legal moves seat %d: %v", seat, err)
		}
		if len(legal) == 0 {
			t.Fatalf("seat %d has no legal play", seat)
		}
		card := legal[0]
		for _, c := range legal {
			if c == turned {
				card = turned
				break
			}
		}
		s.mu.Lock()
		err = s.applySuecaPlayLocked(seat, card.String())
		s.mu.Unlock()
		if err != nil {
			t.Fatalf("apply play seat %d %s: %v", seat, card, err)
		}
	}

	s.mu.Lock()
	after := s.suecaStateForLocked(0)
	s.mu.Unlock()
	if after.TrumpCard != "" {
		t.Fatalf("state trump_card = %q after the turned card was played, want it gone", after.TrumpCard)
	}
	if after.Trump != string(sueca.Suit(turned.Suit)) {
		t.Fatalf("state trump = %q, the suit must stay known even after the turned card is gone", after.Trump)
	}
}
