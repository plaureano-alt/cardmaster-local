package king

import (
	"fmt"
	"testing"
)

// declarationTable closes an actual auction; it never pre-fills a declaration.
func declarationTable(t *testing.T, sold bool, choice, bid string) *Table {
	t.Helper()
	table := &Table{}
	if err := table.SetupAuction(0, nil); err != nil {
		t.Fatal(err)
	}
	if sold {
		parsed, err := ParseBid(bid)
		if err != nil {
			t.Fatal(err)
		}
		if err := table.Auction.Place(1, parsed); err != nil {
			t.Fatal(err)
		}
	}
	for !table.Auction.Closed() {
		if err := table.Auction.PassBid(table.Auction.Current()); err != nil {
			t.Fatal(err)
		}
	}
	if !sold {
		exhaustAuctionOffers(t, table.Auction)
	}
	raw := fmt.Sprintf(`{"owner":0,"buyer":null,"bid":null,"dono_choice":%q}`, choice)
	if sold {
		raw = fmt.Sprintf(`{"owner":1,"buyer":1,"bid":%q,"dono_choice":"accept"}`, bid)
	}
	if err := table.ExpectAuctionClosed(mustStep(t, "expect_auction_closed", 0, raw)); err != nil {
		t.Fatal(err)
	}
	return table
}

func TestBuyerDeclaresTrumpOrNoTrump(t *testing.T) {
	for _, payload := range []string{`{"trump":"C"}`, `{"trump":"D"}`, `{"trump":"hearts"}`, `{"trump":"S"}`, `{"trump":null,"first_leader":"self"}`} {
		t.Run(payload, func(t *testing.T) {
			table := declarationTable(t, true, "accept", "2+")
			if err := table.SetTrump(mustStep(t, "set_trump", 0, payload)); err == nil {
				t.Fatal("wrong seat accepted")
			}
			step := mustStep(t, "set_trump", 1, payload)
			if err := table.SetTrump(step); err != nil {
				t.Fatal(err)
			}
			if !table.TrumpDeclared {
				t.Fatal("declaration not recorded")
			}
			if err := table.SetTrump(step); err == nil {
				t.Fatal("second declaration accepted")
			}
			late := declarationTable(t, true, "accept", "2+")
			late.Plays = []Card{{Suit: Clubs, Rank: Ace}}
			if err := late.SetTrump(step); err == nil {
				t.Fatal("declaration after first card accepted")
			}
		})
	}
}

func TestBidLessCloseCartearMayDeclareNoTrump(t *testing.T) {
	table := declarationTable(t, false, "cartear", "")
	if err := table.SetTrump(mustStep(t, "set_trump", 0, `{"trump":null,"first_leader":"left"}`)); err != nil {
		t.Fatal(err)
	}
	if table.Contract != FestaNoTrump || table.Trump != nil || !table.TrumpDeclared {
		t.Fatalf("cartear no trump: %+v", table)
	}
}

func TestNoTrumpDeclarationNamesOpeningLeader(t *testing.T) {
	for _, sold := range []bool{false, true} {
		for _, leader := range []string{"self", "left"} {
			t.Run(fmt.Sprintf("sold=%v/%s", sold, leader), func(t *testing.T) {
				table := declarationTable(t, sold, "cartear", "9+")
				seat := 0
				if sold {
					seat = 1
				}
				if err := table.SetTrump(mustStep(t, "set_trump", seat, `{"trump":"H","first_leader":"self"}`)); err == nil {
					t.Fatal("suited leader choice accepted")
				}
				for _, bad := range []string{`{"trump":null}`, `{"trump":null,"first_leader":"right"}`, `{"trump":"bogus"}`} {
					if err := table.SetTrump(mustStep(t, "set_trump", seat, bad)); err == nil {
						t.Fatalf("accepted %s", bad)
					}
				}
				payload := fmt.Sprintf(`{"trump":null,"first_leader":%q}`, leader)
				if err := table.SetTrump(mustStep(t, "set_trump", seat, payload)); err != nil {
					t.Fatal(err)
				}
				want := seat
				if leader == "left" {
					want = (seat + 1) % NSeats
				}
				if table.Leader != want || table.AuctionResult.FirstLeader == nil || table.AuctionResult.OpeningLeader(table.Contract) != want {
					t.Fatalf("leader=%d want %d", table.Leader, want)
				}
			})
		}
	}
}

func TestNulosAndFrustradoDeclareNothing(t *testing.T) {
	for _, tc := range []struct {
		sold        bool
		choice, bid string
		contract    Contract
	}{
		{true, "accept", "2-", FestaDown}, {false, "nulos", "", FestaDown}, {false, "frustrado", "", Frustrado},
	} {
		table := declarationTable(t, tc.sold, tc.choice, tc.bid)
		seat := table.AuctionResult.Owner
		if table.Contract != tc.contract || table.Trump != nil || table.AuctionResult.FirstLeader != nil {
			t.Fatal("negative acquired a declaration")
		}
		// Corpus schema-v0 keeps its historical null confirmation step. It is not
		// a suit/leader choice and live never offers a declaration for these hands.
		if table.TrumpDeclared {
			t.Fatal("corpus confirmation semantics changed")
		}
		if err := table.SetTrump(mustStep(t, "set_trump", seat, `{"trump":null,"first_leader":"self"}`)); err == nil {
			t.Fatal("negative chose leader")
		}
		if err := table.SetTrump(mustStep(t, "set_trump", seat, `{"trump":"C"}`)); err == nil {
			t.Fatal("negative chose suit")
		}
		if err := table.SetTrump(mustStep(t, "set_trump", seat, `{"trump":null}`)); err != nil {
			t.Fatal(err)
		}
		if !table.TrumpDeclared || table.AuctionResult.OpeningLeader(table.Contract) != (seat+1)%NSeats {
			t.Fatal("negative confirmation/opener changed")
		}
	}
}
