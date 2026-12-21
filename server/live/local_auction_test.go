
package live

import (
	"reflect"
	"testing"

	"cardmaster-local/server/protocol"
)

func TestLocalAuctionHistorySurvivesStateSnapshots(t *testing.T) {
	s := beginAtAuctionHand(t)
	bidder := s.table.Auction.Current()
	if err := s.applyBidLocked(bidder, "1+"); err != nil {
		t.Fatal(err)
	}
	passer := s.table.Auction.Current()
	if err := s.applyPassLocked(passer); err != nil {
		t.Fatal(err)
	}
	want := []protocol.AuctionSpeech{{Seat: bidder, Bid: "1+"}, {Seat: passer, Passed: true}}
	for seat := 0; seat < Seats; seat++ {
		state := s.StateFor(seat)
		if state.Auction == nil || !reflect.DeepEqual(state.Auction.History, want) {
			t.Fatalf("seat %d history = %+v, want %+v", seat, state.Auction, want)
		}
	}
}
