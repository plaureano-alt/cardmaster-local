// #437: one table never seats the same internal bot tier twice, and open bot
// seats are filled by random non-repeating sampling at start.
package hub

import (
	mrand "math/rand"
	"testing"

	"cardmaster-local/server/protocol"
)

var distinctGames = []string{protocol.GameKing, protocol.GameSueca, protocol.GameBridge}

func TestDistinctTierRejectedAcrossSeats(t *testing.T) {
	h := NewHub()
	for _, game := range distinctGames {
		room, err := h.Create(game)
		if err != nil {
			t.Fatal(err)
		}
		if err := room.ConfigureLobby(4, "", false, 0); err != nil {
			t.Fatal(err)
		}
		sock := newSockets(t, 1)
		host, _, err := room.Join(4, sock.serverConns[0])
		if err != nil {
			t.Fatal(err)
		}
		pool := BotTierPool(game)
		if err := room.SetSeatMode(host.Index, 1, "bot", pool[0]); err != nil {
			t.Fatalf("%s first tier: %v", game, err)
		}
		if err := room.SetSeatMode(host.Index, 2, "bot", pool[0]); err == nil {
			t.Fatalf("%s accepted duplicate tier %s on seat 2", game, pool[0])
		}
		if err := room.SetSeatMode(host.Index, 2, "bot", pool[1]); err != nil {
			t.Fatalf("%s distinct tier: %v", game, err)
		}
		// Re-selecting the seat's own tier stays idempotent; clearing frees it.
		if err := room.SetSeatMode(host.Index, 1, "bot", pool[0]); err != nil {
			t.Fatalf("%s re-pick own tier: %v", game, err)
		}
		if err := room.SetSeatMode(host.Index, 1, "human", ""); err != nil {
			t.Fatal(err)
		}
		if err := room.SetSeatMode(host.Index, 3, "bot", pool[0]); err != nil {
			t.Fatalf("%s freed tier not reusable: %v", game, err)
		}
	}
}

func TestConfigureLobbyRejectsDuplicatePlanTiers(t *testing.T) {
	h := NewHub()
	room, _ := h.Create(protocol.GameKing)
	plan := []protocol.SeatPlan{{Seat: 0, Mode: "human"}, {Seat: 1, Mode: "bot", Difficulty: "h1"},
		{Seat: 2, Mode: "bot", Difficulty: "h1"}, {Seat: 3, Mode: "human"}}
	if err := room.ConfigureLobby(4, "", false, 0, plan...); err == nil {
		t.Fatal("duplicate plan tiers accepted")
	}
}

func TestStartLobbyFillsOpenBotSeatsDistinctAndRandom(t *testing.T) {
	for _, game := range distinctGames {
		seen := map[string]bool{}
		for run := 0; run < 40; run++ {
			h := NewHub(NewBotSource(mrand.NewSource(int64(run + 1))))
			room, _ := h.Create(game)
			if err := room.ConfigureLobby(4, "", false, 3); err != nil {
				t.Fatal(err)
			}
			sock := newSockets(t, 1)
			host, _, err := room.Join(4, sock.serverConns[0])
			if err != nil {
				t.Fatal(err)
			}
			if err := room.StartLobby(host.Index, true); err != nil {
				t.Fatal(err)
			}
			tiers := map[string]bool{}
			for _, seat := range room.Info().Seats[1:] {
				if seat.Difficulty == "" || tiers[seat.Difficulty] {
					t.Fatalf("%s run %d: repeated/empty tier in %+v", game, run, room.Info().Seats)
				}
				tiers[seat.Difficulty] = true
			}
			key := ""
			for _, seat := range room.Info().Seats[1:] {
				key += seat.Difficulty + ","
			}
			seen[key] = true
		}
		if len(seen) < 3 {
			t.Fatalf("%s: default bots not random, only %d distinct line-ups", game, len(seen))
		}
	}
}

func TestStartLobbyExcludesExplicitTiersFromRandomFill(t *testing.T) {
	for run := 0; run < 30; run++ {
		h := NewHub()
		room, _ := h.Create(protocol.GameSueca)
		if err := room.ConfigureLobby(4, "", false, 0); err != nil {
			t.Fatal(err)
		}
		sock := newSockets(t, 1)
		host, _, _ := room.Join(4, sock.serverConns[0])
		if err := room.SetSeatMode(host.Index, 2, "bot", "bot_gpts"); err != nil {
			t.Fatal(err)
		}
		if err := room.StartLobby(host.Index, true); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for i, seat := range room.Info().Seats[1:] {
			if seat.Difficulty == "" || seen[seat.Difficulty] || (i+1 == 2) != (seat.Difficulty == "bot_gpts") {
				t.Fatalf("run %d bad roster %+v", run, room.Info().Seats)
			}
			seen[seat.Difficulty] = true
		}
	}
}
