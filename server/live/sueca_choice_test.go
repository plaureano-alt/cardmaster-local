package live

import (
	"encoding/json"
	"testing"
	"time"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/sueca"
)

func newSuecaChoiceSession(t *testing.T) *Session {
	t.Helper()
	room, err := hub.NewHub().Create(protocol.GameSueca)
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	for seat := range s.actors {
		s.actors[seat] = actorHuman
	}
	return s
}

func TestSuecaChoicePhaseAndAction(t *testing.T) {
	for _, choice := range []string{"por_cima", "por_baixo"} {
		t.Run(choice, func(t *testing.T) {
			s := newSuecaChoiceSession(t)
			dealer := s.sueca.Dealer
			if s.phase != "trump_choice" {
				t.Fatalf("phase = %q, want trump_choice before dealing", s.phase)
			}
			for seat := 0; seat < Seats; seat++ {
				state := s.suecaStateForLocked(seat)
				raw, _ := json.Marshal(state)
				var wire map[string]any
				if err := json.Unmarshal(raw, &wire); err != nil {
					t.Fatal(err)
				}
				if wire["dealer"] != float64(dealer) {
					t.Fatalf("dealer = %v, want %d", wire["dealer"], dealer)
				}
				if len(state.Hand) != 0 || state.Trump != "" || state.TrumpCard != "" || state.Trick != nil {
					t.Fatalf("cards exposed before choice: %s", raw)
				}
				var legal struct {
					Choices []string `json:"trump_choice"`
					Play    []string `json:"play"`
				}
				if err := json.Unmarshal(state.Legal, &legal); err != nil {
					t.Fatal(err)
				}
				if seat == dealer {
					if len(legal.Choices) != 2 || legal.Choices[0] != "por_cima" || legal.Choices[1] != "por_baixo" {
						t.Fatalf("dealer choices = %v", legal.Choices)
					}
				} else if len(legal.Choices) != 0 {
					t.Fatalf("seat %d has dealer choices", seat)
				}
				if len(legal.Play) != 0 {
					t.Fatal("play legal before deal")
				}
			}
			// Connected human choice has no clock: even an ancient play timestamp cannot act.
			s.lastTrickAt = time.Now().Add(-24 * time.Hour)
			if err := s.Drive(); err != nil {
				t.Fatal(err)
			}
			if s.phase != "trump_choice" || s.BotTurn() {
				t.Fatal("human choice did not wait")
			}
			for _, bad := range []struct {
				seat int
				raw  string
			}{
				{(dealer + 1) % Seats, `{"trump_choice":"por_cima"}`},
				{dealer, `{"trump_choice":"other"}`},
				{dealer, `{"play":"AC"}`},
				{dealer, `{"trump_choice":"por_baixo","play":"AC"}`},
			} {
				if err := s.HandleAction(bad.seat, json.RawMessage(bad.raw)); err != nil {
					t.Fatal(err)
				}
				if s.phase != "trump_choice" {
					t.Fatal("illegal action advanced deal")
				}
			}
			if err := s.HandleAction(dealer, json.RawMessage(`{"trump_choice":"`+choice+`"}`)); err != nil {
				t.Fatal(err)
			}
			if s.phase != PhasePlaying {
				t.Fatalf("after choice phase = %s", s.phase)
			}
			for seat := 0; seat < Seats; seat++ {
				state := s.suecaStateForLocked(seat)
				if len(state.Hand) != 10 || state.TrumpCard != s.sueca.TrumpCard.String() || state.Trump == "" {
					t.Fatalf("missing dealt hand/trump: %+v", state)
				}
				raw, _ := json.Marshal(state)
				var wire map[string]any
				_ = json.Unmarshal(raw, &wire)
				// #215: the dealer now rides play snapshots too (public).
				if got, ok := wire["dealer"]; !ok || int(got.(float64)) != dealer {
					t.Fatalf("dealer must ride play snapshots as %d, got %v", dealer, got)
				}
			}
			if s.sueca.Leader != (dealer+Seats-1)%Seats {
				t.Fatal("choice changed opening leader")
			}
		})
	}
}

func TestSuecaBotChoiceAndRescue(t *testing.T) {
	for _, rescued := range []bool{false, true} {
		s := newSuecaChoiceSession(t)
		dealer := s.sueca.Dealer
		if rescued {
			s.recordRescued(dealer, "offline")
		} else {
			s.actors[dealer] = actorBot
			if err := s.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if s.phase != PhasePlaying {
			t.Fatalf("bot dealer stalled in %s (rescued=%v)", s.phase, rescued)
		}
		if s.sueca.TrumpCard != s.sueca.Hands[dealer][9] {
			t.Fatal("bot did not choose por_baixo")
		}
	}
}

func TestSuecaBotsCompleteChoiceAndHand(t *testing.T) {
	s := newSuecaChoiceSession(t)
	for seat := range s.actors {
		s.actors[seat] = actorBot
	}
	if err := s.Drive(); err != nil {
		t.Fatal(err)
	}
	if s.sueca.HandResult() == nil || len(s.sueca.Tricks) != sueca.TricksPerHand {
		t.Fatalf("bot hand stalled in %s", s.phase)
	}
	if s.phase == PhaseHandEnd {
		if err := s.playNextSuecaHand(); err != nil {
			t.Fatal(err)
		}
		if s.phase != "trump_choice" {
			t.Fatal("next hand skipped choice")
		}
		for seat := 0; seat < Seats; seat++ {
			state := s.suecaStateForLocked(seat)
			if len(state.Hand) != 0 || state.Trick != nil || state.Trump != "" || state.TrumpCard != "" {
				t.Fatalf("previous hand leaked into choice: %+v", state)
			}
		}
	}
}
