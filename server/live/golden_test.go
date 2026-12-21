// TestGoldenLadderCodes pins the assumption the table is written against: the
// ladder renders exactly the ASCII codes of the minting command.
package live

import (
	"testing"

	"cardmaster-local/server/king"
)

func TestGoldenLadderCodes(t *testing.T) {
	want := []string{"1+", "2+", "3+", "1-", "4+", "5+", "6+", "2-", "7+", "8+", "3-", "9+", "10+", "11+", "12+", "13+"}
	if len(king.Ladder) != len(want) {
		t.Fatalf("ladder has %d rungs, golden table has %d", len(king.Ladder), len(want))
	}
	for i, bid := range king.Ladder {
		if bid.String() != want[i] {
			t.Errorf("ladder[%d] = %q, want %q", i, bid.String(), want[i])
		}
	}
}
