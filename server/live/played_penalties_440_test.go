package live

import (
	"encoding/json"
	"reflect"
	"testing"

	"cardmaster-local/server/king"
)

// Reconnects use stateForLocked: only finished tricks and current public plays
// may contribute, never a target still in any player's private hand.
func TestPlayedPenalties440(t *testing.T) {
	cards := func(tokens ...string) []king.Card {
		out := make([]king.Card, 0, len(tokens))
		for _, token := range tokens {
			card, err := king.ParseCard(token)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, card)
		}
		return out
	}
	for _, tc := range []struct {
		contract king.Contract
		want     []string
	}{
		{king.NoHearts, []string{"2H", "QH", "KH"}},
		{king.NoQueens, []string{"QH", "QS"}},
		{king.NoKingsJacks, []string{"JC", "KH", "KD"}},
		{king.NoTricks, nil}, {king.NoKingOfHearts, nil},
		{king.LastTwoTricks, nil}, {king.FestaUp, nil},
		{king.FestaDown, nil}, {king.FestaNoTrump, nil},
	} {
		t.Run(string(tc.contract), func(t *testing.T) {
			s := silentPrice(t, "2+")
			s.table.Contract = tc.contract
			s.table.Tricks = []king.Trick{{Winner: 1, Plays: cards("2H", "QH", "JC", "4S")}}
			s.table.Plays = cards("KH", "QS", "KD")
			for seat := range s.table.Hands {
				// Different unseen targets deliberately remain in EVERY hand.
				s.table.Hands[seat] = cards("AH", "QD", "JS", "KS")
			}
			for _, phase := range []string{PhasePlaying, PhaseAuction, "declaration", PhaseHandEnd, PhaseMatchEnd} {
				s.phase = phase
				for seat := 0; seat < Seats; seat++ {
					state := s.stateForLocked(seat)
					want := tc.want
					if phase != PhasePlaying {
						want = nil
					}
					if !reflect.DeepEqual(state.PlayedPenalties, want) {
						t.Fatalf("%s seat %d: got %v, want %v", phase, seat, state.PlayedPenalties, want)
					}
					data, err := json.Marshal(state)
					if err != nil {
						t.Fatal(err)
					}
					var wire map[string]any
					if err := json.Unmarshal(data, &wire); err != nil {
						t.Fatal(err)
					}
					if _, present := wire["played_penalties"]; present != (len(want) > 0) {
						t.Fatalf("unexpected wire field: %s", data)
					}
				}
			}
			s.phase = PhasePlaying
			s.table.Tricks, s.table.Plays = nil, nil
			if got := s.stateForLocked(0).PlayedPenalties; len(got) != 0 {
				t.Fatalf("unplayed targets leaked at round start: %v", got)
			}
		})
	}
}
