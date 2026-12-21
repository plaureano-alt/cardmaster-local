package king

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
)

// Only rules implementations, never bot policy, are fingerprint inputs.
//
//go:embed king.go
var rulesSource string

//go:embed auction.go
var auctionSource string

// RulesFingerprint changes with rule implementations (including bug fixes).
func RulesFingerprint() string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(rulesSource+"\n"+auctionSource)))
}
