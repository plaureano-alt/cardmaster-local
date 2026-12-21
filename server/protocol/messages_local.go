
package protocol

// BridgeInfo is the bridge public table state carried by State.Bridge.
type BridgeInfo struct {
	Board    int             `json:"board"`
	Dealer   int             `json:"dealer"`
	Vul      string          `json:"vul"`
	Calls    []BridgeCall    `json:"calls"`
	Contract *BridgeContract `json:"contract,omitempty"`
	Dummy    *BridgeDummy    `json:"dummy,omitempty"`
	Tricks   []BridgeTrick   `json:"tricks"`
	Score    BridgeScore     `json:"score"`
	Last     *BridgeLast     `json:"last,omitempty"`
	// Claim is the pending claim or concession (#413); absent otherwise.
	Claim *BridgeClaim `json:"claim,omitempty"`
	// Candidates (#414) maps legal calls to a known bot partner's meaning.
	// It is absent for human or unknown partners and unmapped calls.
	Candidates map[string]BridgeCallExplanation `json:"candidates,omitempty"`
}
