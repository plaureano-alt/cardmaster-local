package live

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"cardmaster-local/server/bridge"
)

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func mustBridgePlayState(t *testing.T, openingLeadPlayed bool) (*Session, bridge.Contract) {
	t.Helper()
	s := newBridgeSession(t)
	board := bridge.Deal(11, 0)
	auction := bridge.NewAuction(board.Dealer)
	for _, c := range []bridge.Call{
		bridge.BidCall(1, bridge.NoTrump),
		bridge.PassCall,
		bridge.PassCall,
		bridge.PassCall,
	} {
		if err := auction.Make(c); err != nil {
			t.Fatalf("auction.Make(%s): %v", c, err)
		}
	}
	con, ok := auction.Contract()
	if !ok {
		t.Fatal("auction did not settle to a contract")
	}
	round := bridge.NewRound(board, con)
	if openingLeadPlayed {
		legal := round.Legal()
		if len(legal) == 0 {
			t.Fatal("opening leader has no legal card")
		}
		if err := round.Play(legal[0]); err != nil {
			t.Fatalf("opening lead play: %v", err)
		}
	}
	s.mu.Lock()
	s.bridge.board = board
	s.bridge.auction = auction
	s.bridge.round = round
	s.bridge.contract = con
	s.bridge.hasCon = true
	s.phase = PhasePlaying
	s.mu.Unlock()
	return s, con
}

func TestBuildBridgeBotViewAuctionShape(t *testing.T) {
	s := newBridgeSession(t)
	s.mu.Lock()
	if err := s.bridge.auction.Make(bridge.BidCall(1, bridge.Clubs)); err != nil {
		s.mu.Unlock()
		t.Fatalf("seed auction call 1C: %v", err)
	}
	if err := s.bridge.auction.Make(bridge.PassCall); err != nil {
		s.mu.Unlock()
		t.Fatalf("seed auction call P: %v", err)
	}
	s.mu.Unlock()

	view, err := s.buildBridgeBotView(0)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("bridge bot view keys: %v", sortedKeys(view))

	if got, _ := view["phase"].(string); got != "auction" {
		t.Fatalf("phase = %q, want auction", got)
	}
	calls, ok := view["calls"].([]any)
	if !ok || len(calls) != 2 || calls[0] != "1C" || calls[1] != "P" {
		t.Fatalf("calls = %#v", view["calls"])
	}
	if hand, _ := view["hand"].([]any); len(hand) != 13 {
		t.Fatalf("hand size = %d, want 13", len(hand))
	}
	if dummyHand, ok := view["dummy_hand"]; !ok || dummyHand != nil {
		t.Fatalf("dummy hand should be hidden in auction, got %#v", dummyHand)
	}
}

func TestBuildBridgeBotViewPlayBeforeOpeningLeadHidesDummy(t *testing.T) {
	s, con := mustBridgePlayState(t, false)
	view, err := s.buildBridgeBotView(int(con.Declarer))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := view["phase"].(string); got != "play" {
		t.Fatalf("phase = %q, want play", got)
	}
	if dummyHand, ok := view["dummy_hand"]; !ok || dummyHand != nil {
		t.Fatalf("dummy hand should be hidden before opening lead, got %#v", dummyHand)
	}
	if table, _ := view["table"].([]any); len(table) != 0 {
		t.Fatalf("completed table should be empty, got %#v", view["table"])
	}
}

func TestBuildBridgeBotViewPlayAfterOpeningLeadExposesDummy(t *testing.T) {
	s, con := mustBridgePlayState(t, true)
	for _, seat := range []int{int(con.Declarer), int(con.Dummy)} {
		view, err := s.buildBridgeBotView(seat)
		if err != nil {
			t.Fatalf("seat %d: %v", seat, err)
		}
		dummy, ok := view["dummy_hand"].([]any)
		if !ok || len(dummy) == 0 {
			t.Fatalf("seat %d dummy hand = %#v, want exposed dummy cards", seat, view["dummy_hand"])
		}
	}
}

func TestBuildBridgeBotViewPlayPhaseLeaksNoUnplayedHiddenCard(t *testing.T) {
	// The auction-phase leak test cannot see much: nothing is on the table yet.
	// This is the assertion that matters once a BotClaude port starts reading
	// the view: mid-play, every card still hidden by the rules must be absent
	// from the marshalled view.  A view that carried a partner's or an
	// opponent's remaining cards would let a bot bid and play on information no
	// player at the table may see.
	s, con := mustBridgePlayState(t, true)
	s.mu.Lock()
	round := s.bridge.round
	// Advance several tricks so `table` carries real history and hands shrink.
	for played := 0; played < 9; played++ {
		legal := round.Legal()
		if len(legal) == 0 {
			break
		}
		if err := round.Play(legal[0]); err != nil {
			s.mu.Unlock()
			t.Fatalf("play %d: %v", played, err)
		}
	}
	_, revealed := round.DummyReveal()
	s.mu.Unlock()

	for seat := 0; seat < Seats; seat++ {
		view, err := s.buildBridgeBotView(seat)
		if err != nil {
			t.Fatalf("seat %d: %v", seat, err)
		}
		raw, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		js := string(raw)
		s.mu.Lock()
		hidden := make([]string, 0, 40)
		for other := 0; other < Seats; other++ {
			if other == seat {
				continue
			}
			// Only the dummy's cards stop being hidden once the opening lead is
			// on the table.  Declarer's hand stays hidden from the defenders,
			// so it is deliberately NOT excused here.
			if revealed && other == int(con.Dummy) {
				continue
			}
			for _, c := range round.Hand(bridge.Player(other)) {
				hidden = append(hidden, c.String())
			}
		}
		s.mu.Unlock()
		if len(hidden) == 0 {
			t.Fatalf("seat %d: no hidden cards left to test, the fixture is empty", seat)
		}
		for _, token := range hidden {
			if strings.Contains(js, `"`+token+`"`) {
				t.Fatalf("seat %d view leaks a card still held by another seat: %s", seat, token)
			}
		}
	}
}

func TestBuildBridgeBotViewDoesNotLeakOtherHandsInJSON(t *testing.T) {
	s := newBridgeSession(t)
	seat := 1
	view, err := s.buildBridgeBotView(seat)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	js := string(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	for other := 0; other < Seats; other++ {
		if other == seat {
			continue
		}
		for _, c := range s.bridge.board.Hands[other] {
			token := `"` + c.String() + `"`
			if strings.Contains(js, token) {
				t.Fatalf("leaked hidden card from seat %d: %s in %s", other, c, js)
			}
		}
	}
}

// TestBuildBridgeBotViewCarriesTrickInProgress is the card-history doctrine
// test: no bridge player worth salt plays without seeing the cards already
// played, and that includes the ones already on the table in the trick it is
// answering. Before this, `table` carried only completed tricks, so a defender
// could not see the lead it had to follow.
func TestBuildBridgeBotViewCarriesTrickInProgress(t *testing.T) {
	s, _ := mustBridgePlayState(t, true)
	s.mu.Lock()
	round := s.bridge.round
	for played := 0; played < 2; played++ {
		legal := round.Legal()
		if len(legal) == 0 {
			s.mu.Unlock()
			t.Fatal("no legal card to build a partial trick with")
		}
		if err := round.Play(legal[0]); err != nil {
			s.mu.Unlock()
			t.Fatalf("play %d: %v", played, err)
		}
	}
	cur := round.CurrentTrick()
	completed := len(round.CompletedTricks())
	s.mu.Unlock()

	for seat := 0; seat < Seats; seat++ {
		view, err := s.buildBridgeBotView(seat)
		if err != nil {
			t.Fatalf("seat %d: %v", seat, err)
		}
		current, ok := view["current"].(map[string]any)
		if !ok {
			t.Fatalf("seat %d view has no current trick: %#v", seat, view["current"])
		}
		if got := current["leader"]; got != int(cur.Leader) {
			t.Fatalf("seat %d current leader = %v, want %d", seat, got, int(cur.Leader))
		}
		cards, ok := current["cards"].([]any)
		if !ok || len(cards) != len(cur.Cards) {
			t.Fatalf("seat %d current cards = %#v, want %d played", seat, current["cards"], len(cur.Cards))
		}
		for i, raw := range cards {
			play, ok := raw.(map[string]any)
			if !ok {
				t.Fatalf("seat %d current card %d = %#v", seat, i, raw)
			}
			if wantSeat := (int(cur.Leader) + i) % 4; play["seat"] != wantSeat {
				t.Fatalf("seat %d current card %d seat = %v, want %d", seat, i, play["seat"], wantSeat)
			}
			if play["card"] != cur.Cards[i].String() {
				t.Fatalf("seat %d current card %d = %v, want %s", seat, i, play["card"], cur.Cards[i].String())
			}
		}
		// The cards in progress are NOT also counted as completed tricks, and
		// the seat's own hand still holds exactly what it has not played.
		if table, _ := view["table"].([]any); len(table) != completed {
			t.Fatalf("seat %d completed tricks = %d, want %d", seat, len(table), completed)
		}
		left, ok := view["tricks_left"].(int)
		if !ok || left != 13-completed {
			t.Fatalf("seat %d tricks_left = %v, want %d", seat, view["tricks_left"], 13-completed)
		}
		hand, _ := view["hand"].([]any)
		// The seat's own pile is 13 minus the completed tricks, minus one more
		// if it has already played to the trick in progress.
		playedBySeat := 0
		for i := range cur.Cards {
			if (int(cur.Leader)+i)%4 == seat {
				playedBySeat = 1
				break
			}
		}
		if want := 13 - completed - playedBySeat; len(hand) != want {
			t.Fatalf("seat %d hand size = %d, want %d", seat, len(hand), want)
		}
	}
	// The fixture really is mid-trick, otherwise the assertions above prove
	// nothing.
	if len(cur.Cards) == 0 || len(cur.Cards) == 4 {
		t.Fatalf("fixture trick has %d cards, want a partial trick", len(cur.Cards))
	}
}

// TestBuildBridgeBotViewCarriesMatchTotals: a pair bidding a game or a slam
// needs to know what the match already gave them, so the view carries the same
// running totals the players' scoreboard shows — both sides and this seat's.
func TestBuildBridgeBotViewCarriesMatchTotals(t *testing.T) {
	s := newBridgeSession(t)
	s.mu.Lock()
	s.totalBySeat = []int{420, -420, 420, -420}
	s.mu.Unlock()
	for seat := 0; seat < Seats; seat++ {
		view, err := s.buildBridgeBotView(seat)
		if err != nil {
			t.Fatalf("seat %d: %v", seat, err)
		}
		sc, ok := view["scores"].(map[string]any)
		if !ok {
			t.Fatalf("seat %d scores = %#v", seat, view["scores"])
		}
		wantYou := 420
		if seat == int(bridge.East) || seat == int(bridge.West) {
			wantYou = -420
		}
		if sc["ns"] != 420 || sc["ew"] != -420 || sc["you"] != wantYou {
			t.Fatalf("seat %d scores = %#v, want ns 420 ew -420 you %d", seat, sc, wantYou)
		}
	}
}
