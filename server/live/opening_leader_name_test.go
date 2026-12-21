package live

import (
	"fmt"
	"testing"
)

// openingLeaderAnnounced is the name the opening-leader message shows for one
// viewer: the display name looked up from that viewer's own snapshot at the
// published first_leader seat. It is exactly what the client interpolates, so
// the test pins the wire facts and not a private session field.
func openingLeaderAnnounced(t *testing.T, s *Session, viewer int) string {
	t.Helper()
	state := s.StateFor(viewer)
	if state.FirstLeader == nil {
		t.Fatalf("viewer %d: playing snapshot publishes no first_leader", viewer)
	}
	seat := *state.FirstLeader
	if seat < 0 || seat >= Seats {
		t.Fatalf("viewer %d: first_leader %d is not a seat", viewer, seat)
	}
	return state.Names[seatKey(seat)]
}

// TestOpeningLeaderNameIsTheSeatThatLeads reproduces #304 (source #146, Paulo):
// the opening message named "Marvin" when another player led. For every hand,
// dealer rotation and viewer, the name announced as opening leader must be the
// display name of the seat that really leads trick 1.
func TestOpeningLeaderNameIsTheSeatThatLeads(t *testing.T) {
	for hand := 0; hand < 6; hand++ {
		for base := 0; base < Seats; base++ {
			t.Run(fmt.Sprintf("hand%d/base%d", hand, base), func(t *testing.T) {
				s := newTestTable(t)
				// Give every seat a distinct, recognisable display name so a
				// wrong seat index shows up as a wrong NAME (not just a number).
				for seat := 0; seat < Seats; seat++ {
					if _, err := s.SetNick(seat, fmt.Sprintf("Player%d", seat)); err != nil {
						t.Fatal(err)
					}
				}
				s.hand = hand - 1
				if err := s.BeginAt(base); err != nil {
					t.Fatal(err)
				}
				lead := s.table.Leader
				want := fmt.Sprintf("Player%d", lead)
				for viewer := 0; viewer < Seats; viewer++ {
					if got := openingLeaderAnnounced(t, s, viewer); got != want {
						t.Errorf("viewer %d: opening leader announced %q, want %q (seat %d leads trick 1)",
							viewer, got, want, lead)
					}
				}
			})
		}
	}
}
