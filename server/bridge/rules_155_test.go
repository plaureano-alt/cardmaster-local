package bridge

import "testing"

// TestAuctionMaximum319Calls constructs the exact WBF legal maximum, not just
// a long auction: 3 opening passes + 35*(bid P P X P P XX P P) + 1 final pass.
func TestAuctionMaximum319Calls(t *testing.T) {
	for dealer := North; dealer <= West; dealer++ {
		t.Run(dealer.String(), func(t *testing.T) {
			a := NewAuction(dealer)
			calls := 0
			makeCall := func(c Call) {
				t.Helper()
				if a.Closed() {
					t.Fatalf("auction closed early after %d calls", calls)
				}
				if err := a.Make(c); err != nil {
					t.Fatalf("call %d (%s by %s): %v", calls+1, c, a.Turn(), err)
				}
				calls++
			}

			for i := 0; i < 3; i++ {
				makeCall(PassCall)
			}
			for level := 1; level <= 7; level++ {
				for suit := Clubs; suit <= NoTrump; suit++ {
					// Two passes before X and XX preserve the right side's turn;
					// a third pass would close the auction, so the next bid follows.
					for _, c := range []Call{
						BidCall(level, suit), PassCall, PassCall,
						DoubleCall, PassCall, PassCall,
						RedoubleCall, PassCall, PassCall,
					} {
						makeCall(c)
					}
				}
			}
			if calls != 318 || a.Closed() {
				t.Fatalf("want open auction at 318 calls, got %d (closed=%v)", calls, a.Closed())
			}
			makeCall(PassCall)
			if calls != 319 || len(a.Calls()) != 319 || !a.Closed() || a.PassedOut() {
				t.Fatalf("want closed 319-call contract auction, got %d (closed=%v)", calls, a.Closed())
			}
			c, ok := a.Contract()
			if !ok || c.Level != 7 || c.Suit != NoTrump || c.Doubled != RedoubledXX {
				t.Fatalf("want 7NTXX, got %+v (contract=%v)", c, ok)
			}
			if len(a.LegalCalls()) != 0 {
				t.Fatal("closed auction still offers legal calls")
			}
			if err := a.Make(PassCall); err == nil || len(a.Calls()) != 319 {
				t.Fatal("closed auction must reject a 320th call without changing history")
			}
		})
	}
}
