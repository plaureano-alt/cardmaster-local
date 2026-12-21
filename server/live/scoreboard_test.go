package live

import (
	"fmt"
	"testing"

	"cardmaster-local/server/protocol"
)

// TestKingScoreboardSurvivesSettlementAndResync follows real engine scores
// through a complete match. Settled totals have already been committed, so
// including the just-finished hand twice would be as wrong as omitting them.
func TestKingScoreboardSurvivesSettlementAndResync(t *testing.T) {
	s := newTestTable(t)
	if got := s.StateFor(0).Scores; got != nil {
		t.Fatalf("unstarted game invented scores: %+v", got)
	}
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for hand := 0; hand < protocol.HandsPerGame; hand++ {
		for step := 0; ; step++ {
			if step > 1000 {
				t.Fatal("hand did not settle")
			}
			phase := s.Phase()
			settled := phase == PhaseHandEnd || phase == PhaseMatchEnd
			seen[phase] = true
			points := s.table.Scores()
			totals := s.TotalBySeat()
			// sendState is also the resync sender: verify both the serialized
			// event and the independently requested full snapshot for each viewer.
			for viewer := 0; viewer < Seats; viewer++ {
				if err := s.sendState(viewer); err != nil {
					t.Fatal(err)
				}
				events := s.Events()
				var emitted protocol.State
				decode(t, events[len(events)-1].Payload, &emitted)
				for _, state := range []protocol.State{emitted, s.StateFor(viewer)} {
					if len(state.Scores) != Seats {
						t.Fatalf("hand %d phase %s viewer %d: scoreboard missing/partial: %+v", hand, phase, viewer, state.Scores)
					}
					for seat, round := range points {
						wantTotal := totals[seat]
						if !settled {
							wantTotal += round
						}
						got, ok := state.Scores[seat]
						if !ok || got.Hand != round || got.Total != wantTotal {
							t.Fatalf("hand %d phase %s viewer %d seat %d: got %+v, want round %d total %d", hand, phase, viewer, seat, got, round, wantTotal)
						}
					}
					if settled && (len(state.Hand) != 0 || state.Trick != nil) {
						t.Fatal("settled score publication exposed private cards or a live trick")
					}
				}
			}
			if settled {
				break
			}
			if err := s.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if hand < protocol.HandsPerGame-1 {
			if err := s.PlayNextHand(); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, phase := range []string{PhasePlaying, PhaseAuction, "declaration", PhaseHandEnd, PhaseMatchEnd} {
		t.Run(fmt.Sprintf("observed_%s", phase), func(t *testing.T) {
			if !seen[phase] {
				t.Fatalf("full match did not exercise %s", phase)
			}
		})
	}
}

// TestKingOpeningPlayingFramesPublishScores checks the emitted snapshots, not
// a later StateFor call: every viewer must receive totals before trick one,
// both at game start and after carrying real points into the next hand.
func TestKingOpeningPlayingFramesPublishScores(t *testing.T) {
	s := newTestTable(t)
	for hand := 0; hand < 2; hand++ {
		start := len(s.Events())
		want := append([]int(nil), s.totalBySeat...)
		var err error
		if hand == 0 {
			err = s.Begin()
		} else {
			err = s.PlayNextHand()
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(s.table.Tricks) != 0 || len(s.table.Plays) != 0 {
			t.Fatal("opening snapshots must precede every play")
		}
		seen := make(map[int]bool)
		for _, event := range s.Events()[start:] {
			if event.Type != protocol.TState || seen[event.Seat] {
				continue
			}
			var state protocol.State
			decode(t, event.Payload, &state)
			if state.Phase != PhasePlaying {
				continue
			}
			seen[event.Seat] = true
			if len(state.Scores) != Seats {
				t.Fatalf("hand %d viewer %d: opening scores = %+v", hand, event.Seat, state.Scores)
			}
			for seat := 0; seat < Seats; seat++ {
				points, ok := state.Scores[seat]
				if !ok || points.Hand != 0 || points.Total != want[seat] {
					t.Fatalf("hand %d viewer %d seat %d: got %+v, want hand 0 total %d", hand, event.Seat, seat, points, want[seat])
				}
			}
		}
		if len(seen) != Seats {
			t.Fatalf("hand %d: first playing frames for %d viewers, want %d", hand, len(seen), Seats)
		}
		if hand == 0 {
			for s.Phase() == PhasePlaying {
				if err := s.Step(); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}
