// Protocol version of the CardMaster wire contract (docs/protocol-v0.md §1).
//
// v0.1 and v0.2 are ADDITIVE amendments to v0 (protocol decision D1, PLAN.md
// "Law D" game-flow ruling era): the same WebSocket handshake, the same
// envelope, every v0 message unchanged.  What "additive" covers grew with v0.2
// (design/shell-v0.md D4 amended 2026-11-16): an amendment may add new message
// NAMES (v0.1: hand_over, game_over, rematch_prompt, rematch_answer) and it may
// add OPTIONAL new FIELDS to existing messages (v0.2: `nick` on create/join,
// `names` on room/state).  A v0 peer sends and parses only the v0 keys, so it
// is accepted as-is and simply ignores the extra keys it never asked for.
//
// The envelope still carries an INTEGER "v", so the integer stays the major
// number (0) and each amendment rides a minor number: the pair
// (VersionMajor, VersionMinor) is the version, VersionName is its
// human-readable form ("v0.1", "v0.2").
//
// A foreign major version is still refused exactly as in v0: error{code:
// "version"} and the socket closes (§1, "ws version close").
package protocol

import "strconv"

// Version is the envelope major version this server speaks ("v" on the wire).
// It stays 0 in v0.1/v0.2: the amendments are additive, so the integer a v0
// peer sends is still accepted (D1).
const Version = 0

// VersionMinor is the additive amendment level of the protocol (v0.1 → 1,
// v0.2 → 2).  It never travels on the wire: the envelope carries only the
// major "v", which is exactly why an optional-field amendment stays compatible.
const VersionMinor = 7

// VersionName is the protocol version as docs and logs name it.
const VersionName = "v0.7"

// VersionOf renders the (major, minor) pair the way the docs write it, so a
// log line and a doc page can never disagree about which protocol is running.
func VersionOf(major, minor int) string {
	return "v" + strconv.Itoa(major) + "." + strconv.Itoa(minor)
}
