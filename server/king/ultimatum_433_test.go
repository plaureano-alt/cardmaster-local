package king

import (
	"bytes"
	"encoding/gob"
	"testing"
)

func ultimatum433(t *testing.T) *Auction {
	t.Helper()
	a := NewAuction(0)
	if err := a.Place(1, Bid{4, Up}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []int{2, 3} {
		if err := a.PassBid(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.EightOrNulos(); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestEightOrNulos433(t *testing.T) {
	for _, bid := range Ladder {
		a := ultimatum433(t)
		if got, want := a.BidAccepted(1, bid), bid.Direction == Up && bid.Tricks >= 8; got != want {
			t.Errorf("%s accepted=%v want=%v", bid, got, want)
		}
	}
	a := ultimatum433(t)
	if a.Current() != 1 || a.Closed() || !a.EightOrNulosPending {
		t.Fatal("missing ultimatum turn")
	}
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(a); err != nil {
		t.Fatal(err)
	}
	var restored Auction
	if err := gob.NewDecoder(&buf).Decode(&restored); err != nil {
		t.Fatal(err)
	}
	if !restored.EightOrNulosPending || restored.Current() != 1 {
		t.Fatal("lost pending ultimatum")
	}
	if err := restored.PassBid(1); err != nil {
		t.Fatal(err)
	}
	if !restored.Settled() || restored.EightOrNulosPending {
		t.Fatal("refusal must settle immediately")
	}
	result, err := restored.Settle(0, false, true)
	if err != nil || result.Owner != 0 || result.Buyer != nil || result.Bid != nil {
		t.Fatalf("not free nulos: %+v %v", result, err)
	}
	a = ultimatum433(t)
	if err := a.Place(1, Bid{8, Up}); err != nil {
		t.Fatal(err)
	}
	if !a.EightPlusOffered || a.EightOrNulosPending || !a.Closed() {
		t.Fatal("8+ must restore owner closing")
	}
	if err := a.EightOrNulos(); err == nil {
		t.Fatal("ultimatum after 8+")
	}
	if err := NewAuction(0).EightOrNulos(); err == nil {
		t.Fatal("ultimatum before closing")
	}
}

// Every owner uses clockwise order, and the ultimatum retains the price floor
// even when the standing negative bid is worth more than eight positive tricks.
func TestEightOrNulosClockwiseAndFloor433(t *testing.T) {
	for owner := 0; owner < NSeats; owner++ {
		for _, floor := range []Bid{{4, Up}, {7, Up}, {3, Down}} {
			a := NewAuction(owner)
			bidder := (owner + 2) % NSeats
			if err := a.Place(bidder, floor); err != nil {
				t.Fatal(err)
			}
			for _, seat := range a.Bidders {
				if seat != bidder {
					if err := a.PassBid(seat); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := a.EightOrNulos(); err != nil {
				t.Fatal(err)
			}
			if a.Current() != bidder || a.BidAccepted(owner, MaxBid) {
				t.Fatalf("owner %d: wrong ultimatum speaker %d", owner, a.Current())
			}
			for _, bid := range Ladder {
				want := bid.Direction == Up && bid.Tricks >= 8 && Outranks(bid, floor)
				if a.BidAccepted(bidder, bid) != want {
					t.Errorf("owner %d, floor %s: acceptance of %s must be %v", owner, floor, bid, want)
				}
			}
			if err := a.PassBid(bidder); err != nil {
				t.Fatal(err)
			}
			result, err := a.Settle(owner, false, true)
			if err != nil || result.Owner != owner || result.Buyer != nil || result.Bid != nil {
				t.Fatalf("owner %d: mandatory nulos = %+v, %v", owner, result, err)
			}
			if a.CanEightOrNulos() || a.Curto() == nil || a.PassBid(bidder) == nil {
				t.Fatal("mandatory nulos must be terminal")
			}
		}
	}
}
