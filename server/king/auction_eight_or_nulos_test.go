// Eight-or-nulos pin for the Go port of king/auction.py::eight_or_nulos.  It
// sits in the king package's EXTERNAL test package because the port itself
// lives in server/live/oracle.go, and live imports king: the internal test
// package could not reach it without an import cycle.
package king_test

import (
	"testing"

	"cardmaster-local/server/king"
	"cardmaster-local/server/live"
)

// TestEightOrNulosPlayUpOnlyForEightPlus pins king/auction.py::eight_or_nulos
// in its Go form: "play_up" ONLY for a surviving 8+ bid; a 3- (225 pts, the
// top rung of the signed ladder) yields "play_down" — the buyer plays para
// baixo and the 8-ou-nulos voice never retro-forces play_up (gate #30 item b
// ruled the opposite golden row a bug).  This is the MaxBid-confusion
// regression pin: 3- is MAX_BID of the signed ladder and 225 > 200, yet it is
// not an 8+ and never forces playing up.
func TestEightOrNulosPlayUpOnlyForEightPlus(t *testing.T) {
	cases := []struct {
		bid  *king.Bid
		want string
	}{
		{nil, "play_down"},
		{bidPtr(kingMustBid(t, "8+")), "play_up"},
		{bidPtr(kingMustBid(t, "3-")), "play_down"},
		{bidPtr(kingMustBid(t, "7+")), "play_down"},
		{bidPtr(kingMustBid(t, "1-")), "play_down"},
		{bidPtr(kingMustBid(t, "3+")), "play_down"},
	}
	for _, c := range cases {
		if got := live.EightOrNulos(c.bid); got != c.want {
			t.Errorf("live.EightOrNulos(%s) = %q (esperado %q)", bidToken(c.bid), got, c.want)
		}
	}
	// The confusion this pins: 3- is the top rung of the SIGNED prefix of the
	// ladder and outranks 8+ by absolute points (225 > 200), yet eight_or_nulos
	// looks at the rung, not the value.  Under K-RULES-1.1 the ladder runs on
	// to 13+, so MaxBid is 13+ — and even MaxBid is not an "8+" rung of the
	// ultimatum: only a surviving 8..13 UP bid forces play_up.
	threeDown, eightUp := kingMustBid(t, "3-"), kingMustBid(t, "8+")
	if threeDown.Points() != 225 || eightUp.Points() != 200 {
		t.Fatalf("pressuposto partido: 3-=%d pts 8+=%d pts (esperado 225/200)",
			threeDown.Points(), eightUp.Points())
	}
	if !king.Outranks(threeDown, eightUp) {
		t.Fatalf("pressuposto partido: Outranks(3-, 8+) = false (esperado 225 > 200)")
	}
	if live.EightOrNulos(bidPtr(threeDown)) == "play_up" {
		t.Errorf("3- nunca é \"play_up\": só um 8+ sobrevivente obriga a jogar para cima")
	}
	// MaxBid is 13+ under K-RULES-1.1, NOT 3-: the confusion this pin guards
	// against is reading 3- as "the top rung, therefore an 8+".  The frozen
	// live port recognises the literal "8+" rung as play_up (the corpus
	// goldens were minted against it); 13+ is pinned here only to say that
	// MaxBid is not 3-, never to re-read the ultimatum through MaxBid.
	if king.MaxBid.String() != "13+" {
		t.Fatalf("pressuposto partido: MAX_BID = %s (esperado 13+, o topo da escada K-RULES-1.1)", king.MaxBid)
	}
	if king.MaxBid == threeDown {
		t.Errorf("MAX_BID não é 3-: 3- é só o topo do prefixo assinado da escada")
	}
}

// kingMustBid parses a ladder token or fails the test.
func kingMustBid(t *testing.T, token string) king.Bid {
	t.Helper()
	bid, err := king.ParseBid(token)
	if err != nil {
		t.Fatalf("ParseBid(%q): %v", token, err)
	}
	return bid
}

// bidPtr wraps a bid in the Optional[Bid] shape the oracle takes.
func bidPtr(bid king.Bid) *king.Bid { return &bid }

// bidToken renders a possibly-nil bid the way fixtures spell it ("" for nil).
func bidToken(bid *king.Bid) string {
	if bid == nil {
		return ""
	}
	return bid.String()
}
