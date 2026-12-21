package king

import "testing"

// This three-card ending changes when later actors optimize their own match
// utility. The same search cache must not reuse the point-only continuation.
func TestOrlaMatchSearch(t *testing.T) {
	s := orlaState{
		hands:     [4]uint64{140737622704128, 549756080128, 2105856, 17246978304},
		kind:      FestaUp,
		trump:     0,
		completed: 10,
		scores:    [4]int16{100, 100, 25, 50},
	}
	o := orlaObservation{hasContext: true, handIndex: 9, priorTotals: [4]int{-135, 45, -30, 100}}
	for _, disableTT := range []bool{false, true} {
		q := &orlaSearch{disableTT: disableTT}
		plain, ok := q.solve(s)
		if !ok || plain != (orlaOutcome{100, 125, 50, 75}) {
			t.Fatalf("point search (TT disabled %t): %v %t", disableTT, plain, ok)
		}
		q.utility = &o
		match, ok := q.solve(s)
		if !ok || match != (orlaOutcome{125, 125, 50, 50}) {
			t.Fatalf("match search (TT disabled %t): %v %t", disableTT, match, ok)
		}
		q.utility = nil
		again, ok := q.solve(s)
		if !ok || again != plain {
			t.Fatalf("point search after match search: %v %t", again, ok)
		}
	}
}
