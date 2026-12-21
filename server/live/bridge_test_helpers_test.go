package live

import (
	"encoding/json"
	"testing"
)

type claimLegal struct {
	Play           []string `json:"play"`
	CanClaim       bool     `json:"can_claim"`
	ClaimRemaining int      `json:"claim_remaining"`
	CanAnswer      bool     `json:"can_claim_answer"`
	CanCancel      bool     `json:"can_claim_cancel"`
}

func legalOf(t *testing.T, s *Session, seat int) claimLegal {
	t.Helper()
	var l claimLegal
	if err := json.Unmarshal(s.StateFor(seat).Legal, &l); err != nil {
		t.Fatal(err)
	}
	return l
}

func act(t *testing.T, s *Session, seat int, raw string) {
	t.Helper()
	if err := s.HandleAction(seat, json.RawMessage(raw)); err != nil {
		t.Fatal(err)
	}
}
