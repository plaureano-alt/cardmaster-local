package king

import (
	"reflect"
	"testing"
)

// exhaustAuctionOffers preserves standing-price history while asking all
// remaining bidders for more and recording their passes before a retake.
func exhaustAuctionOffers(t *testing.T, a *Auction) {
	t.Helper()
	for len(a.Active()) > 0 {
		if a.Closed() && a.Best != nil {
			if err := a.Curto(); err != nil {
				t.Fatal(err)
			}
		}
		seat := a.Current()
		if err := a.PassBid(seat); err != nil {
			t.Fatal(err)
		}
	}
}

// #145 / #139 comments 1628-1629: a sole standing 3+ bidder must
// retain the opportunity to raise before the beneficiary can play.
func TestBeneficiaryCannotPlayWhileOffersRemain(t *testing.T) {
	for _, nulos := range []bool{false, true} {
		name := "positive"
		if nulos {
			name = "nulos"
		}
		t.Run(name, func(t *testing.T) {
			a := NewAuction(0)
			if err := a.Place(1, Bid{3, Up}); err != nil {
				t.Fatal(err)
			}
			for _, seat := range []int{2, 3} {
				if err := a.PassBid(seat); err != nil {
					t.Fatal(err)
				}
			}
			for tricks := 3; tricks <= 8; tricks++ {
				before := *a
				if _, err := a.Settle(0, false, nulos); err == nil {
					t.Fatalf("beneficiary started play over standing %d+ before bidder passed", tricks)
				}
				if !reflect.DeepEqual(before, *a) {
					t.Fatal("rejected play mutated the auction")
				}
				if err := a.Curto(); err != nil {
					t.Fatal(err)
				}
				if tricks < 8 {
					if err := a.Place(1, Bid{tricks + 1, Up}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := a.PassBid(1); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Settle(0, false, true); err == nil {
				t.Fatal("8+ must still prohibit nulos after offers run out")
			}
			result, err := a.Settle(0, false, false)
			if err != nil || result.Owner != 0 || result.Buyer != nil {
				t.Fatalf("beneficiary must be allowed positive play after offers run out: %+v, %v", result, err)
			}
		})
	}
}
