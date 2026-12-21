package bridge

import (
	"reflect"
	"strings"
	"testing"
)

// Robin's 2026-12-09 BBO audit: all 39 prefixes, exact wire hands and calls.
var bboConventionCases = []struct {
	name, hand    string
	calls         []string
	vul           Vul
	want, meaning string
}{
	{"minor-open-44-minors", "KS 8S 4S QH 6H AD JD 9D 4D KC TC 7C 2C", nil, VulNone, "1D", "natural"},
	{"minor-open-4432", "AS QS 8S 4S KH JH 7H 2H QD 6D 3D 9C 5C", nil, VulNone, "1D", "natural"},
	{"1nt-open-with-5-major", "KS 9S 4S AH QH 8H 5H 2H KD JD 4D QC 7C", nil, VulNone, "1NT", "natural"},
	{"2nt-open-20-balanced", "AS KS 8S 4S KH JH 6H KD QD 5D AC 9C 3C", nil, VulNone, "2NT", "natural"},
	{"1nt-stayman-44-majors", "AS TS 6S 3S KH JH 7H 4H QD 8D 2D 9C 5C", []string{"1NT", "P"}, VulNone, "2C", "stayman"},
	{"1nt-stayman-reply-both-majors", "AS QS 9S 4S KH QH 8H 3H AD TD 5D JC 6C", []string{"1NT", "P", "2C", "P"}, VulNone, "2H", "stayman"},
	{"1nt-stayman-smolen", "AS KS 9S 6S 2S KH JH 7H 4H TD 5D QC 4C", []string{"1NT", "P", "2C", "P", "2D", "P"}, VulNone, "3H", "smolen"},
	{"2nt-stayman", "KS 8S 5S 2S QH 7H 3H JD 9D 4D TC 6C 3C", []string{"2NT", "P"}, VulNone, "3C", "stayman"},
	{"1nt-jacoby-hearts-weak", "9S 4S QH JH 9H 6H 4H 2H 8D 5D 2D 7C 3C", []string{"1NT", "P"}, VulNone, "2D", "jacoby-transfer"},
	{"1nt-jacoby-complete-spades", "AS 9S KH QH 4H AD TD 8D 3D QC 7C 4C 2C", []string{"1NT", "P", "2H", "P"}, VulNone, "2S", "jacoby-transfer"},
	{"1nt-jacoby-superaccept-hearts", "KS 4S AH KH 8H 3H AD JD 5D 2D QC 9C 4C", []string{"1NT", "P", "2D", "P"}, VulNone, "3H", "jacoby-transfer"},
	{"2nt-jacoby-spades", "QS JS 9S 6S 2S 8H 4H 2H KD 7D 3D 6C 4C", []string{"2NT", "P"}, VulNone, "3H", "jacoby-transfer"},
	{"1nt-texas-spades", "KS QS TS 8S 5S 2S 7H 4H AD 9D 4D JC 3C", []string{"1NT", "P"}, VulNone, "4H", "texas"},
	{"1nt-texas-complete-hearts", "AS QS 4S KH 8H 2H AD JD 7D 3D KC 9C 4C", []string{"1NT", "P", "4D", "P"}, VulNone, "4H", "texas"},
	{"2nt-gerber-ace-ask", "AS 9S 4S KH 8H 5H KD 9D 4D AC TC 6C 2C", []string{"2NT", "P"}, VulNone, "4C", "gerber"},
	{"1nt-gerber-reply-2-aces", "AS 9S 4S KH QH 5H AD 8D 4D KC JC 6C 2C", []string{"1NT", "P", "4C", "P"}, VulNone, "4S", "gerber"},
	{"rkcb-0314-ask", "AS 3S AH KH QH 8H 5H 2H AD 7D 4D QC 6C", []string{"1H", "P", "3H", "P"}, VulNone, "4NT", "rkcb-0314"},
	{"rkcb-0314-reply-1-or-4", "KS 8S 4S QH JH 7H 3H AD 9D 5D JC 6C 2C", []string{"1H", "P", "3H", "P", "4NT", "P"}, VulNone, "5D", "rkcb-0314"},
	{"rkcb-0314-reply-2-plus-q", "QS JS 9S 4S AH 8H 3H AD 7D 2D KC 6C 3C", []string{"1S", "P", "2NT", "P", "3S", "P", "4NT", "P"}, VulNone, "5S", "rkcb-0314"},
	{"forcing-1nt-11hcp", "QS 8S 4S KH 7H 3H AD TD 6D 2D QC 9C 4C", []string{"1S", "P"}, VulNone, "1NT", "forcing-1nt"},
	{"opener-rebid-over-forcing-1nt", "AS KS 9S 6S 2S AH JH 7H 4H 8D 3D QC 5C", []string{"1S", "P", "1NT", "P"}, VulNone, "2H", "forcing-1nt"},
	{"2over1-patient-rebid", "AS KS 9S 6S 2S QH 4H TD 8D 3D KC 7C 4C", []string{"1S", "P", "2H", "P"}, VulNone, "2S", "two-over-one"},
	{"opener-raises-1-over-1", "8S 4S AH QH 7H 3H KD JD 9D 4D KC 6C 2C", []string{"1D", "P", "1H", "P"}, VulNone, "2H", "one-over-one"},
	{"2c-waiting-2d-bust", "6S 5S 4S 2S 8H 5H 3H 9D 4D 2D 7C 5C 2C", []string{"2C", "P"}, VulNone, "2D", "strong-2c"},
	{"2c-2d-2nt-balanced", "AS KS 4S AH QH 7H AD QD 8D 3D KC JC 2C", []string{"2C", "P", "2D", "P"}, VulNone, "2NT", "strong-2c"},
	{"preempt-3c-open", "8S 3S 9H 4H 7D 2D KC QC JC 9C 6C 4C 2C", nil, VulNone, "3C", "preempt"},
	{"weak2-feature-ask", "AS 6S KH 9H 4H AD QD 7D 3D KC JC 8C 2C", []string{"2H", "P"}, VulNone, "2NT", "ogust"},
	{"weak2-law-raise", "9S 5S 2S JH 9H 6H 3H KD 8D 4D 2D QC 4C", []string{"2H", "P"}, VulNone, "4H", "weak-two"},
	{"takeout-double-mandatory-reply", "9S 6S 4S JH 9H 6H 2H TD 8D 4D 9C 5C 3C", []string{"1S", "X", "P"}, VulNone, "2H", "takeout-double"},
	{"takeout-double-jump-invite", "9S 6S 4S KH QH 8H 3H AD TD 5D QC 6C 3C", []string{"1S", "X", "P"}, VulNone, "3H", "takeout-double"},
	{"negative-double-over-1h", "KS JS 8S 4S 7H 3H QD 6D 2D KC TC 5C 2C", []string{"1D", "1H"}, VulNone, "X", "negative-double"},
	{"two-level-overcall", "9S 4S AH KH JH 9H 4H KD 8D 3D QC 6C 2C", []string{"1S"}, VulNone, "2H", "natural-overcall"},
	{"michaels-cuebid-1s", "4S AH QH 9H 6H 2H 8D 3D KC JC 9C 5C 2C", []string{"1S"}, VulNone, "2S", "michaels"},
	{"unusual-2nt-1h", "8S 4S 3H KD QD 9D 6D 2D KC QC 8C 5C 3C", []string{"1H"}, VulNone, "2NT", "unusual-2nt"},
	{"up-the-line-1h", "AS JS 7S 3S KH TH 6H 2H 8D 4D 2D 9C 5C", []string{"1C", "P"}, VulNone, "1H", "one-over-one"},
	{"takeout-double-3s-preempt", "4S AH KH 8H 3H AD QD 7D 2D KC JC 6C 3C", []string{"3S"}, VulNone, "X", "takeout-double"},
	{"1s-2h-requires-5-bid-2c", "7S 4S AH KH 8H 3H QD 7D 3D KC JC 6C 2C", []string{"1S", "P"}, VulNone, "2C", "two-over-one"},
	{"1nt-systems-on-over-x", "AS TS 6S 3S KH JH 7H 4H QD 8D 2D 9C 5C", []string{"1NT", "X"}, VulNone, "2C", "stayman"},
	{"1nt-lebensohl-over-2s", "9S 4S KH JH 8H 5H 2H QD 7D 3D KC 6C 2C", []string{"1NT", "2S"}, VulNone, "2NT", "lebensohl"},
}

func TestBBOConventionMatrix(t *testing.T) {
	if len(bboConventionCases) != 39 {
		t.Fatal("audit matrix must contain 39 cases")
	}
	for _, tc := range bboConventionCases {
		t.Run(tc.name, func(t *testing.T) {
			view, legal := timoneiroAuctionFixture(t, tc.hand, tc.calls, tc.vul)
			var previous CallExplanation
			for i, tier := range []string{"h0", "h1", "bot_timoneiro", "bot_almirante"} {
				bot, err := NewBotProvider().NewBot(tier, 71)
				if err != nil {
					t.Fatal(err)
				}
				got := almiranteDecision(t, bot, view, legal)
				if got != tc.want {
					t.Errorf("%s: got %s, want %s", tier, got, tc.want)
				}
				move, explanation, err := bot.(ExplainedBot).DecideWithExplanation(view, legal)
				if err != nil || explanation.ConventionID != tc.meaning || explanation.MeaningKey == "" {
					t.Errorf("%s explanation: %+v, %v", tier, explanation, err)
				}
				if len(move) != 1 {
					t.Errorf("explanation changed wire move: %v", move)
				}
				if i > 0 && !reflect.DeepEqual(previous, explanation) {
					t.Errorf("mixed tiers disagree: %+v / %+v", previous, explanation)
				}
				previous = explanation
				call := PassCall
				if got != "P" {
					call, _ = ParseCall(got)
				}
				if public := DescribeCall(view, call); public.ConventionID != explanation.ConventionID {
					t.Errorf("public explanation %+v disagrees with %+v", public, explanation)
				}
			}
		})
	}
}

func TestBBOMixedPairForcingContinuations(t *testing.T) {
	for _, pair := range [][2]string{{"h0", "bot_almirante"}, {"bot_timoneiro", "bot_almirante"}} {
		t.Run(strings.Join(pair[:], "+"), func(t *testing.T) {
			// Alternate the two actual bot instances through a 2/1 GF auction.
			responder, _ := NewBotProvider().NewBot(pair[0], 71)
			opener, _ := NewBotProvider().NewBot(pair[1], 71)
			calls := []string{"1S", "P"}
			view, legal := timoneiroAuctionFixture(t, "7S 4S AH KH 8H 3H QD 7D 3D KC JC 6C 2C", calls, VulNone)
			response := almiranteDecision(t, responder, view, legal)
			if response != "2C" {
				t.Fatal(response)
			}
			calls = append(calls, response, "P")
			view, legal = timoneiroAuctionFixture(t, "AS KS 9S 6S 2S QH 4H TD 8D 3D KC 7C 4C", calls, VulNone)
			rebid := almiranteDecision(t, opener, view, legal)
			if rebid != "2S" {
				t.Fatal(rebid)
			}
			calls = append(calls, rebid, "P")
			view, legal = timoneiroAuctionFixture(t, "7S 4S AH KH 8H 3H QD 7D 3D KC JC 6C 2C", calls, VulNone)
			if got := almiranteDecision(t, responder, view, legal); got == "P" {
				t.Fatal("dropped 2/1 game force")
			}
			// The partner of a takeout doubler must act even with one HCP.
			view, legal = timoneiroAuctionFixture(t, bboConventionCases[28].hand, []string{"1S", "X", "P"}, VulNone)
			if got := almiranteDecision(t, responder, view, legal); got != "2H" {
				t.Fatal(got)
			}
		})
	}
}
