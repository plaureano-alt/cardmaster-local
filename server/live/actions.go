package live

import (
	"encoding/json"

	"cardmaster-local/server/protocol"
)

// ApplyAction validates and publishes a human move without driving bots.
// Its boolean distinguishes an accepted action from a successfully sent rejection.
func (s *Session) ApplyAction(seat int, raw json.RawMessage) (bool, error) {
	m, err := parseMove(raw)
	if err != nil {
		return false, s.reject(seat, protocol.ErrCodeIllegal, WhyBadMove)
	}
	s.mu.Lock()
	err = s.applyLocked(seat, m)
	s.mu.Unlock()
	if err != nil {
		return false, s.reject(seat, CodeOf(err), WhyOf(err))
	}
	return true, s.sendStates()
}
