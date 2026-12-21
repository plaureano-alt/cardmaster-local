package hub

import (
	"testing"

	"cardmaster-local/server/protocol"
)

func TestBotTimoneiroLobbyRejectsCrossGameTables(t *testing.T) {
	for _, game := range []string{protocol.GameBridge, protocol.GameKing, protocol.GameSueca} {
		t.Run(game, func(t *testing.T) {
			room, err := NewHub().Create(game)
			if err != nil {
				t.Fatal(err)
			}
			if err := room.ConfigureLobby(4, "", false, 0); err != nil {
				t.Fatal(err)
			}
			sockets := newSockets(t, 1)
			host, _, err := room.Join(4, sockets.serverConns[0])
			if err != nil {
				t.Fatal(err)
			}
			for _, tier := range []string{"bot_almirante", "bot_timoneiro"} {
				err = room.SetSeatMode(host.Index, 1, "bot", tier)
				if game == protocol.GameBridge && err != nil {
					t.Fatalf("Bridge recusou %s: %v", tier, err)
				}
				if game != protocol.GameBridge && err == nil {
					t.Fatalf("%s aceitou o bot de Bridge %s", game, tier)
				}
			}
		})
	}
}
