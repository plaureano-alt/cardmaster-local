package gamestage_test

import (
	"testing"

	"cardmaster-local/server/gamestage"
)

func TestDevelopmentStagePolicy(t *testing.T) {
	for game, want := range map[string]string{
		"king": "", "sueca": "beta", "bridge": "alpha",
		"": "", "unknown": "", "KING": "", " king ": "",
	} {
		t.Run(game, func(t *testing.T) {
			if got := gamestage.ForGame(game); got != want {
				t.Fatalf("ForGame(%q) = %q, want %q", game, got, want)
			}
		})
	}
}
