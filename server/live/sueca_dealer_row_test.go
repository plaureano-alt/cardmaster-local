package live

import (
	"encoding/json"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
)

// TestSuecaScoresheetRowNamesTheHandDealer is the Gitea #150 regression: the
// engine rotates `Dealer` for the next hand while settling the current one, and
// the scoresheet row is written after that.  The row must still name the dealer
// who dealt the hand that was just played.
func TestSuecaScoresheetRowNamesTheHandDealer(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("sueca")
	if err != nil {
		t.Fatalf("hub.Create: %v", err)
	}
	s := New(room)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	dealer := s.sueca.Dealer
	if err := s.Step(); err != nil { // Bot dealer chooses before cards exist.
		t.Fatal(err)
	}
	for s.sueca.HandResult() == nil {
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

	events := eventsOfType(s, protocol.THandHistoryAppend)
	if len(events) != 1 {
		t.Fatalf("hand_history_append events = %d, want 1", len(events))
	}
	var msg protocol.HandHistoryAppend
	decode(t, events[0].Payload, &msg)
	var row map[string]any
	if err := json.Unmarshal(msg.Row, &row); err != nil {
		t.Fatalf("decode scoresheet row %s: %v", msg.Row, err)
	}
	got, ok := row["dealer"].(float64)
	if !ok {
		t.Fatalf("row dealer = %v (%T), want a seat number", row["dealer"], row["dealer"])
	}
	if int(got) != dealer {
		t.Fatalf("scoresheet dealer = %d, want the hand's dealer %d", int(got), dealer)
	}
}
