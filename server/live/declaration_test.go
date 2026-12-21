package live

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// pendingDeclaration uses the same close path as a real sold/retaken hand.
func pendingDeclaration(t *testing.T, sold bool) *Session {
	t.Helper()
	s := beginAtAuctionHand(t)
	s.beneficiado = 0
	s.table.Beneficiado = 0
	s.table.Auction = king.NewAuction(0)
	if sold {
		bid, _ := king.ParseBid("2+")
		if err := s.table.Auction.Place(1, bid); err != nil {
			t.Fatal(err)
		}
	}
	for !s.table.Auction.Closed() {
		if err := s.table.Auction.PassBid(s.table.Auction.Current()); err != nil {
			t.Fatal(err)
		}
	}
	choice := "cartear"
	if sold {
		choice = "accept"
	}
	if err := s.settleChoiceLocked(choice); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestBotsDeclareTheirOwnContract(t *testing.T) {
	for _, tier := range []string{"h0", "h1", "bot_gptk", "bot_astra"} {
		for _, sold := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/sold=%v", tier, sold), func(t *testing.T) {
				s := pendingDeclaration(t, sold)
				seat := s.declarer
				s.botTiers[seat] = tier
				s.clearBotCache() // This fixture replaces the hand-start actor's tier.
				view, err := s.buildBotView(seat)
				if err != nil {
					t.Fatal(err)
				}
				legal, err := s.buildBotLegal(seat)
				if err != nil {
					t.Fatal(err)
				}
				bot, err := king.NewBotProvider().NewBot(tier, 42)
				if err != nil {
					t.Fatal(err)
				}
				own, err := bot.Decide(view, legal)
				if err != nil {
					t.Fatal(err)
				}
				again, err := bot.Decide(view, legal)
				if err != nil || !reflect.DeepEqual(own, again) {
					t.Fatalf("nondeterministic declaration: %v %v", own, again)
				}
				for _, bad := range []map[string]any{{"set_trump": []any{}}, {"set_trump": []any{map[string]any{"trump": nil}}}, {"set_trump": []any{map[string]any{"trump": "X"}}}} {
					if _, err := bot.Decide(view, bad); err == nil {
						t.Fatalf("%s accepted impossible menu %v", tier, bad)
					}
				}
				m := s.botMoveLocked(seat)
				if m.failure != nil || m.SetTrump == nil {
					t.Fatalf("live did not receive own declaration: %+v", m)
				}
				raw, _ := json.Marshal(own["set_trump"])
				liveRaw, _ := json.Marshal(m.SetTrump)
				var expected, actual any
				_ = json.Unmarshal(raw, &expected)
				_ = json.Unmarshal(liveRaw, &actual)
				if !reflect.DeepEqual(expected, actual) {
					t.Fatalf("host answered for bot: %s != %s", raw, liveRaw)
				}
				if err := s.applyTrumpLocked(seat, *m.SetTrump); err != nil {
					t.Fatal(err)
				}
				if s.phase != PhasePlaying || !s.table.TrumpDeclared || s.firstLeader != s.table.Leader {
					t.Fatal("declaration did not start play")
				}
			})
		}
	}
}

func TestHumanDeclarationWaitsAndResumes(t *testing.T) {
	for _, sold := range []bool{false, true} {
		s := pendingDeclaration(t, sold)
		seat := s.declarer
		s.actors[seat] = actorHuman
		for i := 0; i < 3; i++ {
			if err := s.Drive(); err != nil {
				t.Fatal(err)
			}
		}
		if s.phase != "declaration" || s.table.TrumpDeclared || len(s.table.Plays) != 0 {
			t.Fatal("human declaration silently filled")
		}
		for viewer := 0; viewer < Seats; viewer++ {
			var legal map[string]any
			if err := json.Unmarshal(legalCodes(s.table, s.phase, seat, viewer), &legal); err != nil {
				t.Fatal(err)
			}
			_, offered := legal["set_trump"]
			if offered != (viewer == seat) {
				t.Fatalf("menu leaked to seat %d", viewer)
			}
		}
		wrong := (seat + 1) % Seats
		s.actors[wrong] = actorHuman
		before := len(eventsOfType(s, protocol.TError))
		if err := s.HandleAction(wrong, action(map[string]any{"set_trump": map[string]any{"trump": nil, "first_leader": "left"}})); err != nil {
			t.Fatal(err)
		}
		if len(eventsOfType(s, protocol.TError)) != before+1 || s.table.TrumpDeclared {
			t.Fatal("wrong human seat was not visibly rejected")
		}
		if err := s.HandleAction(seat, action(map[string]any{"set_trump": map[string]any{"trump": nil, "first_leader": "left"}})); err != nil {
			t.Fatal(err)
		}
		if s.phase != PhasePlaying || s.table.Contract != king.FestaNoTrump || s.firstLeader != (seat+1)%Seats {
			t.Fatal("human declaration not applied")
		}
	}
}

func TestLiveNegativesNeverOfferDeclaration(t *testing.T) {
	for _, choice := range []string{"nulos", "frustrado"} {
		s := beginAtAuctionHand(t)
		for !s.table.Auction.Closed() {
			if err := s.table.Auction.PassBid(s.table.Auction.Current()); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.settleChoiceLocked(choice); err != nil {
			t.Fatal(err)
		}
		if s.phase == "declaration" || !s.table.TrumpDeclared || s.table.Trump != nil {
			t.Fatal("negative requires declaration")
		}
		for seat := 0; seat < Seats; seat++ {
			var l map[string]any
			_ = json.Unmarshal(legalCodes(s.table, s.phase, s.declarer, seat), &l)
			if _, offered := l["set_trump"]; offered {
				t.Fatal("negative offered leader/suit")
			}
		}
	}
}

// declarationWatcher records actual public wire frames, not private seat events.
type declarationWatcher struct{ frames []json.RawMessage }

func (w *declarationWatcher) WriteText(data []byte) error {
	w.frames = append(w.frames, append(json.RawMessage(nil), data...))
	return nil
}

func TestSpectatorSeesDeclarationWaitAndNamedOpener(t *testing.T) {
	for _, sold := range []bool{false, true} {
		s := pendingDeclaration(t, sold)
		seat := s.declarer
		watcher := &declarationWatcher{}
		s.AddObserver(watcher)
		assertPublic := func(phase string, leader *int) {
			t.Helper()
			if len(watcher.frames) == 0 {
				t.Fatal("spectator received no declaration snapshot")
			}
			var state protocol.State
			if err := json.Unmarshal(watcher.frames[len(watcher.frames)-1], &state); err != nil {
				t.Fatal(err)
			}
			wirePhase := phase
			if phase == "declaration" {
				wirePhase = PhaseAuction
			}
			if state.You != -1 || len(state.Hand) != 0 || len(state.Legal) != 0 || state.Phase != wirePhase {
				t.Fatalf("private or stale spectator state: %s", watcher.frames[len(watcher.frames)-1])
			}
			if phase == "declaration" && (state.DeclarationSeat == nil || *state.DeclarationSeat != seat) {
				t.Fatal("spectator cannot name the waiting seat")
			}
			if leader != nil && (state.FirstLeader == nil || *state.FirstLeader != *leader || state.Contract != string(king.FestaNoTrump)) {
				t.Fatal("spectator cannot see the declared contract and opener")
			}
		}
		assertPublic("declaration", nil)
		if err := s.SendStates(); err != nil {
			t.Fatal(err)
		}
		assertPublic("declaration", nil)
		if err := s.applyTrumpLocked(seat, king.TrumpDeclaration{FirstLeader: "left"}); err != nil {
			t.Fatal(err)
		}
		if err := s.SendStates(); err != nil {
			t.Fatal(err)
		}
		left := (seat + 1) % Seats
		assertPublic(PhasePlaying, &left)
	}
}

func TestDeclarationRejectsMalformedBotMenuWithoutPanic(t *testing.T) {
	s := pendingDeclaration(t, true)
	_, err := s.validateBotMove(s.declarer, map[string]any{"set_trump": map[string]any{"trump": nil, "first_leader": "self"}}, map[string]any{})
	if err == nil {
		t.Fatal("missing legal menu accepted")
	}
}

// #286: the public snapshot names the seat the table waits on, for a remote
// declaration, identically for every seat and observer.
func TestStateExpectedSeatNamesDeclarer(t *testing.T) {
	s := pendingDeclaration(t, false)
	for seat := 0; seat < Seats; seat++ {
		state := s.StateFor(seat)
		if state.ExpectedSeat == nil || *state.ExpectedSeat != s.declarer {
			t.Fatalf("seat %d: expected_seat = %v, want declarer %d", seat, state.ExpectedSeat, s.declarer)
		}
	}
}
