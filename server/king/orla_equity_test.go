package king

import "testing"

func TestOrlaEquitySalesAndOpeners(t *testing.T) {
	var hands [4]uint64
	for i := 0; i < 52; i++ {
		hands[i%4] |= uint64(1) << i
	}
	for _, tc := range []struct {
		name   string
		kind   Contract
		trump  uint8
		opener int
		bid    Bid
	}{
		{"suited 8+", FestaUp, 2, 2, Bid{8, Up}},
		{"NT self 8+", FestaNoTrump, 4, 1, Bid{8, Up}},
		{"NT left 8+", FestaNoTrump, 4, 2, Bid{8, Up}},
		{"bought nulos", FestaDown, 4, 2, Bid{2, Down}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gross := orlaEquity(hands, tc.kind, tc.trump, tc.opener, 1, 0, nil)
			sold := orlaEquity(hands, tc.kind, tc.trump, tc.opener, 1, 0, &tc.bid)
			var total int
			for seat, score := range sold {
				total += int(score)
				want := gross[seat]
				if seat == 0 {
					want += int16(tc.bid.Points())
				}
				if seat == 1 {
					want -= int16(tc.bid.Points())
				}
				if score != want {
					t.Fatalf("seat %d: gross %v, sold %v, want %d", seat, gross, sold, want)
				}
			}
			if total != MaoTotal {
				t.Fatalf("score vector %v totals %d, want %d", sold, total, MaoTotal)
			}
		})
	}
	self := orlaEquity(hands, FestaNoTrump, 4, 1, 1, 0, nil)
	left := orlaEquity(hands, FestaNoTrump, 4, 2, 1, 0, nil)
	if self == left {
		t.Fatalf("NT opener must affect a complete deal: self %v, left %v", self, left)
	}
	free := orlaEquity(hands, FestaDown, 4, 1, 0, 0, nil)
	var total int
	for _, score := range free {
		total += int(score)
	}
	if total != MaoTotal {
		t.Fatalf("free nulos vector %v totals %d, want %d", free, total, MaoTotal)
	}
}

func TestOrlaNegotiationEvidenceWeights(t *testing.T) {
	// The actor's clubs stay fixed while two opponents exchange an unusually
	// strong hand and a weak one. A high public bid is soft, not hard, evidence.
	var hands [2][4]uint64
	for i := 0; i < 13; i++ {
		hands[0][2] |= uint64(1) << i
	}
	other := 0
	for i := 13; i < 52; i++ {
		seat := 1
		if i%13 < 9 && i != 13+8 {
			seat = [...]int{0, 3}[other%2]
			other++
		}
		hands[0][seat] |= uint64(1) << i
	}
	hands[1] = hands[0]
	hands[1][1], hands[1][3] = hands[0][3], hands[0][1]
	seat := 1
	context := orlaObservation{owner: 0, speeches: []orlaSpeech{{Seat: &seat, Bid: "8+"}}}
	belief, err := orlaNegotiationBelief(context, 2, "8+", 1)
	if err != nil {
		t.Fatal(err)
	}
	var weights [2]float64
	var styles [2][4][4]float64
	if err := orlaBidWeights(belief, hands[:], weights[:], styles[:]); err != nil {
		t.Fatal(err)
	}
	if weights[0] <= weights[1] || weights[1] <= 0 || weights[0]+weights[1] < 0.999999 || weights[0]+weights[1] > 1.000001 {
		t.Fatalf("high bid should favor, not require, the strong hand: %v", weights)
	}
	if err := orlaBidWeights(&orlaBelief{you: 2}, hands[:], weights[:], nil); err != nil || weights[0] != 0.5 || weights[1] != 0.5 {
		t.Fatalf("missing evidence should remain uniform: %v, %v", weights, err)
	}
}

func TestOrlaBidWeightsAuctionWorldCapacity(t *testing.T) {
	// Declaration and auction have different, supported world counts.
	var hands [97][4]uint64
	var weights [97]float64
	var styles [97][4][4]float64
	belief := &orlaBelief{you: 0}
	for _, n := range []int{48, 96} {
		if err := orlaBidWeights(belief, hands[:n], weights[:n], styles[:n]); err != nil {
			t.Fatal(err)
		}
		var sum float64
		for _, weight := range weights[:n] {
			if weight <= 0 {
				t.Fatalf("%d worlds: non-positive weight: %v", n, weight)
			}
			sum += weight
		}
		if sum < 0.999999 || sum > 1.000001 {
			t.Fatalf("%d worlds: weights sum to %v", n, sum)
		}
	}
	if err := orlaBidWeights(belief, hands[:], weights[:], styles[:]); err == nil {
		t.Fatal("oversized auction weight buffers accepted")
	}
}

func TestOrlaActorViewDoesNotExposeOtherHands(t *testing.T) {
	s := orlaState{leader: 2, length: 1, opener: 2, declarer: 1, buyer: 1, price: 200, hasAward: true, kind: FestaUp, trump: 2}
	s.hands = [4]uint64{1, 2, 4, 8}
	view := s.actorView()
	s.hands[0], s.hands[1], s.hands[2] = s.hands[2], s.hands[0], s.hands[1]
	if got := s.actorView(); got != view {
		t.Fatalf("other hands changed actor-local view: %+v / %+v", view, got)
	}
}
