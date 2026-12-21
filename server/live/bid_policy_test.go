package live

import (
	"encoding/json"
	"reflect"
	"testing"

	"cardmaster-local/server/king"
)

func TestBotViewExposesBidEvaluation(t *testing.T) {
	s := beginAtAuctionHand(t)
	for seat := 0; seat < Seats; seat++ {
		view, err := s.buildBotView(seat)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := view["bid_evaluation"].(king.BidEvaluation)
		want := king.EvaluateBids(s.table.Hands[seat], king.DefaultBidPolicyWeights())
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("seat %d view differs from pure evaluator: %+v", seat, view)
		}
		// Learning consumers get all candidate tricks and rung nets, including
		// unaffordable rungs; the wire protocol's state is unchanged.
		raw, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		e := decoded["bid_evaluation"].(map[string]any)
		if len(e["candidates"].([]any)) != 6 || len(e["rungs"].([]any)) != len(king.Ladder) || e["weights"] == nil {
			t.Fatalf("incomplete learning view: %s", raw)
		}
		for _, item := range e["candidates"].([]any) {
			if item.(map[string]any)["tricks"] == nil {
				t.Fatal("candidate is missing its trick estimate")
			}
		}
		for _, item := range e["rungs"].([]any) {
			if item.(map[string]any)["net"] == nil {
				t.Fatal("rung is missing its net estimate")
			}
		}
		// Alter a different seat's hand: this seat's predictions cannot change.
		other := (seat + 1) % Seats
		saved := s.table.Hands[other]
		s.table.Hands[other] = nil
		next, err := s.buildBotView(seat)
		s.table.Hands[other] = saved
		if err != nil || !reflect.DeepEqual(next["bid_evaluation"], got) {
			t.Fatalf("seat %d evaluation depends on hidden cards: %v", seat, err)
		}
	}
	s.table.Auction.EightPlusOffered = true
	view, err := s.buildBotView(0)
	if err != nil || view["auction"].(map[string]any)["eight_plus_offered"] != true {
		t.Fatalf("view omits the historical 8+ gate: %v, %v", view, err)
	}
}
