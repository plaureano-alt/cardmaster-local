// Waiting-table tier validation. The tier set is game-aware: bot_gpt is allowed
// in King and Sueca, but never in Bridge.
package hub

import (
	"slices"

	"cardmaster-local/server/protocol"
	"testing"
)

func TestSeatModeTierIsGameAware(t *testing.T) {
	h := NewHub()
	for _, game := range []string{protocol.GameKing, protocol.GameSueca, protocol.GameBridge} {
		room, err := h.Create(game)
		if err != nil {
			t.Fatalf("Create %s: %v", game, err)
		}
		if err := room.ConfigureLobby(4, "", false, 0); err != nil {
			t.Fatalf("ConfigureLobby %s: %v", game, err)
		}
		sock := newSockets(t, 1)
		seat, _, err := room.Join(4, sock.serverConns[0])
		if err != nil {
			t.Fatalf("Join %s: %v", game, err)
		}

		err = room.SetSeatMode(seat.Index, 1, "bot", "bot_gpts")
		if game == protocol.GameSueca {
			if err != nil {
				t.Fatalf("%s must seat bot_gpts, got %v", game, err)
			}
		} else if err == nil {
			// King's lobby withholds Sueca's BotGPTS; Bridge has no BotGPT-family tier.
			t.Fatalf("%s accepted bot_gpts unexpectedly", game)
		}

		// BotMestre is Sueca's fourth bot (#111): seatable there, refused in
		// every other game's lobby — one bot per game, and the plugin for
		// another game's tier is never reached.
		err = room.SetSeatMode(seat.Index, 1, "bot", "bot_mestre")
		if game == protocol.GameSueca {
			if err != nil {
				t.Fatalf("%s must seat bot_mestre, got %v", game, err)
			}
		} else if err == nil {
			t.Fatalf("%s accepted bot_mestre unexpectedly", game)
		}

		// One bot per game: only King seats its own BotGPTK.
		err = room.SetSeatMode(seat.Index, 1, "bot", "bot_gptk")
		if game == protocol.GameKing {
			if err != nil {
				t.Fatalf("king must seat bot_gptk, got %v", err)
			}
		} else if err == nil {
			t.Fatalf("%s accepted King's bot_gptk", game)
		}

		// BotASTRA is King's own Go bot and the reason King has a fourth rung;
		// it is never seatable in another game's room.
		err = room.SetSeatMode(seat.Index, 3, "bot", "bot_astra")
		if game == protocol.GameKing {
			if err != nil {
				t.Fatalf("king must seat bot_astra, got %v", err)
			}
		} else if err == nil {
			t.Fatalf("%s accepted King's bot_astra", game)
		}

		_ = room.SetSeatMode(seat.Index, 1, "human", "")
		_ = room.SetSeatMode(seat.Index, 3, "human", "")
		for _, tier := range append(BotTierPool(game), "h0") {
			err := room.SetSeatMode(seat.Index, 2, "bot", tier)
			if (err == nil) != slices.Contains(BotTierPool(game), tier) {
				t.Fatalf("%s tier %s: %v", game, tier, err)
			}
		}
		_ = room.SetSeatMode(seat.Index, 2, "human", "")
		err = room.SetSeatMode(seat.Index, 1, "bot", "bot_astrb")
		if (err == nil) != (game == protocol.GameBridge) {
			t.Fatalf("%s bot_astrb: %v", game, err)
		}
		if err := room.SetSeatMode(seat.Index, 3, "bot", "nonsense"); err == nil {
			t.Fatalf("%s accepted an unknown tier", game)
		}
	}
}
