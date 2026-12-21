package live

import (
	"math/rand"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
)

func TestBeginRandomOpeningSeatsAndRematches(t *testing.T) {
	for _, game := range []string{protocol.GameKing, protocol.GameSueca, protocol.GameBridge} {
		t.Run(game, func(t *testing.T) {
			seen := [Seats]bool{}
			for seed := int64(0); seed < 32; seed++ {
				room, err := hub.NewHub().Create(game)
				if err != nil {
					t.Fatal(err)
				}
				s := NewWithSource(room, rand.NewSource(seed))
				want := rand.New(rand.NewSource(seed)).Intn(Seats)
				if err := s.BeginRandom(); err != nil {
					t.Fatal(err)
				}
				if got := s.Beneficiado(); got != want {
					t.Fatalf("seed %d: opening seat %d, want %d", seed, got, want)
				}
				seen[want] = true
				for rematch := 1; rematch <= Seats; rematch++ {
					if err := s.startNewGame(s.beneficiadoBase); err != nil {
						t.Fatal(err)
					}
					if got, next := s.Beneficiado(), (want+rematch)%Seats; got != next {
						t.Fatalf("seed %d rematch %d: seat %d, want %d", seed, rematch, got, next)
					}
				}
			}
			for seat, found := range seen {
				if !found {
					t.Errorf("opening seat %d not drawn", seat)
				}
			}
		})
	}
}

func TestBeginRandomKingSuecaRotation(t *testing.T) {
	for _, game := range []string{protocol.GameKing, protocol.GameSueca} {
		t.Run(game, func(t *testing.T) {
			room, err := hub.NewHub().Create(game)
			if err != nil {
				t.Fatal(err)
			}
			s := NewWithSource(room, rand.NewSource(5))
			s.UseBotProvider(menuBot{})
			if err := s.BeginRandom(); err != nil {
				t.Fatal(err)
			}
			first := s.Beneficiado()
			for hand := 0; hand < 2; hand++ {
				want := (first + hand) % Seats
				if game == protocol.GameSueca {
					want = (first - hand + Seats) % Seats
				}
				if got := s.Beneficiado(); got != want {
					t.Fatalf("hand %d: dealer %d, want %d", hand, got, want)
				}
				if hand == 0 {
					if err := s.Drive(); err != nil {
						t.Fatal(err)
					}
					if err := s.PlayNextHand(); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

func newRandomBridgeSession(t *testing.T, seed int64) *Session {
	t.Helper()
	room, err := hub.NewHub().Create(protocol.GameBridge)
	if err != nil {
		t.Fatal(err)
	}
	return NewWithSource(room, rand.NewSource(seed))
}

func checkBridgeRotation(t *testing.T, s *Session, seed int64, dealerFor func(int) int) {
	t.Helper()
	for board := 0; board < BridgeBoardsPerMatch; board++ {
		want := dealerFor(board)
		if got := int(s.bridge.board.Dealer); got != want || int(s.bridge.auction.Turn()) != want || s.Beneficiado() != want {
			t.Fatalf("seed=%d board=%d: dealer=%d auction=%d beneficiado=%d want=%d", seed, board, got, s.bridge.auction.Turn(), s.Beneficiado(), want)
		}
		passOutBridgeBoard(t, s)
		if board < BridgeBoardsPerMatch-1 {
			wantNext := dealerFor(board + 1)
			if got := lastHandOver(t, s).NextBeneficiado; got != wantNext {
				t.Fatalf("seed=%d board=%d: announced %d, want %d", seed, board, got, wantNext)
			}
			if err := s.PlayNextHand(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestBridgeRandomOpeningRotation(t *testing.T) {
	for seed := int64(0); seed < 16; seed++ {
		s := newRandomBridgeSession(t, seed)
		if err := s.BeginRandom(); err != nil {
			t.Fatal(err)
		}
		first := rand.New(rand.NewSource(seed)).Intn(Seats)
		checkBridgeRotation(t, s, seed, func(board int) int { return (first + board) % Seats })
	}
}

func TestBridgeBeginAtExplicitSeat(t *testing.T) {
	room, err := hub.NewHub().Create(protocol.GameBridge)
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	if err := s.BeginAt(3); err != nil {
		t.Fatal(err)
	}
	if got := s.Beneficiado(); got != 3 {
		t.Fatalf("BeginAt(3) dealer = %d", got)
	}
}
