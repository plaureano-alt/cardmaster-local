package king

import (
	"fmt"
	"reflect"
	"testing"
)

// paymentTable isolates settlement from card policy; every hand has 13 tricks.
func paymentTable(contract Contract, bid Bid, beneficiado, buyer int, made [NSeats]int) *Table {
	table := &Table{
		Contract: contract, Beneficiado: beneficiado,
		AuctionResult: &AuctionResult{Owner: buyer, Buyer: &buyer, Bid: &bid},
	}
	for seat, count := range made {
		for i := 0; i < count; i++ {
			table.Tricks = append(table.Tricks, Trick{Winner: seat})
		}
	}
	return table
}

func TestBoughtFourPlusBuyerPaysFullPriceRegardlessOfTricks(t *testing.T) {
	for _, tc := range []struct{ tricks, want int }{{0, -100}, {2, -50}, {4, 0}} {
		t.Run(fmt.Sprint(tc.tricks), func(t *testing.T) {
			table := paymentTable(FestaUp, Bid{4, Up}, 0, 1, [NSeats]int{0, tc.tricks, 13 - tc.tricks, 0})
			if got := table.Scores()[1]; got != tc.want {
				t.Fatalf("buyer with %d tricks = %d, want %d", tc.tricks, got, tc.want)
			}
		})
	}
}

func TestBidPriceGoesToBeneficiaryOnly(t *testing.T) {
	for beneficiado := 0; beneficiado < NSeats; beneficiado++ {
		for buyer := 0; buyer < NSeats; buyer++ {
			if buyer == beneficiado {
				continue
			}
			for _, contract := range []Contract{FestaUp, FestaNoTrump} {
				made := [NSeats]int{1, 2, 4, 6}
				table := paymentTable(contract, Bid{4, Up}, beneficiado, buyer, made)
				scores := table.Scores()
				for seat, count := range made {
					want := 25 * count
					if seat == buyer {
						want -= 100
					}
					if seat == beneficiado {
						want += 100
					}
					if scores[seat] != want {
						t.Fatalf("dono=%d buyer=%d seat=%d: %d, want %d", beneficiado, buyer, seat, scores[seat], want)
					}
				}
			}
		}
	}
}

func TestNulosBoughtAtTwoBasesAre175And475(t *testing.T) {
	for _, made := range [][NSeats]int{{0, 0, 0, 13}, {1, 2, 4, 6}, {4, 4, 3, 2}} {
		table := paymentTable(FestaDown, Bid{2, Down}, 0, 1, made)
		for seat, base := range []int{475, 175, 325, 325} {
			if got, want := table.Scores()[seat], base-75*made[seat]; got != want {
				t.Fatalf("made=%v seat=%d: %d, want %d", made, seat, got, want)
			}
		}
	}
}

func TestNulosPriceTableSeventyFivePerUnit(t *testing.T) {
	for i, price := range []int{75, 150, 225} {
		table := paymentTable(FestaDown, Bid{i + 1, Down}, 0, 1, [NSeats]int{0, 0, 0, 13})
		if got := table.Scores(); got[0] != 325+price || got[1] != 325-price {
			t.Fatalf("%d nulos price %d: %v", i+1, price, got)
		}
	}
}

func TestPositivePriceTableTwentyFivePerUnit(t *testing.T) {
	for i, price := range []int{25, 50, 75, 100, 125, 150, 175, 200} {
		table := paymentTable(FestaUp, Bid{i + 1, Up}, 0, 1, [NSeats]int{0, 0, 0, 13})
		if got := table.Scores(); got[0] != price || got[1] != -price {
			t.Fatalf("%d+ price %d: %v", i+1, price, got)
		}
	}
}

func TestBuyerMayFinishNegativeNoCap(t *testing.T) {
	table := paymentTable(FestaDown, Bid{2, Down}, 0, 1, [NSeats]int{0, 13, 0, 0})
	if got, want := table.Scores(), []int{475, -800, 325, 325}; !reflect.DeepEqual(got, want) {
		t.Fatalf("negative base still pays full 150: %v, want %v", got, want)
	}
}

func TestFrustratedAuctionHasNoTransfer(t *testing.T) {
	// TODO(#115): confirm the §7.4 assumption: beneficiado refuses/keeps => no transfer.
	auction := NewAuction(0)
	if err := auction.Place(1, Bid{4, Up}); err != nil {
		t.Fatal(err)
	}
	exhaustAuctionOffers(t, auction)
	result, err := auction.Settle(0, false, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, contract := range []Contract{FestaUp, FestaDown} {
		table := paymentTable(contract, Bid{4, Up}, 0, 1, [NSeats]int{1, 2, 4, 6})
		table.Auction, table.AuctionResult = auction, &result
		got := table.Scores()
		table.Auction, table.AuctionResult = nil, nil
		if want := table.Scores(); !reflect.DeepEqual(got, want) {
			t.Fatalf("refused auction: %v, want %v", got, want)
		}
	}
}

func TestPaymentAppliesExactlyOncePerHand(t *testing.T) {
	for hand := 0; hand < 2; hand++ {
		table := paymentTable(FestaUp, Bid{4, Up}, 0, 1, [NSeats]int{1, 2, 4, 6})
		want := []int{125, -50, 100, 150}
		for read := 0; read < 3; read++ {
			if got := table.Scores(); !reflect.DeepEqual(got, want) {
				t.Fatalf("before settle: %v", got)
			}
		}
		if err := table.SettleLive(); err != nil {
			t.Fatal(err)
		}
		if got := table.Scores(); !reflect.DeepEqual(got, want) {
			t.Fatalf("after settle: %v", got)
		}
		if err := table.SettleLive(); err == nil {
			t.Fatal("double settlement accepted")
		}
	}
}
