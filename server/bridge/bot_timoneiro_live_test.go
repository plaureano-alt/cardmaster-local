package bridge_test

import (
	"bytes"
	"errors"
	"log/slog"
	"math/rand"
	"os"
	"strings"
	"testing"

	"cardmaster-local/server/bridge"
	"cardmaster-local/server/hub"
	"cardmaster-local/server/king"
	"cardmaster-local/server/live"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/sueca"
)

func TestBotTimoneiroRejectsCrossGameProviders(t *testing.T) {
	for _, tc := range []struct {
		game     string
		provider plugin.BotProvider
	}{
		{protocol.GameKing, king.NewBotProvider()},
		{protocol.GameSueca, sueca.NewBotProvider()},
	} {
		bot, err := tc.provider.NewBot("bot_timoneiro", 1)
		if bot != nil || !errors.Is(err, plugin.ErrUnknownTier) {
			t.Errorf("%s accepted Bridge-only tier: %v, %v", tc.game, bot, err)
		}
	}
	bot, err := bridge.NewBotProvider().NewBot("bot_timoneiro", 1)
	if err != nil || bot == nil {
		t.Fatalf("Bridge did not instantiate its own tier: %v", err)
	}
}

type timoneiroLiveResults struct {
	games, wins, draws, losses int
	team, opponent             int
}

func (r *timoneiroLiveResults) add(score int) {
	r.games++
	r.team += score
	r.opponent -= score
	switch {
	case score > 0:
		r.wins++
	case score < 0:
		r.losses++
	default:
		r.draws++
	}
}

func timoneiroLiveMatch(t *testing.T, seed int64, opponent, partner string, side int) int {
	t.Helper()
	room, err := hub.NewHub().Create(protocol.GameBridge)
	if err != nil {
		t.Fatal(err)
	}
	session := live.NewWithSource(room, rand.NewSource(seed))
	tiers := []string{opponent, opponent, opponent, opponent}
	tiers[side], tiers[side+2] = "bot_timoneiro", partner
	session.UseBotTiers(tiers)
	if err := session.Begin(); err != nil {
		t.Fatalf("seed %d Begin: %v", seed, err)
	}
	for board := 0; board < live.BridgeBoardsPerMatch; board++ {
		if err := session.Drive(); err != nil {
			t.Fatalf("seed %d Drive: %v", seed, err)
		}
		if session.Phase() == live.PhaseMatchEnd {
			break
		}
		if session.Phase() != live.PhaseHandEnd {
			t.Fatalf("seed %d stopped in %s", seed, session.Phase())
		}
		if err := session.PlayNextHand(); err != nil {
			t.Fatalf("seed %d PlayNextHand: %v", seed, err)
		}
	}
	if session.Phase() != live.PhaseMatchEnd {
		t.Fatalf("seed %d never completed the match: %s", seed, session.Phase())
	}
	state := session.StateFor(0)
	if state.Bridge == nil || state.Bridge.Score.Boards != live.BridgeBoardsPerMatch ||
		state.Bridge.Score.NS != -state.Bridge.Score.EW {
		t.Fatalf("seed %d malformed final Bridge score: %+v", seed, state.Bridge)
	}
	return session.TotalBySeat()[side]
}

// TestBotTimoneiroBeatsRandomThroughLive runs the production hub/live path.
// Run the bank with:
// CARDMASTER_SLOW_BOT_TESTS=1 go test ./bridge -run '^TestBotTimoneiroBeatsRandomThroughLive$' -count=1 -v -timeout 45m
func TestBotTimoneiroBeatsRandomThroughLive(t *testing.T) {
	if os.Getenv("CARDMASTER_SLOW_BOT_TESTS") != "1" {
		t.Skip("set CARDMASTER_SLOW_BOT_TESTS=1 for the live match bank")
	}
	var warnings bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&warnings, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(old)

	for _, opponent := range []string{"h0", "h1"} {
		for _, partner := range []string{"h0", "bot_timoneiro"} {
			total := timoneiroLiveResults{}
			for seed := int64(71); seed <= 78; seed++ {
				group := timoneiroLiveResults{}
				for repeat := 0; repeat < 8; repeat++ {
					score := timoneiroLiveMatch(t, seed+int64(repeat)*1000, opponent, partner, repeat%2)
					group.add(score)
					total.add(score)
				}
				t.Logf("opponent=%s partner=%s seed=%d matches=%d team_mean=%.2f opponent_mean=%.2f margin=%.2f W/D/L=%d/%d/%d",
					opponent, partner, seed, group.games, float64(group.team)/float64(group.games),
					float64(group.opponent)/float64(group.games),
					float64(group.team-group.opponent)/float64(group.games), group.wins, group.draws, group.losses)
			}
			t.Logf("TOTAL opponent=%s partner=%s matches=%d team_mean=%.2f opponent_mean=%.2f margin=%.2f W/D/L=%d/%d/%d",
				opponent, partner, total.games, float64(total.team)/float64(total.games),
				float64(total.opponent)/float64(total.games),
				float64(total.team-total.opponent)/float64(total.games), total.wins, total.draws, total.losses)
			if total.team <= total.opponent {
				t.Errorf("production pairing did not beat %s with partner %s: %+v", opponent, partner, total)
			}
		}
	}
	count := strings.Count(warnings.String(), "live: bot fell back to a legal move it did not choose")
	t.Logf("live fallback warnings=%d", count)
	if count != 0 {
		t.Fatalf("live fallback warnings:\n%s", warnings.String())
	}
}
