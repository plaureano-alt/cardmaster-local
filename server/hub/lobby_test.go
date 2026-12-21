// Waiting-table tier validation. The tier set is game-aware: bot_gpt is allowed
// in King and Sueca, but never in Bridge.
package hub

import (
	"fmt"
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

func TestStartTableWithoutHost(t *testing.T) {
	for _, game := range []string{protocol.GameKing, protocol.GameSueca, protocol.GameBridge} {
		t.Run(game, func(t *testing.T) {
			room, err := NewHub().Create(game)
			if err != nil {
				t.Fatal(err)
			}
			if err := room.StartTableWithoutHost(true); err == nil || err.(*LobbyError).Code != protocol.ErrCodePhasePlaying {
				t.Fatalf("unconfigured room: %v", err)
			}
			if err := room.ConfigureLobby(4, "", false, 0); err != nil {
				t.Fatal(err)
			}
			if err := room.StartTableWithoutHost(false); err == nil || err.(*LobbyError).Code != protocol.ErrCodeSeatsNotFilled {
				t.Fatalf("unfilled room: %v", err)
			}
			if err := room.StartTableWithoutHost(true); err != nil {
				t.Fatal(err)
			}
			if !room.started {
				t.Fatal("room not started")
			}
			seen := map[string]bool{}
			for i, seat := range room.seats {
				tier := room.botTiers[i]
				if seat.State != SeatBot || tier == "" || seen[tier] {
					t.Fatalf("seat %d: state=%v tier=%q", i, seat.State, tier)
				}
				seen[tier] = true
			}
			if err := room.StartTableWithoutHost(true); err == nil || err.(*LobbyError).Code != protocol.ErrCodePhasePlaying {
				t.Fatalf("started room: %v", err)
			}
		})
	}
}

func TestStartTableWithoutHostPreservesSeatedHumans(t *testing.T) {
	for _, humans := range []int{1, 2, 3, 4} {
		t.Run(fmt.Sprintf("humans=%d", humans), func(t *testing.T) {
			room, err := NewHub().Create(protocol.GameKing)
			if err != nil {
				t.Fatal(err)
			}
			if err := room.ConfigureLobby(4, "", false, 0); err != nil {
				t.Fatal(err)
			}
			sock := newSockets(t, humans)
			tokens := make([]string, humans)
			for i := 0; i < humans; i++ {
				seat, token, err := room.Join(4, sock.serverConns[i])
				if err != nil || seat.Index != i {
					t.Fatalf("join %d: seat=%v err=%v", i, seat, err)
				}
				tokens[i] = token
			}
			if err := room.StartTableWithoutHost(true); err != nil {
				t.Fatal(err)
			}
			if !room.started {
				t.Fatal("room not started")
			}
			seen := map[string]bool{}
			for i, seat := range room.seats {
				if i < humans {
					if seat.State != SeatConnected || seat.Token != tokens[i] {
						t.Fatalf("human seat %d changed: %+v", i, seat)
					}
				} else {
					tier := room.botTiers[i]
					if seat.State != SeatBot || tier == "" || seen[tier] {
						t.Fatalf("bot seat %d: state=%v tier=%q", i, seat.State, tier)
					}
					seen[tier] = true
				}
			}
		})
	}
}

func TestLeaveKeepingRoomReleasesSeatWithoutDeleting(t *testing.T) {
	h := NewHub()
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatal(err)
	}
	if err := room.ConfigureLobby(4, "", false, 0); err != nil {
		t.Fatal(err)
	}
	seat, token, err := room.Join(4)
	if err != nil {
		t.Fatal(err)
	}
	room.LockLobby()
	err = room.LeaveKeepingRoom(seat)
	room.UnlockLobby()
	if err != nil {
		t.Fatal(err)
	}
	if current, err := h.Room(room.Code); err != nil || current != room {
		t.Fatalf("room lost: %v", err)
	}
	if room.SeatState(seat.Index) != SeatGone || room.SeatToken(seat.Index) != "" {
		t.Fatal("seat was not released")
	}
	if _, err := room.Resume(token); err == nil {
		t.Fatal("released seat remained resumable")
	}
	if _, _, err := room.Join(4); err != nil {
		t.Fatalf("new join failed: %v", err)
	}
}
