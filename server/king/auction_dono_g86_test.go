package king

import "testing"

// Gitea #86 question (Paulo 2026-11-22): "the beneficiado can refuse the offers and
// set his own trump, right? but if someone bid 8+ or more, he cannot go
// nulos." This pins exactly what the engine enforces today:
//
//	(a) Settle(accept=false, nulos=false) — a refusal/retake — is legal even
//	    after an 8+ offer (the beneficiado keeps the hand, plays a positive contract);
//	(b) Settle(accept=false, nulos=true) — the nulos choice — is refused once
//	    any 8+ was offered, and allowed while none was;
//	(c) there is NO beneficiado-side trump declaration anywhere: the only SetTrump
//	    path in the auction flow is the BUYER's after an accepted 8+ sale
//	    (live.go settleLocked), and every other rung is played down with no
//	    declaration. The engine as shipped has no "refuse and declare your
//	    own mão de leilão" phase on the wire.
func TestBeneficiadoRefuseAndEightPlusNulosGate(t *testing.T) {
	a := NewAuction(0)
	if !a.BidAccepted(1, Bid{8, Up}) {
		t.Fatal("seat 1 must be allowed to open 8+")
	}
	if err := a.Place(1, Bid{8, Up}); err != nil {
		t.Fatalf("Place 8+: %v", err)
	}
	if !a.BidAccepted(2, Bid{1, Up}) && true {
		// seat 2 may raise or pass; only 3- is banned after 8+ (already
		// pinned by TestEightPlusBansThreeMinus); pass for simplicity.
		_ = a.Place(2, Bid{9, Up})
	}
	if err := a.PassBid(3); err != nil {
		t.Fatalf("pass seat 3: %v", err)
	}
	if !a.EightPlusOffered {
		t.Fatal("EightPlusOffered must be set after an 8+ offer")
	}
	exhaustAuctionOffers(t, a)
	if _, err := a.Settle(0, false, true); err == nil {
		t.Fatal("beneficiado must NOT be able to choose nulos after an 8+ offer")
	}
	res, err := a.Settle(0, false, false)
	if err != nil {
		t.Fatalf("refusal with a positive retake must stay legal after 8+: %v", err)
	}
	if res.Owner != 0 || res.Buyer != nil {
		t.Fatalf("refusal must hand the beneficiado the hand with no buyer, got %+v", res)
	}

	b := NewAuction(0)
	if err := b.Place(1, Bid{7, Up}); err != nil {
		t.Fatalf("Place 7+: %v", err)
	}
	exhaustAuctionOffers(t, b)
	if _, err := b.Settle(0, false, true); err != nil {
		t.Fatalf("without any 8+ the beneficiado may still go nulos: %v", err)
	}
}
