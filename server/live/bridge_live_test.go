package live

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"cardmaster-local/server/bridge"
	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
)

// newBridgeSession opens a bridge session whose seat 0 is a claimed human; the
// other three seats are placeholder bots.
func newBridgeSession(t *testing.T) *Session {
	t.Helper()
	room, err := hub.NewHub().Create(protocol.GameBridge)
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	s.claimed[0] = true
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	return s
}

// TestBridgeLiveFourSeatDummyRevealControlResume exercises the real action and
// per-seat snapshot paths with four humans: no bot can advance a reveal boundary.
func TestBridgeLiveFourSeatDummyRevealControlResume(t *testing.T) {
	s, owners, tokens := bridgeFourHumanDummyTable(t)
	decl, dummy := int(s.bridge.contract.Declarer), int(s.bridge.contract.Dummy)

	// Compare the entire marshalled snapshot to the private engine projection.
	// In particular, hand is always the viewer's, never another private hand.
	check := func(revealed bool) {
		t.Helper()
		for seat := 0; seat < Seats; seat++ {
			st := s.StateFor(seat)
			if got, want := fmt.Sprint(st.Hand), fmt.Sprint(cardCodes(s.bridge.round.Hand(bridge.Player(seat)))); got != want {
				t.Fatalf("seat %d private hand = %s, want %s", seat, got, want)
			}
			if !revealed {
				if st.Bridge.Dummy != nil || len(st.Hand) != 13 {
					t.Fatalf("seat %d: premature reveal or missing private hand: %+v", seat, st)
				}
			} else if d := st.Bridge.Dummy; d == nil || d.Seat != dummy || fmt.Sprint(d.Hand) != fmt.Sprint(cardCodes(s.bridge.round.Hand(bridge.Player(dummy)))) {
				t.Fatalf("seat %d: remaining dummy mismatch: %+v", seat, d)
			}
			wire, err := protocol.Encode(st)
			if err != nil {
				t.Fatal(err)
			}
			// Resume the actual hub owner, then assert the unconditional
			// fresh-connection projection instead of a cached StateFor call.
			s.room.Detach(owners[seat])
			owners[seat], err = s.room.Resume(tokens[seat])
			if err != nil {
				t.Fatal(err)
			}
			mark := len(s.Events())
			if err := s.sendState(seat); err != nil {
				t.Fatal(err)
			}
			assertBridgeDummyResumeWire(t, s, mark, seat, wire)
		}
	}
	check(false)
	play := func() {
		t.Helper()
		seat := int(s.bridge.round.Controller())
		l := legalOf(t, s, seat)
		if len(l.Play) == 0 {
			t.Fatalf("controller %d has no legal play", seat)
		}
		act(t, s, seat, fmt.Sprintf(`{"play":%q}`, l.Play[0]))
	}
	play() // opening lead: dummy is next but declarer controls it
	check(true)
	for seat := 0; seat < Seats; seat++ {
		if seat == decl {
			continue
		}
		if len(legalOf(t, s, seat).Play) != 0 {
			t.Fatalf("non-declarer %d has dummy legal plays", seat)
		}
		before, _ := json.Marshal(s.StateFor(decl))
		act(t, s, seat, fmt.Sprintf(`{"play":%q}`, legalOf(t, s, decl).Play[0]))
		e, ok := lastErrorFor(t, s, seat)
		if !ok || e.Code != protocol.ErrCodeNotYourTurn {
			t.Fatalf("seat %d dummy rejection = %+v", seat, e)
		}
		after, _ := json.Marshal(s.StateFor(decl))
		if string(before) != string(after) {
			t.Fatalf("rejected dummy play by seat %d changed state", seat)
		}
	}
	play()
	if got := len(s.StateFor(decl).Bridge.Dummy.Hand); got != 12 {
		t.Fatalf("declarer dummy play left %d cards, want 12", got)
	}
	check(true)
	// Reconnect projections at every card through three completed tricks,
	// including empty-current-trick boundaries and later dummy turns.
	for len(s.bridge.round.CompletedTricks()) < 3 {
		play()
		check(true)
	}
}

func assertBridgeDummyResumeWire(t *testing.T, s *Session, mark, seat int, want []byte) {
	t.Helper()
	frames := s.Events()[mark:]
	if len(frames) != 1 || frames[0].Type != protocol.TState || frames[0].Seat != seat {
		t.Fatalf("seat %d resume frames = %+v", seat, frames)
	}
	got, err := protocol.Encode(frames[0].Payload)
	if err != nil || string(got) != string(want) {
		t.Fatalf("seat %d resume mismatch: %s != %s (%v)", seat, got, want, err)
	}
}

// bridgeFourHumanDummyTable uses real hub owners and the public action API to
// reach the pre-opening-lead boundary, shared by the Go and browser witnesses.
func bridgeFourHumanDummyTable(t *testing.T) (*Session, [Seats]*hub.Seat, [Seats]string) {
	t.Helper()
	room, err := hub.NewHub().Create(protocol.GameBridge)
	if err != nil {
		t.Fatal(err)
	}
	var tokens [Seats]string
	var owners [Seats]*hub.Seat
	for seat := 0; seat < Seats; seat++ {
		owners[seat], tokens[seat], err = room.Join(Seats)
		if err != nil {
			t.Fatal(err)
		}
	}
	s := New(room)
	for seat := 0; seat < Seats; seat++ {
		if err := s.ClaimSeat(seat); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	dealer := int(s.bridge.board.Dealer)
	act(t, s, dealer, `{"bid":"1NT"}`)
	for i := 1; i < Seats; i++ {
		act(t, s, (dealer+i)%Seats, `{"pass":true}`)
	}
	return s, owners, tokens
}

// TestBridgeDummyBrowserDriver is an opt-in, network-free stdio bridge to the
// live engine for the guarded browser test. Every browser action is validated
// by HandleAction; every displayed state is a real addressed wire projection.
func TestBridgeDummyBrowserDriver(t *testing.T) {
	if os.Getenv("CM_BRIDGE_406_DRIVER") != "1" {
		t.Skip("stdio driver is only used by test_bridge_406_dummy_browser.py")
	}
	s, owners, tokens := bridgeFourHumanDummyTable(t)
	var err error
	publish := func() {
		t.Helper()
		var states [Seats]json.RawMessage
		for seat := 0; seat < Seats; seat++ {
			mark := len(s.Events())
			if err := s.sendState(seat); err != nil {
				t.Fatal(err)
			}
			states[seat], err = protocol.Encode(s.Events()[mark].Payload)
			if err != nil {
				t.Fatal(err)
			}
		}
		raw, err := json.Marshal(states)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("BRIDGE406 %s\n", raw)
	}
	publish()
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var cmd struct {
			Seat   int             `json:"seat"`
			Move   json.RawMessage `json:"move"`
			Resume bool            `json:"resume"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &cmd); err != nil {
			t.Fatal(err)
		}
		if cmd.Seat < 0 || cmd.Seat >= Seats {
			t.Fatal("invalid seat")
		}
		if cmd.Resume {
			before, _ := json.Marshal(s.StateFor(cmd.Seat))
			s.room.Detach(owners[cmd.Seat])
			owners[cmd.Seat], err = s.room.Resume(tokens[cmd.Seat])
			if err != nil {
				t.Fatal(err)
			}
			after, _ := json.Marshal(s.StateFor(cmd.Seat))
			if string(before) != string(after) {
				t.Fatal("resume changed private/public state")
			}
		} else if err := s.HandleAction(cmd.Seat, cmd.Move); err != nil {
			t.Fatal(err)
		}
		publish()
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}

type bridgeLegal struct {
	Bid  []string `json:"bid"`
	Pass bool     `json:"pass"`
	Play []string `json:"play"`
}

func humanMove(t *testing.T, s *Session) (json.RawMessage, bool) {
	t.Helper()
	st := s.StateFor(0)
	var l bridgeLegal
	if err := json.Unmarshal(st.Legal, &l); err != nil {
		t.Fatal(err)
	}
	switch {
	case l.Pass:
		return json.RawMessage(`{"pass":true}`), true
	case len(l.Play) > 0:
		raw, _ := json.Marshal(map[string]string{"play": l.Play[0]})
		return raw, true
	case len(l.Bid) > 0:
		raw, _ := json.Marshal(map[string]string{"bid": l.Bid[0]})
		return raw, true
	}
	return nil, false
}

// TestBridgeLiveFullMatchReachesScore plays a whole 4-board match through
// HandleAction: 13 tricks per scored board, then a partnership score.
func TestBridgeLiveFullMatchReachesScore(t *testing.T) {
	s := newBridgeSession(t)
	if err := s.Drive(); err != nil {
		t.Fatal(err)
	}
	for steps := 0; steps < 5000 && s.Phase() != PhaseMatchEnd; steps++ {
		if s.Phase() == PhaseHandEnd {
			if err := s.PlayNextHand(); err != nil {
				t.Fatal(err)
			}
			if err := s.Drive(); err != nil {
				t.Fatal(err)
			}
			continue
		}
		mv, ok := humanMove(t, s)
		if !ok {
			t.Fatalf("stuck in phase %s with no human move", s.Phase())
		}
		if err := s.HandleAction(0, mv); err != nil {
			t.Fatal(err)
		}
	}
	if s.Phase() != PhaseMatchEnd {
		t.Fatalf("match never ended, phase %s", s.Phase())
	}
	st := s.StateFor(0)
	if st.Bridge == nil || st.Bridge.Score.Boards != BridgeBoardsPerMatch {
		t.Fatalf("bridge block = %+v", st.Bridge)
	}
	if len(st.Bridge.Tricks) != 13 {
		t.Fatalf("last board tricks = %d, want 13", len(st.Bridge.Tricks))
	}
	if st.Bridge.Score.NS != -st.Bridge.Score.EW {
		t.Fatalf("score not symmetric: %+v", st.Bridge.Score)
	}
	if len(eventsOfType(s, protocol.TGameOver)) != 1 {
		t.Fatalf("want one game_over")
	}
}

// TestBridgeLiveRejectsIllegalAndHidesHands: an illegal call is rejected with a
// typed error and state re-sent; the state only ever carries the viewer's hand.
func TestBridgeLiveRejectsIllegalAndHidesHands(t *testing.T) {
	s := newBridgeSession(t)
	// Walk until it is seat 0's turn in the auction.
	if err := s.Drive(); err != nil {
		t.Fatal(err)
	}
	st := s.StateFor(0)
	if st.Phase != PhaseAuction && st.Phase != PhasePlaying {
		t.Fatalf("phase %s", st.Phase)
	}
	if len(st.Hand) != 13 {
		t.Fatalf("hand = %v", st.Hand)
	}
	if st.Bridge == nil || st.Bridge.Dummy != nil {
		t.Fatalf("dummy must be hidden before the opening lead: %+v", st.Bridge)
	}
	// A card play during the auction, and a bad bid code, are illegal.
	for _, raw := range []string{`{"play":"AS"}`, `{"bid":"9Z"}`, `{"bid":"X"}`} {
		before := len(eventsOfType(s, protocol.TError))
		if st.Legal != nil {
			var l bridgeLegal
			_ = json.Unmarshal(st.Legal, &l)
			if raw == `{"bid":"X"}` && len(l.Bid) > 0 && l.Bid[0] == "X" {
				continue
			}
		}
		if err := s.HandleAction(0, json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
		if got := len(eventsOfType(s, protocol.TError)); got != before+1 {
			t.Fatalf("%s: errors %d -> %d, want a typed rejection", raw, before, got)
		}
	}
	// Out of turn: seat 1 acts while seat 0 owes the call.
	if turn, _ := s.bridgeTurnLockedForTest(); turn == 0 {
		if err := s.HandleAction(1, json.RawMessage(`{"pass":true}`)); err != nil {
			t.Fatal(err)
		}
		e, ok := lastErrorFor(t, s, 1)
		if !ok || e.Code != protocol.ErrCodeNotYourTurn {
			t.Fatalf("out-of-turn error = %+v ok=%v", e, ok)
		}
	}
}

func (s *Session) bridgeTurnLockedForTest() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bridgeTurnLocked()
}

// bridgeDealCallCount counts the call frames recorded since the latest
// hand_started: the calls of the deal in progress, by the event trace alone.
func bridgeDealCallCount(s *Session) int {
	n := 0
	for _, e := range s.Events() {
		switch e.Type {
		case protocol.THandStarted:
			n = 0
		case protocol.TBidPlaced, protocol.TBidPassed:
			n++
		}
	}
	return n
}

// assertBridgeReviewIsCurrentDeal fails when any seat's snapshot carries more
// (or other) calls than the deal in progress produced.
func assertBridgeReviewIsCurrentDeal(t *testing.T, s *Session, label string) {
	t.Helper()
	want := bridgeDealCallCount(s)
	for seat := 0; seat < Seats; seat++ {
		st := s.StateFor(seat)
		if st.Bridge == nil {
			t.Fatalf("%s: seat %d has no bridge block", label, seat)
		}
		if len(st.Bridge.Calls) != want {
			t.Fatalf("%s: seat %d review has %d calls, the current deal made %d", label, seat, len(st.Bridge.Calls), want)
		}
		if st.HandIndex == nil || *st.HandIndex != s.HandIndex() {
			t.Fatalf("%s: seat %d snapshot is not tagged with the current deal", label, seat)
		}
	}
}

// TestBridgeLiveAuctionReviewIsPerDealAcrossBoards (#198): through a whole
// four-board match every snapshot of every seat carries exactly the calls of
// the deal in progress, at every step including the first frame of each new
// board; the server keeps one auction per deal, so no previous board's call is
// reachable by any client.
func TestBridgeLiveAuctionReviewIsPerDealAcrossBoards(t *testing.T) {
	s := newBridgeSession(t)
	if err := s.Drive(); err != nil {
		t.Fatal(err)
	}
	boards := map[int]bool{}
	for steps := 0; steps < 5000 && s.Phase() != PhaseMatchEnd; steps++ {
		if s.Phase() == PhaseHandEnd {
			if err := s.PlayNextHand(); err != nil {
				t.Fatal(err)
			}
			if err := s.Drive(); err != nil {
				t.Fatal(err)
			}
			continue
		}
		st := s.StateFor(0)
		boards[st.Bridge.Board] = true
		assertBridgeReviewIsCurrentDeal(t, s, "board "+string(rune('0'+st.Bridge.Board)))
		mv, ok := humanMove(t, s)
		if !ok {
			t.Fatalf("stuck in phase %s", s.Phase())
		}
		if err := s.HandleAction(0, mv); err != nil {
			t.Fatal(err)
		}
	}
	if len(boards) != BridgeBoardsPerMatch {
		t.Fatalf("saw boards %v, want %d", boards, BridgeBoardsPerMatch)
	}
}

// passOutBridgeBoard passes the current auction out (four passes).
func passOutBridgeBoard(t *testing.T, s *Session) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.bridge
	for i := 0; i < 4; i++ {
		if err := s.applyBridgeCallLocked(int(g.auction.Turn()), move{Pass: true}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestBridgeLiveAuctionReviewResetsOnPassOut (#198, #408): a passed-out board
// scores 0 and ends the hand; the next board starts with an empty auction.
func TestBridgeLiveAuctionReviewResetsOnPassOut(t *testing.T) {
	s := newBridgeSession(t)
	passOutBridgeBoard(t, s)
	if s.Phase() != PhaseHandEnd {
		t.Fatalf("phase %s after pass-out, want hand_end", s.Phase())
	}
	st := s.StateFor(0)
	if st.Bridge.Last == nil || !st.Bridge.Last.PassedOut || st.Bridge.Last.NS != 0 || st.Bridge.Score.NS != 0 || st.Bridge.Score.Boards != 1 {
		t.Fatalf("pass-out state last=%+v score=%+v", st.Bridge.Last, st.Bridge.Score)
	}
	s.mu.Lock()
	var row bridgeScoresRow
	if err := json.Unmarshal(s.history[len(s.history)-1], &row); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()
	if !row.PassedOut || row.NS != 0 || row.Board != 1 || row.Contract != "" {
		t.Fatalf("scoresheet row %+v", row)
	}
	if err := s.PlayNextHand(); err != nil {
		t.Fatal(err)
	}
	st = s.StateFor(0)
	if st.Bridge.Board != 2 || st.Bridge.Dealer != int(bridge.East) || st.Bridge.Vul != "ns" || len(st.Bridge.Calls) != 0 {
		t.Fatalf("next board %+v", st.Bridge)
	}
	assertBridgeReviewIsCurrentDeal(t, s, "pass-out")
}

// TestBridgeLivePassOutBoardFourEndsMatchAsTie (#408): four passed-out boards
// finish the match 0-0.
func TestBridgeLivePassOutBoardFourEndsMatchAsTie(t *testing.T) {
	s := newBridgeSession(t)
	for board := 1; board <= BridgeBoardsPerMatch; board++ {
		if got := s.StateFor(0).Bridge.Board; got != board {
			t.Fatalf("board %d, want %d", got, board)
		}
		passOutBridgeBoard(t, s)
		if board < BridgeBoardsPerMatch {
			if s.Phase() != PhaseHandEnd {
				t.Fatalf("board %d phase %s", board, s.Phase())
			}
			if err := s.PlayNextHand(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if s.Phase() != PhaseMatchEnd {
		t.Fatalf("phase %s, want match_end", s.Phase())
	}
	st := s.StateFor(0)
	if st.Bridge.Score.Boards != 4 || st.Bridge.Score.NS != 0 || st.Bridge.Score.EW != 0 {
		t.Fatalf("score %+v", st.Bridge.Score)
	}
}

// TestBridgeScoresheetReplayIsIdenticalAndCarriesNoOpenFlag (#200): the server
// pushes `scoresheet` on every board result AND on every req_scoresheet (the
// client watchdog probe, the K1 open button), to the whole room. Those frames
// are pure data: a repeat carries byte-identical rows, and neither the frame
// nor any seat snapshot has an open-panel flag, so whether the sheet opens is
// decided by the client alone (it opens only for a result it has not shown).
func TestBridgeScoresheetReplayIsIdenticalAndCarriesNoOpenFlag(t *testing.T) {
	s := newBridgeSession(t)
	if err := s.Drive(); err != nil {
		t.Fatal(err)
	}
	for steps := 0; steps < 5000 && len(s.history) == 0; steps++ {
		mv, ok := humanMove(t, s)
		if !ok {
			t.Fatalf("stuck in phase %s", s.Phase())
		}
		if err := s.HandleAction(0, mv); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.history) == 0 {
		t.Fatal("no board result produced")
	}
	scoresheets := func() []protocol.Scoresheet {
		var out []protocol.Scoresheet
		for _, e := range s.Events() {
			if e.Type != protocol.TScoresheet {
				continue
			}
			switch p := e.Payload.(type) {
			case protocol.Scoresheet:
				out = append(out, p)
			case *protocol.Scoresheet:
				out = append(out, *p)
			}
		}
		return out
	}
	before := len(scoresheets())
	if before == 0 {
		t.Fatal("the board result pushed no scoresheet")
	}
	if err := s.SendScoresheet(); err != nil { // watchdog probe answer
		t.Fatal(err)
	}
	if err := s.SendScoresheet(); err != nil { // duplicate delivery
		t.Fatal(err)
	}
	all := scoresheets()
	if len(all) != before+2 {
		t.Fatalf("got %d scoresheet frames, want %d", len(all), before+2)
	}
	first, replay := all[before-1], all[before]
	a, _ := json.Marshal(first.Rows)
	b, _ := json.Marshal(replay.Rows)
	if string(a) != string(b) || string(b) == "null" {
		t.Fatalf("replayed rows differ from the result push:\n%s\n%s", a, b)
	}
	frame, err := protocol.Encode(replay)
	if err != nil {
		t.Fatal(err)
	}
	for seat := 0; seat < Seats; seat++ {
		snap, err := protocol.Encode(s.StateFor(seat))
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range [][]byte{frame, snap} {
			var m map[string]json.RawMessage
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			for k := range m {
				if k == "open" || k == "sheet_open" || k == "show_sheet" || k == "scoresheet_open" {
					t.Fatalf("frame carries an open-panel flag %q", k)
				}
			}
		}
	}

	// A reconnect is not a sheet replay either: handleResume re-sends the
	// per-seat snapshots (SendStates, which skips a seat whose bytes and socket
	// are unchanged - always the case without a real socket here) and, only at a
	// hand/game end, the endgame trio (ReplayEndgame) - never a scoresheet
	// frame. sendState is the unconditional per-seat path a freshly resumed
	// socket gets, so the check below is not vacuous.
	mark := len(s.Events())
	if err := s.SendStates(); err != nil {
		t.Fatal(err)
	}
	for seat := 0; seat < Seats; seat++ {
		if err := s.sendState(seat); err != nil {
			t.Fatal(err)
		}
	}
	states := 0
	for _, e := range s.Events()[mark:] {
		switch e.Type {
		case protocol.TScoresheet:
			t.Fatalf("a resume snapshot re-send carried a scoresheet frame: %+v", e)
		case protocol.TState:
			states++
		}
	}
	if states < Seats {
		t.Fatalf("resume path re-sent %d state snapshots, want at least %d", states, Seats)
	}
}
