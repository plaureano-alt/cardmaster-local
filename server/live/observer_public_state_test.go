package live

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"cardmaster-local/server/protocol"
)

type publicStateWatcher struct {
	mu     sync.Mutex
	states []protocol.State
}

func (w *publicStateWatcher) WriteText(raw []byte) error {
	var env protocol.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if env.T == protocol.TState {
		var state protocol.State
		if err := json.Unmarshal(raw, &state); err != nil {
			return err
		}
		w.mu.Lock()
		w.states = append(w.states, state)
		w.mu.Unlock()
	}
	return nil
}

func (w *publicStateWatcher) snapshots() []protocol.State {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]protocol.State(nil), w.states...)
}

func checkPublicSnapshot(t *testing.T, state protocol.State) {
	t.Helper()
	if state.You != -1 || len(state.Hand) != 0 || len(state.Legal) != 0 {
		t.Fatalf("private observer state: %+v", state)
	}
	if state.Bridge != nil {
		if len(state.Bridge.Candidates) != 0 {
			t.Fatal("observer received legal call candidates")
		}
		if state.Bridge.Claim != nil && len(state.Bridge.Claim.Hand) != 0 {
			t.Fatal("observer received the claim hand")
		}
	}
}

func TestObserverPublicSnapshotsAcrossGames(t *testing.T) {
	for _, game := range []string{protocol.GameKing, protocol.GameSueca, protocol.GameBridge} {
		t.Run(game, func(t *testing.T) {
			var s *Session
			switch game {
			case protocol.GameKing:
				s = newTestTable(t)
				if err := s.Begin(); err != nil {
					t.Fatal(err)
				}
			case protocol.GameSueca:
				s = newSuecaChoiceSession(t)
				if err := s.HandleAction(s.sueca.Dealer, json.RawMessage(`{"trump_choice":"por_cima"}`)); err != nil {
					t.Fatal(err)
				}
			case protocol.GameBridge:
				s = newBridgeSession(t)
			}
			s.EnableObserverState()
			if _, err := s.SetNick(0, "Ana"); err != nil {
				t.Fatal(err)
			}
			state := s.PublicState()
			checkPublicSnapshot(t, state)
			if state.Phase == "" || state.Names["0"] != "Ana" || state.ExpectedSeat == nil {
				t.Fatalf("missing public information: %+v", state)
			}
			if game == protocol.GameKing && (state.Contract == "" || len(state.Scores) != Seats) {
				t.Fatalf("missing King board: %+v", state)
			}
			if game == protocol.GameSueca && (state.Trump == "" || state.TrumpCard == "") {
				t.Fatalf("missing Sueca trump: %+v", state)
			}
			if game == protocol.GameBridge && (state.Bridge == nil || state.Auction == nil) {
				t.Fatalf("missing Bridge auction: %+v", state)
			}

			first := &publicStateWatcher{}
			s.AddObserver(first)
			if got := first.snapshots(); len(got) != 1 {
				t.Fatalf("initial snapshots = %d", len(got))
			} else {
				checkPublicSnapshot(t, got[0])
			}
			if err := s.SendStates(); err != nil {
				t.Fatal(err)
			}
			if got := len(first.snapshots()); got != 1 {
				t.Fatalf("unchanged snapshots = %d", got)
			}
			second := &publicStateWatcher{}
			s.AddObserver(second)
			if len(second.snapshots()) != 1 {
				t.Fatal("new observer missed its initial snapshot")
			}
			if _, err := s.SetNick(0, "Bea"); err != nil {
				t.Fatal(err)
			}
			for _, watcher := range []*publicStateWatcher{first, second} {
				got := watcher.snapshots()
				if len(got) != 2 || got[1].Names["0"] != "Bea" {
					t.Fatalf("nickname did not immediately update observer: %+v", got)
				}
			}
			if err := s.SendStates(); err != nil {
				t.Fatal(err)
			}
			for _, watcher := range []*publicStateWatcher{first, second} {
				got := watcher.snapshots()
				if len(got) != 2 || got[1].Names["0"] != "Bea" {
					t.Fatalf("changed snapshots = %+v", got)
				}
				checkPublicSnapshot(t, got[1])
			}
		})
	}
}

func TestDefaultObserverDoesNotReceiveOrdinarySnapshots(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	watcher := &publicStateWatcher{}
	s.AddObserver(watcher)
	if err := s.SendStates(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetNick(0, "Ana"); err != nil {
		t.Fatal(err)
	}
	if got := watcher.snapshots(); len(got) != 0 {
		t.Fatalf("ordinary snapshots reached default observer: %+v", got)
	}
	s.EnableObserverState()
	if err := s.SendStates(); err != nil {
		t.Fatal(err)
	}
	got := watcher.snapshots()
	if len(got) != 1 || got[0].Names["0"] != "Ana" {
		t.Fatalf("opt-in observer missed snapshot: %+v", got)
	}
	checkPublicSnapshot(t, got[0])
}

func TestFailedSeatStateStillReachesObserversAndOtherSeats(t *testing.T) {
	s := newTestTable(t)
	sock := newSockets(t, 2)
	for seat := 0; seat < 2; seat++ {
		if _, _, err := s.room.Join(Seats, sock.serverConns[seat]); err != nil {
			t.Fatal(err)
		}
		if err := s.ClaimSeat(seat); err != nil {
			t.Fatal(err)
		}
	}
	s.EnableObserverState()
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	watcher := &publicStateWatcher{}
	s.AddObserver(watcher)
	s.mu.Lock()
	s.nick[0] = "Updated"
	s.mu.Unlock()
	mark := len(s.Events())
	_ = sock.serverConns[0].Close()
	if err := s.SendStates(); err == nil {
		t.Fatal("failed seat write was not reported")
	}
	got := watcher.snapshots()
	if len(got) != 2 || got[1].Names["0"] != "Updated" {
		t.Fatalf("observer missed changed snapshot: %+v", got)
	}
	checkPublicSnapshot(t, got[1])
	received := false
	for _, event := range s.Events()[mark:] {
		if event.Type == protocol.TState && event.Seat == 1 {
			received = true
		}
	}
	if !received {
		t.Fatal("later seated player missed snapshot")
	}
}

func TestFailedSeatStateStillReachesDefaultDeclarationObserver(t *testing.T) {
	s := pendingDeclaration(t, false)
	sock := newSockets(t, 1)
	if _, _, err := s.room.Join(Seats, sock.serverConns[0]); err != nil {
		t.Fatal(err)
	}
	watcher := &publicStateWatcher{}
	s.AddObserver(watcher)
	s.mu.Lock()
	s.nick[0] = "Updated"
	s.mu.Unlock()
	_ = sock.serverConns[0].Close()
	if err := s.SendStates(); err == nil {
		t.Fatal("failed seat write was not reported")
	}
	got := watcher.snapshots()
	if len(got) != 2 || got[1].DeclarationSeat == nil || got[1].Names["0"] != "Updated" {
		t.Fatalf("default observer missed declaration snapshot: %+v", got)
	}
	checkPublicSnapshot(t, got[1])
}

func TestBridgeObserverSeesOnlyRevealedDummyDuringClaim(t *testing.T) {
	s, _, _ := bridgeFourHumanDummyTable(t)
	before := s.PublicState()
	checkPublicSnapshot(t, before)
	if before.Bridge == nil || before.Bridge.Dummy != nil || before.Contract != "1NT" {
		t.Fatalf("before lead: %+v", before)
	}
	seat := int(s.bridge.round.Controller())
	play := legalOf(t, s, seat).Play[0]
	act(t, s, seat, fmt.Sprintf(`{"play":%q}`, play))
	after := s.PublicState()
	checkPublicSnapshot(t, after)
	if after.Bridge.Dummy == nil || len(after.Bridge.Dummy.Hand) != 13 || after.Trick == nil {
		t.Fatalf("after lead: %+v", after)
	}
	decl := int(s.bridge.contract.Declarer)
	act(t, s, decl, `{"claim":{"tricks":13}}`)
	claim := s.PublicState()
	checkPublicSnapshot(t, claim)
	if claim.Bridge.Claim == nil || claim.Bridge.Claim.Seat != decl {
		t.Fatalf("missing public claim: %+v", claim.Bridge.Claim)
	}
	voter := (decl + 1) % Seats
	if len(s.StateFor(voter).Bridge.Claim.Hand) == 0 {
		t.Fatal("fixture did not expose the claim hand to a voter")
	}
	s.mu.Lock()
	s.bridge.claim.Voters = append(s.bridge.claim.Voters, -1, Seats)
	for _, invalid := range []int{-1, Seats} {
		if len(s.bridgeClaimInfoLocked(invalid).Hand) != 0 {
			t.Fatalf("invalid viewer %d received claim hand", invalid)
		}
	}
	s.mu.Unlock()
}
