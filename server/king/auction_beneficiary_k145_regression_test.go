package king

import (
	"maps"
	"reflect"
	"testing"
)

// #145: even the first beneficiary decision is not permission to take the hand.
func TestK145StandingBidCannotBeInterrupted(t *testing.T) {
	for _, nulos := range []bool{false, true} {
		a := NewAuction(0)
		if err := a.Place(1, Bid{3, Up}); err != nil {
			t.Fatal(err)
		}
		for _, seat := range []int{2, 3} {
			if err := a.PassBid(seat); err != nil {
				t.Fatal(err)
			}
		}
		before := *a
		before.Passed = maps.Clone(a.Passed)
		if _, err := a.Settle(0, false, nulos); err == nil {
			t.Fatalf("beneficiary interrupted a standing 3+ (nulos=%v)", nulos)
		}
		if !reflect.DeepEqual(before, *a) {
			t.Fatal("rejected beneficiary play changed auction state")
		}
		if err := a.Curto(); err != nil {
			t.Fatal(err)
		}
		if err := a.Place(1, Bid{4, Up}); err != nil {
			t.Fatalf("rejected beneficiary play must leave bidder free to raise: %v", err)
		}
	}
}
