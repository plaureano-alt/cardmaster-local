package bridge_test

import (
	"bytes"
	"log/slog"
	"math/rand"
	"strings"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/live"
	"cardmaster-local/server/protocol"
)

// Drive the actual session, including host validation, passed-out redeals,
// declarer controlling dummy, scoring and four-board match termination.
func TestBotAlmiranteNeverPlaysAnIllegalCall(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	for seed := int64(1); seed <= 8; seed++ {
		room, err := hub.NewHub().Create(protocol.GameBridge)
		if err != nil {
			t.Fatal(err)
		}
		s := live.NewWithSource(room, rand.NewSource(seed))
		tiers := []string{"bot_almirante", "bot_almirante", "bot_almirante", "bot_almirante"}
		if seed > 6 {
			tiers[0], tiers[1] = "h0", "h1" // random opposite each new bot
		}
		s.UseBotTiers(tiers)
		if err := s.Begin(); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < live.BridgeBoardsPerMatch; i++ {
			if i > 0 {
				if err := s.PlayNextHand(); err != nil {
					t.Fatalf("seed %d board %d: %v", seed, i+1, err)
				}
			}
			if err := s.Drive(); err != nil {
				t.Fatalf("seed %d board %d: %v", seed, i+1, err)
			}
			if s.GameEnded() != (i == live.BridgeBoardsPerMatch-1) {
				t.Fatalf("seed %d board %d: incorrect match termination", seed, i+1)
			}
		}
		if strings.Contains(logs.String(), "bot fell back") {
			t.Fatalf("host substitution on seed %d:\n%s", seed, logs.Bytes())
		}
		logs.Reset()
	}
}
