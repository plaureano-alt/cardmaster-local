package hub

import (
	"reflect"
	"testing"

	"cardmaster-local/server/protocol"
)

func TestSuecaBotTierPoolAndStaleLobby(t *testing.T) {
	if got, want := BotTierPool(protocol.GameSueca), []string{"h1", "bot_mestre", "bot_gpts", "bot_astrs"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("pool %v, want %v", got, want)
	}
	room, err := NewHub().Create(protocol.GameSueca)
	if err != nil {
		t.Fatal(err)
	}
	if err := room.ConfigureLobby(4, "", false, 0, protocol.SeatPlan{Seat: 1, Mode: "bot", Difficulty: "h0"}); err == nil {
		t.Fatal("accepted retired tier")
	}
	if err := room.ConfigureLobby(4, "", false, 0); err != nil {
		t.Fatal(err)
	}
	sock := newSockets(t, 1)
	host, _, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatal(err)
	}
	room.botTiers[1] = "h0"
	if err := room.StartLobby(host.Index, true); err == nil {
		t.Fatal("started stale lobby")
	}
	if err := room.SetSeatMode(host.Index, 1, "bot", "bot_astrs"); err != nil {
		t.Fatal(err)
	}
	if err := room.StartLobby(host.Index, true); err != nil {
		t.Fatal(err)
	}
}
