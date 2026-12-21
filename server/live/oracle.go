// Oracle helpers of the live King auction, ported 1:1 from king/auction.py.
//
// Both functions are pure: they read a bid code and never touch table state.
// Bid codes are the ASCII ladder tokens the fixtures use ("3+", "1-") — never
// U+2212 MINUS.  The golden table in golden_test.go pins these two functions
// against the Python oracle.
package live

import "cardmaster-local/server/king"

// Oracle ladder codes, ascending (king/auction.py LADDER):
//
//	1+ 2+ 3+ 1- 4+ 5+ 6+ 2- 7+ 8+
//
// bidCode renders a possibly-nil bid as its oracle code; nil is the empty
// string, the value the Python oracle spells None.
func bidCode(bid *king.Bid) string {
	if bid == nil {
		return ""
	}
	return bid.String()
}

// CanBeFrustrated reports whether the beneficiado may refuse the offer. Ruling
// 2026-11-24 (Paulo, Gitea #86 G1, option 3): ANY offer may be refused, 8+
// .. 13+ included; the 8+ family only bans the nulos declaration (G3).
// With no bid the beneficiado keeps the hand, including the option of 4-3-3-3.
func CanBeFrustrated(bid *king.Bid) bool { return bid == nil || bid.Refusable() }

// EightOrNulos returns how the hand is played for the given highest bid,
// ported from king/auction.py::eight_or_nulos: "play_up" only for the top of
// the ladder ("8+"), "play_down" for None and for every other rung.
func EightOrNulos(highest *king.Bid) string {
	if highest != nil && highest.PlaysUp() {
		return "play_up"
	}
	return "play_down"
}
