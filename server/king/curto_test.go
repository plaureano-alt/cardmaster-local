package king

import "testing"

func TestCurtoReopensAuctionAtFirstActiveSeat(t *testing.T) {
	for beneficiado := 0; beneficiado < NSeats; beneficiado++ {
		a := NewAuction(beneficiado)
		first, leader, last := (beneficiado+1)%NSeats, (beneficiado+2)%NSeats, (beneficiado+3)%NSeats
		if err := a.PassBid(first); err != nil {
			t.Fatal(err)
		}
		floor := mustBid(t, "5+")
		if err := a.Place(leader, floor); err != nil {
			t.Fatal(err)
		}
		if err := a.PassBid(last); err != nil {
			t.Fatal(err)
		}
		if !a.Closed() || a.Settled() {
			t.Fatal("silence and settlement were conflated")
		}
		if err := a.Curto(); err != nil {
			t.Fatal(err)
		}
		if a.Current() != leader || a.Closed() || *a.Best != floor || *a.Leader != leader {
			t.Fatalf("dono %d: cursor=%d best=%v leader=%v", beneficiado, a.Current(), a.Best, a.Leader)
		}
		for _, bid := range Ladder {
			want := bid.Points() > floor.Points()
			if a.BidAccepted(leader, bid) != want || a.BidAccepted(first, bid) || a.BidAccepted(last, bid) {
				t.Fatalf("curto floor or pass lockout violated by %s", bid)
			}
		}
		if err := a.Place(leader, floor); err == nil {
			t.Fatal("leader reasserted his own price")
		}
		if err := a.Place(leader, mustBid(t, "6+")); err != nil {
			t.Fatal(err)
		}
		if !a.Closed() {
			t.Fatal("sole bidder's raise did not return voice to beneficiado")
		}
		if err := a.Curto(); err != nil {
			t.Fatal(err)
		}
		if err := a.PassBid(leader); err != nil {
			t.Fatal(err)
		}
		if !a.Closed() || len(a.Active()) != 0 || a.Best.String() != "6+" {
			t.Fatal("last pass must close, preserving the standing price")
		}
	}
}

func TestCurtoIsUnboundedButTerminates(t *testing.T) {
	a := NewAuction(0)
	if err := a.Curto(); err == nil {
		t.Fatal("curto without an offer")
	}
	if err := a.Place(1, mustBid(t, "1+")); err != nil {
		t.Fatal(err)
	}
	for _, seat := range []int{2, 3} {
		if err := a.PassBid(seat); err != nil {
			t.Fatal(err)
		}
	}
	// Every response either strictly raises on the finite ladder, or removes
	// a bidder forever. Thus at most len(Ladder)+3 bidder responses after
	// curtos, even for a beneficiado who never accepts. There is no arbitrary cap.
	const passBudget = NSeats - 1
	bound := len(Ladder) + passBudget
	curtos := 0
	for len(a.Active()) > 0 {
		if err := a.Curto(); err != nil {
			t.Fatal(err)
		}
		curtos++
		if curtos > bound {
			t.Fatalf("livelock: more than %d responses", bound)
		}
		seat := a.Current()
		raised := false
		for _, bid := range Ladder {
			if a.BidAccepted(seat, bid) {
				before := a.Best.Points()
				if err := a.Place(seat, bid); err != nil {
					t.Fatal(err)
				}
				if a.Best.Points() <= before {
					t.Fatal("raise did not consume a strictly higher price")
				}
				raised = true
				break
			}
		}
		if !raised {
			if *a.Best != MaxBid {
				t.Fatal("stopped below 13+")
			}
			if err := a.PassBid(seat); err != nil {
				t.Fatal(err)
			}
		}
	}
	if curtos < 10 || !a.Closed() || a.Settled() || a.Best.String() != "13+" {
		t.Fatalf("premature limit: %d curtos, best=%v", curtos, a.Best)
	}
	if err := a.Curto(); err == nil {
		t.Fatal("no active bidder can be asked to raise")
	}
	if _, err := a.Settle(0, false, false); err != nil {
		t.Fatal(err)
	}
	if err := a.Curto(); err == nil {
		t.Fatal("settled auction reopened")
	}
}
