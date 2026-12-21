package live

import (
	"testing"

	"cardmaster-local/server/protocol"
)

func TestTiming468DelegatedRescueDoesNotDriveSynchronously(t *testing.T) {
	for _, game := range []string{protocol.GameSueca, protocol.GameBridge} {
		t.Run(game, func(t *testing.T) {
			var s *Session
			if game == protocol.GameSueca {
				s = newSuecaChoiceSession(t)
			} else {
				s = newBridgeSession(t)
			}
			s.DelegateRescueDrive()
			seat, waiting := s.turnLocked()
			if !waiting {
				t.Fatal("no initial turn")
			}
			before := len(s.Events())
			s.recordRescued(seat, protocol.RescueTimeout)
			if !s.BotTurn() {
				t.Fatal("rescue should leave replacement turn for server worker")
			}
			if got := len(s.Events()); got != before+1 {
				t.Fatalf("rescue executed bot work synchronously: %d events", got-before)
			}
			if err := s.Step(); err != nil {
				t.Fatal(err)
			}
			if len(s.Events()) <= before+1 {
				t.Fatal("delegated bot could not advance")
			}
		})
	}
}
