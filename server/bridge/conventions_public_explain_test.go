package bridge

import (
	"reflect"
	"testing"
)

func publicCalls(t *testing.T, codes ...string) []Call {
	t.Helper()
	out := make([]Call, 0, len(codes))
	for _, c := range codes {
		if c == "P" {
			out = append(out, PassCall)
			continue
		}
		call, err := ParseCall(c)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, call)
	}
	return out
}

func TestExplainPublicCallMapsKnownProfile(t *testing.T) {
	cases := []struct {
		dealer Player
		calls  []string
		seat   Player
		cand   string
		want   string
	}{
		{North, nil, North, "1NT", "natural"},
		{North, nil, North, "2C", "strong-2c"},
		{North, []string{"1NT", "P"}, South, "2C", "stayman"},
		{North, []string{"1H", "P"}, South, "2NT", "jacoby-2nt"},
	}
	for _, c := range cases {
		e, ok := ExplainPublicCall(c.dealer, publicCalls(t, c.calls...), c.seat, publicCalls(t, c.cand)[0], ProfileBBO2Over1SAYC)
		if !ok || e.ConventionID != c.want || e.MeaningKey == "" || e.Tags == nil {
			t.Errorf("%v %s: got %+v ok=%v, want convention %s", c.calls, c.cand, e, ok, c.want)
		}
	}
}

func TestExplainPublicCallHonestNoData(t *testing.T) {
	one := publicCalls(t, "1NT")[0]
	for _, profile := range []string{"", "unknown", "BBO-2OVER1-SAYC", "acol"} {
		if e, ok := ExplainPublicCall(North, nil, North, one, profile); ok || !reflect.DeepEqual(e, CallExplanation{}) {
			t.Errorf("profile %q fabricated %+v", profile, e)
		}
	}
	// Not the seat's turn: the auction is inconsistent, so nothing is claimed.
	if e, ok := ExplainPublicCall(North, nil, East, one, ProfileBBO2Over1SAYC); ok || e.MeaningKey != "" {
		t.Errorf("off-turn seat explained: %+v", e)
	}
	if _, ok := ExplainPublicCall(Player(9), nil, North, one, ProfileBBO2Over1SAYC); ok {
		t.Error("invalid dealer explained")
	}
}

// TestExplainPublicCallIsHandBlind pins zero-leak: the function takes no hand,
// so deals are irrelevant; the explanation is a pure function of the public
// auction and profile, identical across repeated calls and across boards.
func TestExplainPublicCallIsHandBlind(t *testing.T) {
	calls := publicCalls(t, "1H", "P")
	cand := publicCalls(t, "3H")[0]
	want, ok := ExplainPublicCall(North, calls, South, cand, ProfileBBO2Over1SAYC)
	if !ok {
		t.Fatal("expected a meaning")
	}
	for seed := int64(0); seed < 20; seed++ {
		_ = Deal(seed, int(seed)) // private hands exist elsewhere and cannot reach the call
		got, ok := ExplainPublicCall(North, calls, South, cand, ProfileBBO2Over1SAYC)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: explanation changed: %+v vs %+v", seed, got, want)
		}
	}
	if want.ConventionID != "limit-raise" {
		t.Errorf("3H over 1H = %+v", want)
	}
}
