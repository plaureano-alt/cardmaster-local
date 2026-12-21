package hub

import (
	"slices"
	"testing"

	"cardmaster-local/server/protocol"
)

func TestKingBotTierPoolAndH0Rejection(t *testing.T) {
	want := []string{"h1", "bot_astra", "bot_gptk", "bot_orla"}
	if got := BotTierPool(protocol.GameKing); !slices.Equal(got, want) {
		t.Fatalf("pool %v", got)
	}
	r, err := NewHub().Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.ConfigureLobby(4, "", false, 0); err != nil {
		t.Fatal(err)
	}
	sock := newSockets(t, 1)
	seat, _, err := r.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SetSeatMode(seat.Index, 1, "bot", "h0"); err == nil {
		t.Fatal("new h0 accepted")
	}
	for i, tier := range want[1:] {
		if err = r.SetSeatMode(seat.Index, i+1, "bot", tier); err != nil {
			t.Fatal(err)
		}
	}
	if err = r.SetSeatMode(seat.Index, 1, "bot", "bot_orla"); err == nil {
		t.Fatal("duplicate tier accepted")
	}
	// A waiting checkpoint from before promotion cannot start retired h0.
	r.mu.Lock()
	r.botTiers[1] = "h0"
	r.mu.Unlock()
	if err = r.StartLobby(seat.Index, true); err == nil {
		t.Fatal("stale waiting h0 started")
	}
}
