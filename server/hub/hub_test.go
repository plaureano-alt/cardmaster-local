package hub

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"sync"
	"testing"
	"time"

	"cardmaster-local/server/protocol"
)

// codeRE and tokenRE are the §2 wire shapes: WORD-DD and 32 hex characters.
var (
	codeRE  = regexp.MustCompile(`^[A-Z]+-[0-9]{2}$`)
	tokenRE = regexp.MustCompile(`^[0-9a-f]{32}$`)
	wordRE  = regexp.MustCompile(`^[A-Z]+$`)
)

// event is one recorded listener callback.
type event struct {
	Room    string
	Type    string
	Payload any
}

// recorder is a Listener that keeps every event it hears and mirrors
// seat_rescued into a channel so tests can block on a rescue.
type recorder struct {
	mu      sync.Mutex
	events  []event
	rescued chan event
}

func newRecorder() *recorder { return &recorder{rescued: make(chan event, 32)} }

func (r *recorder) OnRoomEvent(roomCode, eventType string, payload any) {
	e := event{Room: roomCode, Type: eventType, Payload: payload}
	r.mu.Lock()
	r.events = append(r.events, e)
	r.mu.Unlock()
	if eventType == protocol.TSeatRescued {
		select {
		case r.rescued <- e:
		default:
		}
	}
}

// of returns every recorded event of one type.
func (r *recorder) of(eventType string) []event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []event
	for _, e := range r.events {
		if e.Type == eventType {
			out = append(out, e)
		}
	}
	return out
}

// count is how many events of one type were recorded.
func (r *recorder) count(eventType string) int { return len(r.of(eventType)) }

// snapshot copies the recorded events.
func (r *recorder) snapshot() []event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]event(nil), r.events...)
}

// waitRescued blocks for the next seat_rescued event.
func (r *recorder) waitRescued(t *testing.T, d time.Duration) event {
	t.Helper()
	select {
	case e := <-r.rescued:
		return e
	case <-time.After(d):
		t.Fatalf("no seat_rescued event within %v", d)
		return event{}
	}
}

// TestEmbeddedWordList checks the word list codes are drawn from (§2).
func TestEmbeddedWordList(t *testing.T) {
	if len(roomWords) < 32 {
		t.Fatalf("word list has %d entries, need >= 32", len(roomWords))
	}
	seen := map[string]bool{}
	for _, w := range roomWords {
		if !wordRE.MatchString(w) {
			t.Errorf("word %q is not uppercase letters", w)
		}
		if seen[w] {
			t.Errorf("word %q listed twice", w)
		}
		seen[w] = true
	}
}

// TestCreateCodesUniqueAndFormat mints 200 rooms and checks the code shape.
func TestCreateCodesUniqueAndFormat(t *testing.T) {
	h := NewHub()
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		room, err := h.Create(protocol.GameKing)
		if err != nil {
			t.Fatalf("Create #%d: %v", i, err)
		}
		if !codeRE.MatchString(room.Code) {
			t.Fatalf("code %q does not match [A-Z]+-[0-9]{2}", room.Code)
		}
		if seen[room.Code] {
			t.Fatalf("code %q minted twice", room.Code)
		}
		seen[room.Code] = true
		if room.Game() != protocol.GameKing {
			t.Fatalf("game = %q, want %q", room.Game(), protocol.GameKing)
		}
		if room.SeatCount() != 0 {
			t.Fatalf("fresh room has %d seats, want 0 (the first Join sizes it)", room.SeatCount())
		}
	}
	if h.Count() != 200 {
		t.Fatalf("Count = %d, want 200", h.Count())
	}
	codes := h.Codes()
	sort.Strings(codes)
	if len(codes) != 200 || codes[0] != h.Codes()[0] {
		t.Fatalf("Codes() = %d entries, not sorted/unique", len(codes))
	}
	if _, err := h.Room(codes[0]); err != nil {
		t.Fatalf("Room(%s): %v", codes[0], err)
	}
}

// TestCreateConcurrentCodesUnique hammers Create from many goroutines.
func TestCreateConcurrentCodesUnique(t *testing.T) {
	h := NewHub()
	const n = 64
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		codes = map[string]bool{}
	)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			room, err := h.Create(protocol.GameKing)
			if err != nil {
				t.Errorf("Create: %v", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if codes[room.Code] {
				t.Errorf("duplicate code %s", room.Code)
			}
			codes[room.Code] = true
		}()
	}
	wg.Wait()
	if len(codes) != n {
		t.Fatalf("minted %d codes, want %d", len(codes), n)
	}
}

// TestRoomAndDeleteLifecycle covers Room lookup, Delete and code retirement.
func TestRoomAndDeleteLifecycle(t *testing.T) {
	h := NewHub()
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if got, err := h.Room(room.Code); err != nil || got != room {
		t.Fatalf("Room(%s) = %p, %v", room.Code, got, err)
	}
	if _, err := h.Room("KITCHEN-00"); ErrorCode(err) != protocol.ErrCodeBadCode {
		t.Fatalf("bad code err = %v (code %q)", err, ErrorCode(err))
	}
	if _, err := h.Room("GHOST-07"); ErrorCode(err) != protocol.ErrCodeNoRoom {
		t.Fatalf("missing room err = %v (code %q)", err, ErrorCode(err))
	}
	if err := h.Delete(room.Code); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := h.Room(room.Code); ErrorCode(err) != protocol.ErrCodeNoRoom {
		t.Fatalf("after Delete err = %v", err)
	}
	if err := h.Delete(room.Code); ErrorCode(err) != protocol.ErrCodeNoRoom {
		t.Fatalf("double Delete err = %v", err)
	}
	// A code that was ever minted is never handed out again.
	for i := 0; i < 50; i++ {
		next, err := h.Create(protocol.GameKing)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if next.Code == room.Code {
			t.Fatalf("retired code %s was re-minted", room.Code)
		}
	}
}

// TestJoinFillsLowestSeatThenRoomFull is the headline §5 room_full case.
func TestJoinFillsLowestSeatThenRoomFull(t *testing.T) {
	h := NewHub()
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	tokens := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		seat, token, err := room.Join(4)
		if err != nil {
			t.Fatalf("Join %d: %v", i, err)
		}
		if seat.Index != i {
			t.Fatalf("Join %d filled seat %d, want %d", i, seat.Index, i)
		}
		if !tokenRE.MatchString(token) {
			t.Fatalf("token %q is not 32 hex chars", token)
		}
		if room.SeatToken(i) != token || seat.Token != token {
			t.Fatalf("seat token %q, room says %q, want %q", seat.Token, room.SeatToken(i), token)
		}
		// A seat joined without a socket is disconnected, not connected.
		if state := room.SeatState(i); state != SeatDisconnected {
			t.Fatalf("state = %q, want disconnected", state)
		}
		tokens = append(tokens, token)
	}
	if room.SeatCount() != 4 {
		t.Fatalf("SeatCount = %d, want 4", room.SeatCount())
	}
	for i := 1; i < len(tokens); i++ {
		if tokens[i] == tokens[i-1] {
			t.Fatalf("tokens %q and %q are identical", tokens[i-1], tokens[i])
		}
	}

	seat, token, err := room.Join(4)
	if err == nil {
		t.Fatalf("fifth Join succeeded: seat %d token %s", seat.Index, token)
	}
	if ErrorCode(err) != protocol.ErrCodeRoomFull {
		t.Fatalf("err = %v, code %q; want room_full", err, ErrorCode(err))
	}
	if !errors.Is(err, ErrRoomFull) {
		t.Fatalf("err %v does not wrap ErrRoomFull", err)
	}

	if got := rec.count(protocol.TSeatAssigned); got != 4 {
		t.Fatalf("seat_assigned events = %d, want 4", got)
	}
	if got := rec.count(protocol.TSeatState); got != 4 {
		t.Fatalf("seat_state events = %d, want 4", got)
	}
	roomEvents := rec.of(protocol.TRoom)
	last, ok := roomEvents[len(roomEvents)-1].Payload.(protocol.Room)
	if !ok {
		t.Fatalf("room payload %T", roomEvents[len(roomEvents)-1].Payload)
	}
	if last.Code != room.Code || last.Game != protocol.GameKing {
		t.Fatalf("room payload = %+v", last)
	}
	if len(last.Seats) != 4 {
		t.Fatalf("roster has %d seats, want 4", len(last.Seats))
	}
	for _, s := range last.Seats {
		// These joins have no sockets: token ownership is not a live human.
		if s.Conn != protocol.ConnDisconnected {
			t.Fatalf("roster seat %d conn %q, want disconnected", s.I, s.Conn)
		}
	}
}

// TestJoinSeatCountMismatch guards against a game changing the table size.
func TestJoinSeatCountMismatch(t *testing.T) {
	h := NewHub()
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, _, err := room.Join(4); err != nil {
		t.Fatalf("Join: %v", err)
	}
	if _, _, err := room.Join(3); err == nil || ErrorCode(err) != protocol.ErrCodeBadCode {
		t.Fatalf("seat count err = %v, code %q", err, ErrorCode(err))
	}
	if _, _, err := room.Join(0); !errors.Is(err, ErrBadSeatCount) {
		t.Fatalf("Join(0) err = %v", err)
	}
	if _, _, err := room.Join(MaxSeats + 1); !errors.Is(err, ErrBadSeatCount) {
		t.Fatalf("Join(MaxSeats+1) err = %v", err)
	}
}

// TestResumeReattachesAfterFakeDetach covers resume plus seat_taken semantics.
func TestResumeReattachesAfterFakeDetach(t *testing.T) {
	h := NewHub(NewGrace(time.Hour))
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sock := newSockets(t, 2)
	seat, token, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if room.SeatState(seat.Index) != SeatConnected {
		t.Fatalf("state after join = %q", room.SeatState(seat.Index))
	}

	// The read loop ended: the transport marks the seat disconnected.
	room.Detach(seat)
	if room.SeatState(seat.Index) != SeatDisconnected {
		t.Fatalf("state after detach = %q", room.SeatState(seat.Index))
	}
	if !seat.gracePending() {
		t.Fatal("detach did not start a grace timer")
	}
	if got := rec.count(protocol.TSeatState); got != 2 {
		t.Fatalf("seat_state events = %d, want 2 (join + detach)", got)
	}

	resumed, err := room.Resume(token, sock.serverConns[1])
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if resumed != seat {
		t.Fatalf("Resume returned seat %p, want %p", resumed, seat)
	}
	if room.SeatState(seat.Index) != SeatConnected {
		t.Fatalf("state after resume = %q", room.SeatState(seat.Index))
	}
	if seat.gracePending() {
		t.Fatal("resume must stop the grace timer")
	}
	// The reattached socket receives the resume frames.
	nextType(t, sock.clients[1], protocol.TSeatAssigned)
	nextType(t, sock.clients[1], protocol.TSeatState)

	if _, err := room.Resume("deadbeefdeadbeefdeadbeefdeadbeef", sock.serverConns[1]); ErrorCode(err) != protocol.ErrCodeSeatTaken {
		t.Fatalf("unknown token err = %v, code %q", err, ErrorCode(err))
	}
	if _, err := room.Resume(""); ErrorCode(err) != protocol.ErrCodeSeatTaken {
		t.Fatalf("empty token err = %v, code %q", err, ErrorCode(err))
	}
	if _, err := room.Resume(""); !errors.Is(err, ErrSeatTaken) {
		t.Fatal("Resume must wrap ErrSeatTaken")
	}
}

// TestGraceExpiryProducesBotEvent uses a 50 ms grace and asserts exactly one
// seat_rescued {reason:"timeout"} plus the bot state.
func TestGraceExpiryProducesBotEvent(t *testing.T) {
	h := NewHub(NewGrace(50 * time.Millisecond))
	if h.graceDuration() != 50*time.Millisecond {
		t.Fatalf("grace = %v", h.graceDuration())
	}
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sock := newSockets(t, 2)
	seat, _, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	other, _, err := room.Join(4, sock.serverConns[1])
	if err != nil {
		t.Fatalf("Join 2: %v", err)
	}

	room.Detach(seat)
	ev := rec.waitRescued(t, 2*time.Second)
	rescued, ok := ev.Payload.(protocol.SeatRescued)
	if !ok {
		t.Fatalf("payload %T", ev.Payload)
	}
	if rescued.Seat != seat.Index {
		t.Fatalf("rescued seat %d, want %d", rescued.Seat, seat.Index)
	}
	if rescued.Reason != RescueTimeout {
		t.Fatalf("reason = %q, want %q", rescued.Reason, RescueTimeout)
	}
	if ev.Room != room.Code {
		t.Fatalf("event room = %q, want %q", ev.Room, room.Code)
	}
	if room.SeatState(seat.Index) != SeatBot {
		t.Fatalf("state = %q, want bot", room.SeatState(seat.Index))
	}
	for _, s := range room.Seats() {
		switch s.I {
		case seat.Index:
			if s.Conn != protocol.ConnBot {
				t.Fatalf("roster conn = %q, want bot", s.Conn)
			}
		case other.Index:
			if s.Conn != protocol.ConnHuman {
				t.Fatalf("roster conn = %q, want human", s.Conn)
			}
		}
	}
	if seat.gracePending() {
		t.Fatal("rescue must clear the timer")
	}

	// §2 v0.4: timeout rescue keeps the token; reclamation is checked below
	// after asserting the rescue's exact event counts.
	token := room.SeatToken(seat.Index)
	if token == "" {
		t.Fatal("timeout rescue destroyed the token")
	}

	// The grace expiry has effect exactly once.
	time.Sleep(200 * time.Millisecond)
	if got := rec.count(protocol.TSeatRescued); got != 1 {
		t.Fatalf("seat_rescued events = %d, want 1", got)
	}
	if got := rec.count(protocol.TSeatState); got != 4 {
		t.Fatalf("seat_state events = %d, want 4 (2 joins + detach + rescue)", got)
	}
	if resumed, err := room.Resume(token, sock.serverConns[0]); err != nil || resumed != seat {
		t.Fatalf("timeout-rescued token must resume its seat: seat=%p err=%v", resumed, err)
	}
	if room.SeatState(seat.Index) != SeatConnected {
		t.Fatal("timeout reclaim did not restore connected human")
	}
}

// TestGraceStoppedOnResume proves no zombie bot appears after a resume.
func TestGraceStoppedOnResume(t *testing.T) {
	h := NewHub(NewGrace(30 * time.Millisecond))
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sock := newSockets(t, 1)
	seat, token, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	room.Detach(seat)
	if _, err := room.Resume(token, sock.serverConns[0]); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	time.Sleep(250 * time.Millisecond)
	if room.SeatState(seat.Index) != SeatConnected {
		t.Fatalf("state = %q, want connected (zombie bot!)", room.SeatState(seat.Index))
	}
	if got := rec.count(protocol.TSeatRescued); got != 0 {
		t.Fatalf("rescue events = %d, want 0", got)
	}
	if seat.gracePending() {
		t.Fatal("grace timer still armed after resume")
	}
	// Detach and leave: the timer is stopped again, no rescue either way.
	room.Detach(seat)
	if _, err := room.Resume(token, sock.serverConns[0]); err != nil {
		t.Fatalf("second Resume: %v", err)
	}
	time.Sleep(150 * time.Millisecond)
	if room.SeatState(seat.Index) != SeatConnected {
		t.Fatalf("state = %q after second resume", room.SeatState(seat.Index))
	}
}

// TestLeaveMidHandRescuesWithReasonLeft is the §3 immediate-rescue case.
func TestLeaveMidHandRescuesWithReasonLeft(t *testing.T) {
	h := NewHub(NewGrace(time.Hour))
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	seat, _, err := room.Join(4)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	room.StartHand(3)
	if !room.HandInPlay() || room.HandIndex() != 3 {
		t.Fatalf("hand = %d inPlay=%v", room.HandIndex(), room.HandInPlay())
	}
	if err := room.Leave(seat); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	if room.SeatState(seat.Index) != SeatBot {
		t.Fatalf("state = %q, want bot", room.SeatState(seat.Index))
	}
	ev := rec.waitRescued(t, time.Second)
	rescued := ev.Payload.(protocol.SeatRescued)
	if rescued.Reason != RescueLeft {
		t.Fatalf("reason = %q, want %q", rescued.Reason, RescueLeft)
	}
	if rescued.Seat != seat.Index {
		t.Fatalf("seat = %d, want %d", rescued.Seat, seat.Index)
	}
	if got := rec.count(protocol.TSeatRescued); got != 1 {
		t.Fatalf("rescue events = %d, want 1", got)
	}
	// A rescued seat's token is spent.
	if _, err := room.Resume(seat.Token); ErrorCode(err) != protocol.ErrCodeSeatTaken {
		t.Fatalf("resume after rescue err = %v", err)
	}
	// Leaving twice is an error, not a silent no-op.
	if err := room.Leave(seat); ErrorCode(err) != protocol.ErrCodeSeatTaken {
		t.Fatalf("second Leave err = %v, code %q", err, ErrorCode(err))
	}
	room.EndHand()
	if room.HandInPlay() {
		t.Fatal("EndHand left the hand in play")
	}
	if got := rec.count(protocol.TSeatRescued); got != 1 {
		t.Fatalf("rescue events = %d, want 1", got)
	}
}

// TestLeaveDetachedSeatStopsGrace: leaving while the grace runs must not leave
// a timer that rescues a seat nobody occupies any more.
func TestLeaveDetachedSeatStopsGrace(t *testing.T) {
	h := NewHub(NewGrace(40 * time.Millisecond))
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sock := newSockets(t, 1)
	seat, _, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	room.Detach(seat)
	if !seat.gracePending() {
		t.Fatal("Detach must arm the grace timer")
	}
	if err := room.Leave(seat); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	if seat.gracePending() {
		t.Fatal("Leave must stop the grace timer")
	}
	time.Sleep(250 * time.Millisecond)
	if got := rec.count(protocol.TSeatRescued); got != 0 {
		t.Fatalf("rescue events = %d, want 0", got)
	}
	if room.SeatState(seat.Index) != SeatGone {
		t.Fatalf("state = %q, want gone", room.SeatState(seat.Index))
	}
}

// TestLeaveBeforeHandFreesSeat covers the "gone" path and room cleanup (§2).
func TestLeaveBeforeHandFreesSeat(t *testing.T) {
	h := NewHub()
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	seats := make([]*Seat, 0, 4)
	for i := 0; i < 4; i++ {
		seat, _, err := room.Join(4)
		if err != nil {
			t.Fatalf("Join: %v", err)
		}
		seats = append(seats, seat)
	}
	for i, seat := range seats {
		if err := room.Leave(seat); err != nil {
			t.Fatalf("Leave %d: %v", i, err)
		}
		if room.SeatState(seat.Index) != SeatGone {
			t.Fatalf("state = %q, want gone", room.SeatState(seat.Index))
		}
		if room.SeatToken(seat.Index) != "" {
			t.Fatal("a gone seat must not keep a token")
		}
	}
	if got := rec.count(protocol.TSeatRescued); got != 0 {
		t.Fatalf("lobby leave must not rescue, got %d events", got)
	}
	// §2: a room whose seats are all gone is deleted.
	if _, err := h.Room(room.Code); ErrorCode(err) != protocol.ErrCodeNoRoom {
		t.Fatalf("all-gone room still live: %v", err)
	}
}

// TestRejoinAfterLeaveTakesLowestFreeSeat checks freed seats are reused with a
// fresh token and the stale token stops working.
func TestRejoinAfterLeaveTakesLowestFreeSeat(t *testing.T) {
	h := NewHub()
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, _, err := room.Join(4); err != nil {
		t.Fatalf("Join: %v", err)
	}
	second, staleToken, err := room.Join(4)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if err := room.Leave(second); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	rejoined, freshToken, err := room.Join(4)
	if err != nil {
		t.Fatalf("re-Join: %v", err)
	}
	if rejoined.Index != second.Index {
		t.Fatalf("rejoined seat %d, want %d", rejoined.Index, second.Index)
	}
	if freshToken == staleToken {
		t.Fatal("rejoin reused the old token")
	}
	if _, err := room.Resume(staleToken); ErrorCode(err) != protocol.ErrCodeSeatTaken {
		t.Fatalf("stale token resume err = %v, code %q", err, ErrorCode(err))
	}
	if _, err := room.Resume(freshToken); err != nil {
		t.Fatalf("fresh token resume: %v", err)
	}
}

// TestSendAndBroadcastDelivery checks the encoder path and per-seat mutexes.
func TestSendAndBroadcastDelivery(t *testing.T) {
	h := NewHub()
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sock := newSockets(t, 3)
	seats := make([]*Seat, 0, 3)
	for i := 0; i < 3; i++ {
		seat, _, err := room.Join(4, sock.serverConns[i])
		if err != nil {
			t.Fatalf("Join: %v", err)
		}
		seats = append(seats, seat)
	}

	// Drain the frames the lifecycle already queued, asserting their order:
	// each join sends seat_assigned to the seat, then seat_state and room to
	// every connected seat.
	drain(t, sock.clients[0], 7) // own assigned/state/room + 2 later joins × 2
	drain(t, sock.clients[1], 5) // own assigned/state/room + 1 later join × 2
	drain(t, sock.clients[2], 3) // own assigned/state/room

	if err := room.Send(seats[0], protocol.State{You: 0, Phase: protocol.PhaseLobby}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if err := room.SendToSeat(1, protocol.SeatState{Seat: 1, State: SeatConnected}); err != nil {
		t.Fatalf("SendToSeat: %v", err)
	}
	if err := room.Broadcast(protocol.Room{Code: room.Code, Game: room.Game()}); err != nil {
		t.Fatalf("Broadcast: %v", err)
	}

	nextType(t, sock.clients[0], protocol.TState)
	nextType(t, sock.clients[0], protocol.TRoom)
	nextType(t, sock.clients[1], protocol.TSeatState)
	nextType(t, sock.clients[1], protocol.TRoom)
	nextType(t, sock.clients[2], protocol.TRoom)

	// A seat with no live socket drops the message instead of erroring.
	quiet, _, err := room.Join(4)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if err := room.Send(quiet, protocol.State{You: quiet.Index}); err != nil {
		t.Fatalf("Send to unattached seat: %v", err)
	}
	// The quiet join still announced the seat to the live sockets.
	nextType(t, sock.clients[0], protocol.TSeatState)
	nextType(t, sock.clients[0], protocol.TRoom)
	if err := room.Send(nil, protocol.State{}); err == nil {
		t.Fatal("Send to a nil seat should fail")
	}
	if err := room.SendToSeat(99, protocol.State{}); !errors.Is(err, ErrBadSeatCount) {
		t.Fatalf("SendToSeat out of range err = %v", err)
	}
	if err := room.Send(seats[0], "not a message"); err == nil {
		t.Fatal("Send of a non-message should fail")
	}

	// Concurrent sends to one seat never interleave frames.
	var wg sync.WaitGroup
	const n = 8
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := room.Send(seats[0], protocol.BidPassed{Seat: i}); err != nil {
				t.Errorf("concurrent Send: %v", err)
			}
		}(i)
	}
	wg.Wait()
	for i := 0; i < n; i++ {
		_, env := nextFrame(t, sock.clients[0])
		if env.T != protocol.TBidPassed {
			t.Fatalf("frame %d type = %q, want bid_passed", i, env.T)
		}
	}
}

// TestListenerIsGameAgnostic checks the hub calls listeners with protocol
// event names and protocol payloads, room-scoped and hub-scoped.
func TestListenerIsGameAgnostic(t *testing.T) {
	h := NewHub()
	hubRec := newRecorder()
	h.SetListener(hubRec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	roomRec := newRecorder()
	room.SetListener(roomRec)

	known := map[string]bool{}
	for _, name := range protocol.MessageTypes() {
		known[name] = true
	}

	seat, _, err := room.Join(4)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	room.StartHand(0)
	if err := room.Leave(seat); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	if _, _, err := room.Join(4); err != nil {
		t.Fatalf("Join: %v", err)
	}

	for _, rec := range []*recorder{hubRec, roomRec} {
		events := rec.snapshot()
		if len(events) == 0 {
			t.Fatal("listener heard nothing")
		}
		for _, e := range events {
			if !known[e.Type] {
				t.Errorf("event type %q is not a protocol message name", e.Type)
			}
			if e.Room != room.Code {
				t.Errorf("event room %q, want %q", e.Room, room.Code)
			}
			if _, err := protocol.Encode(e.Payload); err != nil {
				t.Errorf("payload %+v is not encodable: %v", e.Payload, err)
			}
			switch e.Type {
			case protocol.TSeatState:
				if _, ok := e.Payload.(protocol.SeatState); !ok {
					t.Errorf("seat_state payload %T", e.Payload)
				}
			case protocol.TSeatRescued:
				if _, ok := e.Payload.(protocol.SeatRescued); !ok {
					t.Errorf("seat_rescued payload %T", e.Payload)
				}
			case protocol.TRoom:
				if _, ok := e.Payload.(protocol.Room); !ok {
					t.Errorf("room payload %T", e.Payload)
				}
			}
		}
	}
	if hubRec.count(protocol.TSeatRescued) != 1 {
		t.Fatalf("hub listener rescues = %d, want 1", hubRec.count(protocol.TSeatRescued))
	}
	if roomRec.count(protocol.TSeatRescued) != 1 {
		t.Fatalf("room listener rescues = %d, want 1", roomRec.count(protocol.TSeatRescued))
	}

	// A cleared room listener stops receiving events; the hub listener stays.
	room.SetListener(nil)
	before := len(roomRec.snapshot())
	other, _, err := room.Join(4)
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	if err := room.Leave(other); err != nil {
		t.Fatalf("Leave: %v", err)
	}
	if after := len(roomRec.snapshot()); after != before {
		t.Fatalf("cleared listener still got %d events", after-before)
	}
	if hubRec.count(protocol.TSeatRescued) != 2 {
		t.Fatalf("hub listener rescues = %d, want 2", hubRec.count(protocol.TSeatRescued))
	}
}

// TestConcurrentLifecycle runs joins, detaches, resumes, sends and leaves from
// many goroutines so the race detector has something to chew on.
func TestConcurrentLifecycle(t *testing.T) {
	h := NewHub(NewGrace(2 * time.Millisecond))
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sock := newSockets(t, 4)

	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			conn := sock.serverConns[i%len(sock.serverConns)]
			seat, token, err := room.Join(4, conn)
			if err != nil {
				if ErrorCode(err) != protocol.ErrCodeRoomFull {
					t.Errorf("Join: %v", err)
				}
				return
			}
			room.Detach(seat)
			if _, err := room.Resume(token, conn); err != nil && ErrorCode(err) != protocol.ErrCodeSeatTaken {
				t.Errorf("Resume: %v", err)
			}
			_ = room.Send(seat, protocol.State{You: seat.Index, Phase: protocol.PhaseLobby})
			_ = room.Broadcast(protocol.SeatState{Seat: seat.Index, State: SeatConnected})
			room.SetHand(i, i%2 == 0)
			if err := room.Leave(seat); err != nil && ErrorCode(err) != protocol.ErrCodeSeatTaken {
				t.Errorf("Leave: %v", err)
			}
		}(i)
	}
	wg.Wait()
	for _, s := range room.Seats() {
		switch s.Conn {
		case protocol.ConnHuman, protocol.ConnBot, protocol.ConnGone:
		default:
			t.Fatalf("roster conn %q is not a protocol value", s.Conn)
		}
	}
	if got := len(rec.snapshot()); got == 0 {
		t.Fatal("no events recorded under concurrency")
	}
}

// TestErrorCodeMapping pins the typed errors to their §5 wire codes.
func TestErrorCodeMapping(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrRoomFull, protocol.ErrCodeRoomFull},
		{ErrNoRoom, protocol.ErrCodeNoRoom},
		{ErrBadCode, protocol.ErrCodeBadCode},
		{ErrSeatTaken, protocol.ErrCodeSeatTaken},
		{ErrAlreadyInRoom, protocol.ErrCodeAlreadyInRoom},
		{fmt.Errorf("wrapped: %w", ErrSeatTaken), protocol.ErrCodeSeatTaken},
		{nil, ""},
		{errors.New("something else"), ""},
	}
	for _, c := range cases {
		if got := ErrorCode(c.err); got != c.want {
			t.Errorf("ErrorCode(%v) = %q, want %q", c.err, got, c.want)
		}
	}
	if _, err := NewHub().Create(""); !errors.Is(err, ErrUnknownGame) {
		t.Fatalf("Create(\"\") err = %v", err)
	}
}

// TestValidCodeShape checks the parser Hub.Room uses before the lookup.
func TestValidCodeShape(t *testing.T) {
	for _, good := range []string{"KITCHEN-42", "A-01", "AZULEJO-99"} {
		if !validCode(good) {
			t.Errorf("%q should be valid", good)
		}
		word, n, err := splitCode(good)
		if err != nil || n < 1 || n > 99 || word == "" {
			t.Errorf("splitCode(%q) = %q, %d, %v", good, word, n, err)
		}
	}
	for _, bad := range []string{"", "KITCHEN", "KITCHEN-0", "KITCHEN-00", "kitchen-42", "KIT-42-3", "-42", "KIT-100", "KI7-42"} {
		if validCode(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

// TestDefaultGraceIs180s pins §2's server default.
func TestDefaultGraceIs180s(t *testing.T) {
	if DefaultGrace != 180*time.Second {
		t.Fatalf("DefaultGrace = %v", DefaultGrace)
	}
	h := NewHub()
	if h.graceDuration() != DefaultGrace {
		t.Fatalf("hub grace = %v, want %v", h.graceDuration(), DefaultGrace)
	}
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if room.Grace() != DefaultGrace {
		t.Fatalf("room grace = %v", room.Grace())
	}
	h.SetGrace(250 * time.Millisecond)
	if room.Grace() != 250*time.Millisecond {
		t.Fatalf("room grace after SetGrace = %v", room.Grace())
	}
	if _, _, err := room.Join(4); err != nil {
		t.Fatalf("Join: %v", err)
	}
}

// TestDeleteStopsGraceTimers proves a deleted room cannot resurrect a bot.
func TestDeleteStopsGraceTimers(t *testing.T) {
	h := NewHub(NewGrace(60 * time.Millisecond))
	rec := newRecorder()
	h.SetListener(rec)
	room, err := h.Create(protocol.GameKing)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	sock := newSockets(t, 1)
	seat, _, err := room.Join(4, sock.serverConns[0])
	if err != nil {
		t.Fatalf("Join: %v", err)
	}
	room.Detach(seat)
	if err := h.Delete(room.Code); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := rec.count(protocol.TSeatRescued); got != 0 {
		t.Fatalf("deleted room still rescued a seat: %d events", got)
	}
	if seat.gracePending() {
		t.Fatal("Delete must stop grace timers")
	}
}
