package king

import (
	"reflect"
	"testing"
)

func TestLastTwoTricksScoresByCompletedTrick(t *testing.T) {
	for _, tc := range []struct {
		name           string
		lastTwoWinners [2]int
	}{
		{"different winners", [2]int{1, 3}},
		{"same winner", [2]int{2, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			table := &Table{Contract: LastTwoTricks}
			want := make([]int, NSeats)
			for trick := 1; trick <= 13; trick++ {
				winner := (trick - 1) % NSeats
				if trick >= 12 {
					winner = tc.lastTwoWinners[trick-12]
					want[winner] -= 90
				}
				table.Tricks = append(table.Tricks, Trick{Winner: winner})
				if got := table.Scores(); !reflect.DeepEqual(got, want) {
					t.Fatalf("after trick %d: Scores() = %v, want %v", trick, got, want)
				}
			}
		})
	}
}
