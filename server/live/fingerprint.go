package live

import (
	"crypto/sha256"
	_ "embed"
	"fmt"

	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

//go:embed oracle.go
var oracleSource string

// RulesFingerprint also covers the live hand schedule and settlement adapters:
// king owns card legality/scoring; oracle.go owns the live bidding doctrine.
func RulesFingerprint() string {
	text := king.RulesFingerprint() + oracleSource
	for hand := 0; hand < protocol.HandsPerGame; hand++ {
		text += fmt.Sprintf("|%s", contractForRound(hand))
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
}
