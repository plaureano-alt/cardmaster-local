package live

import (
	"errors"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
)

func TestBotAlmiranteRejectsCrossGameTables(t *testing.T) {
	for _, game := range []string{protocol.GameKing, protocol.GameSueca, protocol.GameBridge} {
		t.Run(game, func(t *testing.T) {
			room, err := hub.NewHub().Create(game)
			if err != nil {
				t.Fatal(err)
			}
			if err := room.ConfigureLobby(Seats, "", false, 0); err != nil {
				t.Fatal(err)
			}
			host, _, err := room.Join(Seats, newSockets(t, 1).serverConns[0])
			if err != nil {
				t.Fatal(err)
			}
			err = room.SetSeatMode(host.Index, 1, "bot", "bot_almirante")
			var lobbyErr *hub.LobbyError
			if game == protocol.GameBridge && err != nil || game != protocol.GameBridge &&
				(!errors.As(err, &lobbyErr) || lobbyErr.Code != protocol.ErrCodeIllegal) {
				t.Fatalf("reserve seat: %s: %v", game, err)
			}
			bot, err := New(room).getBot(1, 0, "bot_almirante")
			if game == protocol.GameBridge {
				if bot == nil || err != nil {
					t.Fatalf("create bridge player: %v", err)
				}
			} else if bot != nil || !errors.Is(err, plugin.ErrUnknownTier) {
				t.Fatalf("%s accepted bridge tier: bot=%v err=%v", game, bot, err)
			}
		})
	}
}
