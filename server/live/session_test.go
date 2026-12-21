// Behaviour tests for the live King session (docs/protocol-v0.md §4, §6, §7).
//
// These tests drive a real hub.Room (no sockets attached, so per-seat sends
// are no-ops on the wire) and assert on the session's recorded event log: that
// log is exactly what each seat would receive, including the per-seat privacy
// of §4.  Everything is deterministic: New seeds the shuffle with 1, so the
// deal, the heuristic-0 auction and the 13 tricks are reproducible.
package live

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// newTestTable builds a four-seat King room and a deterministic session.
// Seats are joined without a connection, so FillBots turns all four into bots.
func newTestTable(t *testing.T) *Session {
	t.Helper()
	h := hub.NewHub()
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("hub.Create: %v", err)
	}
	return New(room)
}

// beginAtAuctionHand opens a session straight on the first mão de leilão round (hand
// index 6): the ratified schedule makes hands 0-5 fixed negatives, so pins
// that need the leilão fast-forward the hand counter first.  BeginAt is told
// an out-of-range beneficiado, which its guard ignores: the rotation base stays 0,
// so §7 still puts the beneficiado of hand 6 at seat 6%4 = 2.
func beginAtAuctionHand(t *testing.T, tiers ...string) *Session {
	t.Helper()
	h := hub.NewHub()
	room, err := h.Create("king")
	if err != nil {
		t.Fatalf("hub.Create: %v", err)
	}
	s := New(room)
	if len(tiers) > 0 {
		s.UseBotTiers(tiers)
	}
	s.hand = 5 // the next hand is index 6: the first auction round
	if err := s.BeginAt(-1); err != nil {
		t.Fatalf("BeginAt: %v", err)
	}
	return s
}

// eventsOfType filters the recorded events of a session by protocol type.
func eventsOfType(s *Session, typ string) []Event {
	out := []Event{}
	for _, e := range s.Events() {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// decode re-reads a recorded payload through its wire shape.
func decode(t *testing.T, payload any, into any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload %T: %v", payload, err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode payload as %T: %v", into, err)
	}
}

// lastErrorFor is the newest error addressed to one seat, if any.
func lastErrorFor(t *testing.T, s *Session, seat int) (protocol.Error, bool) {
	t.Helper()
	events := s.Events()
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type == protocol.TError && events[i].Seat == seat {
			var msg protocol.Error
			decode(t, events[i].Payload, &msg)
			return msg, true
		}
	}
	return protocol.Error{}, false
}

// legalBlock is the King shape of the state snapshot's "legal" block (§6).
type legalBlock struct {
	Bid  []string `json:"bid"`
	Pass bool     `json:"pass"`
	Play []string `json:"play"`
}

// legalFor is the codes one seat is offered right now.
func legalFor(t *testing.T, s *Session, seat int) legalBlock {
	t.Helper()
	var out legalBlock
	raw := s.StateFor(seat).Legal
	if len(raw) == 0 {
		return out
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode legal for seat %d: %v", seat, err)
	}
	return out
}

// seatOwningWord is the seat the auction waits for: the only one offered a bid
// or a pass.  exactlyOne guards against two seats being addressed at once.
func seatOwningWord(t *testing.T, s *Session) int {
	t.Helper()
	found := -1
	for seat := 0; seat < Seats; seat++ {
		lc := legalFor(t, s, seat)
		if len(lc.Bid) > 0 || lc.Pass {
			if found >= 0 {
				t.Fatalf("seats %d and %d are both expected to speak", found, seat)
			}
			found = seat
		}
	}
	if found < 0 {
		t.Fatal("no seat is expected to speak during the auction")
	}
	return found
}

// seatOwningCard is the seat the table waits for a card, or -1 in between.
func seatOwningCard(t *testing.T, s *Session) int {
	t.Helper()
	for seat := 0; seat < Seats; seat++ {
		if len(legalFor(t, s, seat).Play) > 0 {
			return seat
		}
	}
	return -1
}

// currentBid is the auction's standing bid code ("" before the first bid).
func currentBid(t *testing.T, s *Session) string {
	t.Helper()
	st := s.StateFor(0)
	if st.Auction == nil {
		t.Fatal("state snapshot has no auction block")
	}
	var code string
	if len(st.Auction.CurrentBid) > 0 && string(st.Auction.CurrentBid) != "null" {
		if err := json.Unmarshal(st.Auction.CurrentBid, &code); err != nil {
			t.Fatalf("decode current_bid: %v", err)
		}
	}
	return code
}

// action is the King move shape of an action frame (§6).
func action(fields map[string]any) json.RawMessage {
	raw, err := json.Marshal(fields)
	if err != nil {
		panic(err)
	}
	return raw
}

// TestFullFourBotHandPlaysToHandEnded is the §4 ordering proof: one hand played
// entirely by heuristic-0 bots emits hand_started, the auction, then exactly
// 13 x (4 x trick_played + trick_won), then the hand-end block.  The trick
// winners and the scoresheet row are recomputed from the public plays with the
// plugin's own trick rule, so the assertions do not lean on hidden information.
func TestFullFourBotHandPlaysToHandEnded(t *testing.T) {
	// An auction round: this pin walks the full auction+play event ladder.
	s := beginAtAuctionHand(t)
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}
	if s.Phase() != PhaseHandEnd {
		t.Fatalf("phase after a full hand = %s, want %s", s.Phase(), PhaseHandEnd)
	}

	shared := s.SharedTypes()
	if len(shared) < 2 || shared[0] != protocol.THandStarted {
		t.Fatalf("shared events start with %v", shared)
	}
	closeAt := -1
	for i, typ := range shared {
		if typ == protocol.TAuctionClosed {
			closeAt = i
			break
		}
	}
	if closeAt < 1 {
		t.Fatalf("no auction_closed in %v", shared)
	}
	bids, passes := 0, 0
	for _, typ := range shared[1:closeAt] {
		switch typ {
		case protocol.TBidPlaced:
			bids++
		case protocol.TBidPassed:
			passes++
		case protocol.TAuctionCurto, protocol.TAuctionUltimatum:
		default:
			t.Fatalf("%s inside the auction block", typ)
		}
	}
	if bids == 0 && passes < 3 {
		t.Fatalf("bidless auction skipped a bidder: %d passes", passes)
	}

	playing := shared[closeAt+1:]
	// 13 tricks x 5 shared events, then the hand-end block: hand_history_append,
	// hand_ended, scoresheet and the v0.1 hand_over of Law D (additive: §4).
	if len(playing) != 13*5+4 {
		t.Fatalf("events after auction_closed = %d, want 69 (13 tricks + hand-end block)", len(playing))
	}
	for trick := 0; trick < 13; trick++ {
		block := playing[trick*5 : trick*5+5]
		for i, typ := range block[:4] {
			if typ != protocol.TTrickPlayed {
				t.Fatalf("trick %d, card %d: got %s, want trick_played", trick, i, typ)
			}
		}
		if block[4] != protocol.TTrickWon {
			t.Fatalf("trick %d ends with %s, want trick_won", trick, block[4])
		}
	}
	for i, want := range []string{protocol.THandHistoryAppend, protocol.THandEnded, protocol.TScoresheet, protocol.THandOver} {
		if got := playing[13*5+i]; got != want {
			t.Fatalf("hand-end event %d = %s, want %s", i, got, want)
		}
	}

	// The recorded scoresheet row and the public plays must agree.
	rows := historyRows(t, s)
	if len(rows) != 1 {
		t.Fatalf("history rows = %d, want 1", len(rows))
	}
	row := rows[0]
	played := eventsOfType(s, protocol.TTrickPlayed)
	won := eventsOfType(s, protocol.TTrickWon)
	if len(played) != 52 || len(won) != 13 {
		t.Fatalf("payloads: %d trick_played, %d trick_won", len(played), len(won))
	}
	var trump *king.Suit
	if row.Trump != "" {
		suit := king.Suit(row.Trump)
		trump = &suit
	}
	// Lei da saída (Lei A, amended by Gitea #54): sold sem trunfo opens on
	// the buyer himself; other sales (including bought nulos) and beneficiado retakes
	// open on the contractor's left. Clockwise, left of X is X+1.
	var closed protocol.AuctionClosed
	decode(t, eventsOfType(s, protocol.TAuctionClosed)[0].Payload, &closed)
	leader := (*closed.Owner + 1) % Seats
	if closed.Buyer != nil {
		leader = (*closed.Buyer + 1) % Seats
		if row.Contract == string(king.FestaNoTrump) {
			leader = *closed.Buyer
		}
	}
	counts := make([]int, Seats)
	cards := make([]king.Card, 0, 4)
	for trick := 0; trick < 13; trick++ {
		for i := 0; i < 4; i++ {
			var msg protocol.TrickPlayed
			decode(t, played[trick*4+i].Payload, &msg)
			if msg.Seat != (leader+i)%Seats {
				t.Fatalf("trick %d card %d played by seat %d, table order wants %d",
					trick, i, msg.Seat, (leader+i)%Seats)
			}
			card, err := king.ParseCard(msg.Card)
			if err != nil {
				t.Fatalf("trick_played card %q: %v", msg.Card, err)
			}
			cards = append(cards, card)
		}
		winAt := king.TrickWinner(cards, trump)
		winner := (leader + winAt) % Seats
		counts[winner]++
		var win protocol.TrickWon
		decode(t, won[trick].Payload, &win)
		if win.Seat != winner {
			t.Fatalf("trick %d: recorded winner %d, recomputed %d", trick, win.Seat, winner)
		}
		if win.Card != nil && *win.Card != cards[winAt].String() {
			t.Fatalf("trick %d winning card %v, want %s", trick, *win.Card, cards[winAt])
		}
		leader = winner
		cards = cards[:0]
	}
	for seat, got := range row.TricksWon {
		if got != counts[seat] {
			t.Fatalf("row tricks_won[%d] = %d, recomputed %d", seat, got, counts[seat])
		}
	}

	// Totals come from the plugin's expect_scores path and must be carried
	// consistently by hand_ended and the scoresheet grid.
	sum := 0
	for _, score := range row.Scores {
		sum += score
	}
	if sum != row.Total {
		t.Fatalf("row total %d, sum of scores %d", row.Total, sum)
	}
	totals := s.TotalBySeat()
	for seat, total := range totals {
		if total != row.Scores[seat] {
			t.Fatalf("running total seat %d = %d, hand score %d", seat, total, row.Scores[seat])
		}
	}
	var ended protocol.HandEnded
	decode(t, eventsOfType(s, protocol.THandEnded)[0].Payload, &ended)
	if len(ended.HistoryRows) != 1 {
		t.Fatalf("hand_ended carries %d history rows", len(ended.HistoryRows))
	}
	for seat := 0; seat < Seats; seat++ {
		if ended.Totals[seat] != row.Scores[seat] {
			t.Fatalf("hand_ended totals seat %d = %d, want %d", seat, ended.Totals[seat], row.Scores[seat])
		}
	}
	var sheet protocol.Scoresheet
	decode(t, eventsOfType(s, protocol.TScoresheet)[0].Payload, &sheet)
	if len(sheet.Rows) != 1 {
		t.Fatalf("scoresheet carries %d rows, want 1", len(sheet.Rows))
	}
}

// TestNextHandRotatesTheBeneficiado pins the §7 rotation: the beneficiado (and opening
// leader) of hand h is h % 4, and the match keeps a running scoresheet.
// Amended with the ratified round structure: hands 1-6 are the fixed
// negative contracts, dealt WITHOUT an auction — they open straight in
// playing, and the snapshot names the contract instead of an auction block.
func TestNextHandRotatesTheBeneficiado(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if st := s.StateFor(0); st.Contract != string(king.NoTricks) || st.Auction != nil {
		t.Fatalf("round 1 must open as fixed %s with no auction block, got contract %q auction %+v",
			king.NoTricks, st.Contract, st.Auction)
	}
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive hand 0: %v", err)
	}
	if err := s.PlayNextHand(); err != nil {
		t.Fatalf("PlayNextHand: %v", err)
	}
	if s.Phase() != PhasePlaying {
		t.Fatalf("phase after PlayNextHand = %s, want %s (round 2 is a fixed negative: no auction)",
			s.Phase(), PhasePlaying)
	}
	st := s.StateFor(0)
	if st.Contract != string(king.NoHearts) {
		t.Fatalf("round 2 contract = %q, want %s", st.Contract, king.NoHearts)
	}
	if s.beneficiado != 1 {
		t.Fatalf("hand 1 dono = %d, want 1 (hand %% 4)", s.beneficiado)
	}
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive hand 1: %v", err)
	}
	if s.Phase() != PhaseHandEnd || s.HandIndex() != 1 {
		t.Fatalf("after hand 1: phase %s, index %d", s.Phase(), s.HandIndex())
	}
	rows := historyRows(t, s)
	if len(rows) != 2 {
		t.Fatalf("history rows = %d, want 2", len(rows))
	}
	totals := s.TotalBySeat()
	for seat := 0; seat < Seats; seat++ {
		want := rows[0].Scores[seat] + rows[1].Scores[seat]
		if totals[seat] != want {
			t.Fatalf("running total seat %d = %d, want %d", seat, totals[seat], want)
		}
	}
	var sheet protocol.Scoresheet
	decode(t, eventsOfType(s, protocol.TScoresheet)[len(eventsOfType(s, protocol.TScoresheet))-1].Payload, &sheet)
	if len(sheet.Rows) != 2 {
		t.Fatalf("scoresheet carries %d rows, want 2", len(sheet.Rows))
	}
}

// TestHandStartedNamesTheFixedContract pins the §4 v0.2 carriers a client
// needs to present a negative round without ever seeing an auction: the
// hand_started frame carries the contract, and every snapshot carries the
// contract, the 0-based round index, and NO auction block.
func TestHandStartedNamesTheFixedContract(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	var started protocol.HandStarted
	for _, e := range s.Events() {
		if e.Type == protocol.THandStarted {
			decode(t, e.Payload, &started)
			break
		}
	}
	if started.Contract != string(king.NoTricks) {
		t.Fatalf("hand_started contract = %q, want %q", started.Contract, king.NoTricks)
	}
	if started.Index != 0 {
		t.Fatalf("hand_started index = %d, want 0", started.Index)
	}
	if err := s.SendStates(); err != nil {
		t.Fatalf("SendStates: %v", err)
	}
	st := s.StateFor(0)
	if st.Contract != string(king.NoTricks) {
		t.Fatalf("snapshot contract = %q, want %q", st.Contract, king.NoTricks)
	}
	if st.HandIndex == nil || *st.HandIndex != 0 {
		t.Fatalf("snapshot hand_index = %v, want 0", st.HandIndex)
	}
	if st.Auction != nil {
		t.Fatalf("a fixed round must carry no auction block: %+v", st.Auction)
	}
}

// TestLiveScoresCarriedFromTheFirstFrame pins #107 (Paulo 2026-11-22: "when a
// round starts totals are not present, they need to be").  Production witness
// the same evening — a probe playing full games over ws://192.168.170.245:8765/ws
// — recorded that EVERY first `playing` frame of both games arrived with no
// `scores` key at all, so the felt board painted em dashes until the first
// settled trick.  The snapshot must publish the board from the first frame of
// the round (and through the auction, where a bought round begins), with the
// running game totals from totalBySeat and a zeroed round column.
func TestLiveScoresCarriedFromTheFirstFrame(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	// What round 2 of a game looks like: the round column is empty, the game
	// totals are not.
	preset := []int{120, -40, -60, -20}
	s.mu.Lock()
	s.totalBySeat = append([]int(nil), preset...)
	s.mu.Unlock()
	for plays := 0; plays < 4; plays++ {
		state := s.StateFor(0)
		if len(state.Scores) != Seats {
			t.Fatalf("scores on the first playing frame: %+v", state.Scores)
		}
		for seat, want := range preset {
			if got := state.Scores[seat]; got.Hand != 0 || got.Total != want {
				t.Fatalf("round start seat %d = %+v, want total %d with an empty round", seat, got, want)
			}
		}
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	// Once the opening trick scores, the same frame carries round and total.
	for seat, points := range s.table.Scores() {
		got := s.StateFor(0).Scores[seat]
		if got.Hand != points || got.Total != preset[seat]+points {
			t.Fatalf("settled trick seat %d = %+v, plugin %d over %d", seat, got, points, preset[seat])
		}
	}
	// A bought round starts with the auction, so the board must already be
	// travelling there.  beginAtAuctionHand opens the first mão de leilão round for
	// real — faking s.phase would leave the plugin without an auction to read.
	auction := beginAtAuctionHand(t)
	auction.mu.Lock()
	auction.totalBySeat = append([]int(nil), preset...)
	auction.mu.Unlock()
	state := auction.StateFor(0)
	if state.Phase != PhaseAuction {
		t.Fatalf("festa round phase = %q, want %q", state.Phase, PhaseAuction)
	}
	for seat, want := range preset {
		if got := state.Scores[seat]; got.Hand != 0 || got.Total != want {
			t.Fatalf("auction frame seat %d = %+v, want total %d", seat, got, want)
		}
	}
}

func TestLiveScoresMatchPluginForEverySeat(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	want := s.table.Scores()
	for viewer := 0; viewer < Seats; viewer++ {
		state := s.StateFor(viewer)
		if len(state.Scores) != Seats {
			t.Fatalf("scores = %+v", state.Scores)
		}
		for seat, points := range want {
			if got := state.Scores[seat]; got.Hand != points || got.Total != points {
				t.Fatalf("viewer %d seat %d: %+v, plugin %d", viewer, seat, got, points)
			}
		}
	}
}

func TestLiveScoresAgreeWithSameHandScoresheet(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 48; i++ {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	running := s.StateFor(0).Scores
	if len(running) != Seats {
		t.Fatalf("scores = %+v", running)
	}
	for i := 0; i < 4; i++ {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	var row scoresRow
	decode(t, s.history[0], &row)
	last := s.table.Tricks[len(s.table.Tricks)-1]
	for seat, points := range row.Scores {
		// In no_tricks only the final trick winner gains the final -20.
		want := running[seat].Hand
		if seat == last.Winner {
			want -= 20
		}
		if points != want || points != s.table.Scores()[seat] {
			t.Fatalf("seat %d sheet %d, live plus final trick %d", seat, points, want)
		}
	}
}

func TestLiveScoresTotalsIncludeCompletedHands(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 52; i++ {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	var row scoresRow
	decode(t, s.history[0], &row)
	if err := s.PlayNextHand(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	for seat, got := range s.StateFor(0).Scores {
		if got.Total != row.Scores[seat]+got.Hand {
			t.Fatalf("seat %d: %+v, previous hand %d", seat, got, row.Scores[seat])
		}
	}
}

func TestLiveScoresOmittedAfterHandEnd(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 52; i++ {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	state := s.StateFor(0)
	if state.Phase != PhaseHandEnd {
		t.Fatalf("phase = %s", state.Phase)
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	// Keep this historical test in the inventory, but retire its pre-#181
	// omission contract: hand_end is a full snapshot, not a score deletion.
	var scores map[int]protocol.SeatScores
	if err := json.Unmarshal(wire["scores"], &scores); err != nil {
		t.Fatalf("settled scores absent or invalid: %s: %v", raw, err)
	}
	if len(scores) != Seats {
		t.Fatalf("settled scores incomplete: %s", raw)
	}
	for seat, points := range s.table.Scores() {
		got, ok := scores[seat]
		if !ok || got.Hand != points || got.Total != s.TotalBySeat()[seat] {
			t.Fatalf("seat %d settled scores = %+v, round %d total %d", seat, got, points, s.TotalBySeat()[seat])
		}
	}
}

func TestLiveScoresWireAllowsLegacyClientToPlay(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	seat := s.table.TurnSeat()
	raw, err := protocol.Encode(s.StateFor(seat))
	if err != nil {
		t.Fatal(err)
	}
	var legacy struct {
		T     string     `json:"t"`
		You   int        `json:"you"`
		Legal legalBlock `json:"legal"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	var scores map[string]map[string]int
	if err := json.Unmarshal(wire["scores"], &scores); err != nil {
		t.Fatal(err)
	}
	if len(scores) != Seats || len(scores["0"]) != 2 {
		t.Fatalf("scores wire = %s", wire["scores"])
	}
	if _, ok := scores["0"]["hand"]; !ok {
		t.Fatal("missing hand")
	}
	if _, ok := scores["0"]["total"]; !ok {
		t.Fatal("missing total")
	}
	if legacy.T != protocol.TState || legacy.You != seat || len(legacy.Legal.Play) == 0 {
		t.Fatalf("legacy snapshot = %+v", legacy)
	}
	// Keep the next turn human-controlled so this pins one legacy action.
	for seat := range s.actors {
		s.actors[seat] = actorHuman
	}
	before := len(eventsOfType(s, protocol.TTrickPlayed))
	if err := s.HandleAction(seat, action(map[string]any{"play": legacy.Legal.Play[0]})); err != nil {
		t.Fatal(err)
	}
	if got := len(eventsOfType(s, protocol.TTrickPlayed)); got != before+1 {
		t.Fatalf("plays = %d, want %d", got, before+1)
	}
}

func TestSnapshotNumbersTheTrick(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := s.SendStates(); err != nil {
		t.Fatalf("SendStates: %v", err)
	}
	st := s.StateFor(0)
	if st.TrickNumber == nil || *st.TrickNumber != 1 {
		t.Fatalf("opening snapshot trick_number = %v, want 1", st.TrickNumber)
	}
	// Four bot plays finish the opening trick (the test table is all bots).
	for i := 0; i < 4; i++ {
		if err := s.Step(); err != nil {
			t.Fatalf("bot step %d: %v", i, err)
		}
	}
	after := s.StateFor(0)
	if after.TrickNumber == nil || *after.TrickNumber != 2 {
		t.Fatalf("after trick 1: trick_number = %v, want 2", after.TrickNumber)
	}
	if after.Trick != nil {
		t.Fatalf("between tricks the snapshot must carry no in-progress trick: %+v", after.Trick)
	}
}

// TestRoundSchedulePinsFixedNegatives pins the ratified 10-round structure:
// rounds 1-6 are fixed negative contracts in a named order (no auction) and
// rounds 7-10 go to the mão de leilão auction.
func TestRoundSchedulePinsFixedNegatives(t *testing.T) {
	want := []king.Contract{
		king.NoTricks, king.NoHearts, king.NoQueens,
		king.NoKingsJacks, king.NoKingOfHearts, king.LastTwoTricks,
	}
	for round, contract := range want { // hand indexes 0-5 are the negatives
		if got := contractForRound(round); got != contract {
			t.Fatalf("round %d (index %d) contract = %q, want %q", round+1, round, got, contract)
		}
	}
	for round := 6; round <= 9; round++ { // indexes 6-9 are the mãos de leilão
		if got := contractForRound(round); got != "" {
			t.Fatalf("round %d (index %d) must go to auction, got fixed %q", round+1, round, got)
		}
	}
	// The schedule is per game: the eleventh hand starts a new game at the
	// same first contract.
	if got := contractForRound(10); got != king.NoTricks {
		t.Fatalf("round 11 contract = %q, want %q", got, king.NoTricks)
	}
}

// TestNegativeHandSettlesWithoutAuctionResult pins the hand_end row of a
// fixed negative hand: no owner, no buyer, no bid, and the contract's own
// score invariant (CheckInvariants) holds.
func TestNegativeHandSettlesWithoutAuctionResult(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}
	rows := historyRows(t, s)
	if len(rows) != 1 {
		t.Fatalf("history rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Contract != string(king.NoTricks) {
		t.Fatalf("row contract = %q, want %q", row.Contract, king.NoTricks)
	}
	if row.Owner != -1 || row.Buyer != nil || row.Bid != "" {
		t.Fatalf("negative row must be owner-less: owner %d buyer %v bid %q", row.Owner, row.Buyer, row.Bid)
	}
	if row.Total != king.NegativeTotals[king.NoTricks] {
		t.Fatalf("no_tricks total = %d, want invariant %d", row.Total, king.NegativeTotals[king.NoTricks])
	}
	if row.Trump != "" {
		t.Fatalf("negative row carries trump %q", row.Trump)
	}
}

// TestIllegalBidIsRejectedKeepsState covers §6: a rejected move answers
// error{code:"illegal"} and changes nothing; the snapshot is re-sent as is.
func TestIllegalBidIsRejectedKeepsState(t *testing.T) {
	// A bid can only be illegal in an auction round.
	s := beginAtAuctionHand(t)
	// Pin illegal-bid validation independently of the real hand-based policy.
	s.UseBotProvider(newFakeProvider(fakeModeLegalFirst))
	// Two scripted bids open the auction, so a lower rung is now off-ladder.
	for i := 0; i < 2; i++ {
		if err := s.Step(); err != nil {
			t.Fatalf("bot step %d: %v", i, err)
		}
	}
	seat := seatOwningWord(t, s)
	before := currentBid(t, s)
	if before == "" {
		t.Fatal("the auction opened without a standing bid")
	}
	bid, err := king.ParseBid(before)
	if err != nil {
		t.Fatalf("parse current bid %q: %v", before, err)
	}
	pos := king.LadderPos(bid)
	if pos < 1 {
		t.Fatalf("current bid %s is the lowest rung; no lower rung to try", before)
	}
	lower := king.Ladder[pos-1].String()

	if err := s.HandleAction(seat, action(map[string]any{"bid": lower})); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}
	msg, ok := lastErrorFor(t, s, seat)
	if !ok {
		t.Fatalf("no error sent to seat %d after an illegal bid", seat)
	}
	if msg.Code != protocol.ErrCodeIllegal {
		t.Fatalf("error code = %q, want %q", msg.Code, protocol.ErrCodeIllegal)
	}
	if msg.Why != WhyIllegalBid {
		t.Fatalf("error why = %q, want %q", msg.Why, WhyIllegalBid)
	}
	if after := currentBid(t, s); after != before {
		t.Fatalf("standing bid changed from %s to %s on a rejected bid", before, after)
	}
	if got := len(eventsOfType(s, protocol.TBidPlaced)); got != 2 {
		t.Fatalf("bid_placed events = %d, want 2 (the rejection placed none)", got)
	}
	if lc := legalFor(t, s, seat); len(lc.Bid) == 0 {
		t.Fatalf("seat %d lost its legal bids after the rejection", seat)
	}
	if err := s.Drive(); err != nil {
		t.Fatalf("the auction must still finish after a rejection: %v", err)
	}
}

// TestActionFromWrongSeatIsNotYourTurn covers §6: a seat that owes no move gets
// error{code:"not_your_turn"} and the auction does not move.
func TestActionFromWrongSeatIsNotYourTurn(t *testing.T) {
	// The auction turn being pinned only exists in a mão de leilão round.
	s := beginAtAuctionHand(t)
	current := seatOwningWord(t, s)
	other := (current + 1) % Seats
	if err := s.HandleAction(other, action(map[string]any{"bid": "4+"})); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}
	msg, ok := lastErrorFor(t, s, other)
	if !ok {
		t.Fatalf("no error sent to seat %d", other)
	}
	if msg.Code != protocol.ErrCodeNotYourTurn {
		t.Fatalf("error code = %q, want %q", msg.Code, protocol.ErrCodeNotYourTurn)
	}
	if currentBid(t, s) != "" {
		t.Fatalf("a bid landed from the wrong seat: %s", currentBid(t, s))
	}
	if len(eventsOfType(s, protocol.TBidPlaced)) != 0 {
		t.Fatal("bid_placed recorded for a not_your_turn action")
	}
	// The seat that does owe the word is still expected to speak.
	if seatOwningWord(t, s) != current {
		t.Fatalf("speaker moved from %d", current)
	}
}

// TestIllegalPlayIsRejectedKeepsState covers §6 for the trick phase: breaking a
// playing rule (reneging) answers error{code:"illegal"} and leaves the trick
// exactly as it was.
func TestIllegalPlayIsRejectedKeepsState(t *testing.T) {
	s := newTestTable(t)
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	// Walk bot by bot until a trick is in progress and some seat holds a card
	// it is not allowed to play (it must follow the led suit).  The bound has
	// to cover the whole auction plus a few tricks of rotation.
	seat, illegal := -1, ""
	for step := 0; step < 120 && illegal == ""; step++ {
		seat = seatOwningCard(t, s)
		if seat < 0 {
			if err := s.Step(); err != nil {
				t.Fatalf("bot step: %v", err)
			}
			continue
		}
		legal := map[string]bool{}
		for _, code := range legalFor(t, s, seat).Play {
			legal[code] = true
		}
		for _, code := range s.StateFor(seat).Hand {
			if !legal[code] {
				illegal = code
				break
			}
		}
		if illegal == "" {
			if err := s.Step(); err != nil {
				t.Fatalf("bot step: %v", err)
			}
		}
	}
	if illegal == "" {
		t.Fatal("could not find a seat holding an unplayable card")
	}

	before := s.StateFor(seat)
	beforeJSON, err := json.Marshal(before)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	plays := len(eventsOfType(s, protocol.TTrickPlayed))

	if err := s.HandleAction(seat, action(map[string]any{"play": illegal})); err != nil {
		t.Fatalf("HandleAction: %v", err)
	}
	msg, ok := lastErrorFor(t, s, seat)
	if !ok {
		t.Fatalf("no error sent to seat %d after playing %s", seat, illegal)
	}
	if msg.Code != protocol.ErrCodeIllegal {
		t.Fatalf("error code = %q, want %q", msg.Code, protocol.ErrCodeIllegal)
	}
	if msg.Why != WhyIllegalPlay {
		t.Fatalf("error why = %q, want %q", msg.Why, WhyIllegalPlay)
	}
	afterJSON, err := json.Marshal(s.StateFor(seat))
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if string(afterJSON) != string(beforeJSON) {
		t.Fatalf("state mutated by a rejected play:\nbefore %s\nafter  %s", beforeJSON, afterJSON)
	}
	if got := len(eventsOfType(s, protocol.TTrickPlayed)); got != plays {
		t.Fatalf("trick_played events = %d after a rejection, want %d", got, plays)
	}
	hand := s.StateFor(seat).Hand
	found := false
	for _, code := range hand {
		if code == illegal {
			found = true
		}
	}
	if !found {
		t.Fatalf("%s left seat %d's hand although the play was rejected", illegal, seat)
	}
}

// TestStateNeverLeaksAnotherSeatHand is the §4 privacy proof: each seat's wire
// snapshot carries its own 13 cards and no card of the other three hands.  The
// check runs on the payload actually recorded for delivery, not on the Go value.
func TestStateNeverLeaksAnotherSeatHand(t *testing.T) {
	// The public auction block being pinned rides only mão de leilão rounds.
	s := beginAtAuctionHand(t)
	if err := s.SendStates(); err != nil {
		t.Fatalf("SendStates: %v", err)
	}
	states := map[int]protocol.State{}
	wire := map[int]string{}
	for _, e := range s.Events() {
		if e.Type != protocol.TState || e.Seat < 0 {
			continue
		}
		var st protocol.State
		decode(t, e.Payload, &st)
		raw, err := json.Marshal(e.Payload)
		if err != nil {
			t.Fatalf("marshal state: %v", err)
		}
		states[e.Seat] = st
		wire[e.Seat] = string(raw)
	}
	if len(states) != Seats {
		t.Fatalf("snapshots for %d seats, want %d", len(states), Seats)
	}
	seen := map[string]int{}
	for seat, st := range states {
		if len(st.Hand) != 13 {
			t.Fatalf("seat %d sees %d cards, want 13", seat, len(st.Hand))
		}
		for _, card := range st.Hand {
			seen[card] = seat
		}
	}
	if len(seen) != 52 {
		t.Fatalf("hands cover %d distinct cards, want 52", len(seen))
	}
	for seat := 0; seat < Seats; seat++ {
		for _, card := range states[seat].Hand {
			if !containsToken(wire[seat], card) {
				t.Fatalf("seat %d's own card %s missing from its snapshot", seat, card)
			}
		}
		for other := 0; other < Seats; other++ {
			if other == seat {
				continue
			}
			for _, card := range states[other].Hand {
				if containsToken(wire[seat], card) {
					t.Fatalf("seat %d's snapshot leaks seat %d's %s: %s", seat, other, card, wire[seat])
				}
			}
		}
	}
	// The auction block is public and must still be there for every seat.
	for seat := 0; seat < Seats; seat++ {
		if states[seat].Auction == nil || states[seat].Auction.Beneficiado != s.HandIndex()%Seats {
			t.Fatalf("seat %d snapshot has no public auction block: %+v", seat, states[seat].Auction)
		}
	}
}

// containsToken looks for a quoted wire token, so "S1" cannot match inside "S10".
func containsToken(payload, token string) bool {
	return strings.Contains(payload, `"`+token+`"`)
}

// historyRows decodes every hand_history_append row the session emitted.
func historyRows(t *testing.T, s *Session) []scoresRow {
	t.Helper()
	events := eventsOfType(s, protocol.THandHistoryAppend)
	out := make([]scoresRow, 0, len(events))
	for _, e := range events {
		var msg protocol.HandHistoryAppend
		decode(t, e.Payload, &msg)
		var row scoresRow
		if err := json.Unmarshal(msg.Row, &row); err != nil {
			t.Fatalf("decode scoresheet row %s: %v", msg.Row, err)
		}
		out = append(out, row)
	}
	return out
}

// TestAuctionSpeechSnapshots463 follows the public action path and every refresh.
func TestAuctionSpeechSnapshots463(t *testing.T) {
	s := beginAtAuctionHand(t)
	var want []protocol.AuctionSpeech
	leader := -1
	check := func() {
		t.Helper()
		for viewer := 0; viewer < Seats; viewer++ {
			for refresh := 0; refresh < 2; refresh++ {
				a := s.StateFor(viewer).Auction
				if a == nil || !reflect.DeepEqual(a.History, want) {
					t.Fatalf("viewer %d history = %+v, want %+v", viewer, a, want)
				}
				if leader < 0 && a.CurrentBidder != nil || leader >= 0 && (a.CurrentBidder == nil || *a.CurrentBidder != leader) {
					t.Fatalf("viewer %d leader = %v, want %d", viewer, a.CurrentBidder, leader)
				}
			}
		}
	}
	move := func(seat int, fields map[string]any, voice protocol.AuctionSpeech) {
		t.Helper()
		ok, err := s.ApplyAction(seat, action(fields))
		if err != nil || !ok {
			t.Fatalf("action %v by %d: accepted=%v err=%v", fields, seat, ok, err)
		}
		want = append(want, voice)
		check()
	}
	check()
	leader = s.table.Auction.Current()
	move(leader, map[string]any{"bid": "1+"}, protocol.AuctionSpeech{Seat: leader, Bid: "1+"})
	leader = s.table.Auction.Current()
	move(leader, map[string]any{"bid": "4+"}, protocol.AuctionSpeech{Seat: leader, Bid: "4+"})
	for !s.table.Auction.Closed() {
		seat := s.table.Auction.Current()
		move(seat, map[string]any{"pass": true}, protocol.AuctionSpeech{Seat: seat, Passed: true})
	}
	owner := s.beneficiado
	move(owner, map[string]any{"auction_decision": "curto"}, protocol.AuctionSpeech{Seat: owner, Curto: true})
	move(leader, map[string]any{"bid": "5+"}, protocol.AuctionSpeech{Seat: leader, Bid: "5+"})
	move(owner, map[string]any{"auction_decision": "eight_or_nulos"}, protocol.AuctionSpeech{Seat: owner, Curto: true, Ultimatum: true})
	move(leader, map[string]any{"bid": "8+"}, protocol.AuctionSpeech{Seat: leader, Bid: "8+"})
	// Neither the pointer nor the history in an older snapshot aliases server state.
	snapshot := s.StateFor(0).Auction
	*snapshot.CurrentBidder = -1
	snapshot.History[0].Bid = "changed"
	check()
}

// TestAuctionWireHardening467 exercises untrusted seats without driving bots.
func TestAuctionWireHardening467(t *testing.T) {
	s := beginAtAuctionHand(t)
	owner := s.beneficiado
	passed := s.table.Auction.Current()
	if ok, err := s.ApplyAction(passed, action(map[string]any{"pass": true})); err != nil || !ok {
		t.Fatalf("initial pass: %v %v", ok, err)
	}
	current := s.table.Auction.Current()
	outOfTurn := -1
	for _, seat := range s.table.Auction.Active() {
		if seat != current {
			outOfTurn = seat
		}
	}
	if outOfTurn < 0 || s.declarer >= 0 {
		t.Fatal("expected open auction")
	}
	for _, seat := range []int{owner, passed, outOfTurn} {
		for _, tc := range []struct{ raw, why string }{
			{`{"pass":true}`, map[bool]string{true: WhyNotYourTurn, false: WhyNotInAuction}[seat == outOfTurn]},
			{`{"bid":"2+"}`, map[bool]string{true: WhyNotYourTurn, false: WhyNotInAuction}[seat == outOfTurn]},
			{`{"auction_decision":"accept"}`, WhyWrongPhase},
			{`{"declare":{"mode":"nulos"}}`, WhyWrongPhase},
			{`{"set_trump":{"trump":"H"}}`, WhyWrongPhase},
			{`{"play":"AS"}`, WhyWrongPhase},
			{`{"bid":"2+","pass":true}`, WhyBadMove},
			{`{"play":"AS","bid":"2+"}`, WhyBadMove},
			{`{"declare":{"mode":"nulos"},"bid":"2+"}`, WhyBadMove},
			{`{"bid":"2+","pass":false}`, WhyBadMove},
		} {
			ok, err := s.ApplyAction(seat, json.RawMessage(tc.raw))
			msg, found := lastErrorFor(t, s, seat)
			code := protocol.ErrCodeIllegal
			if tc.why == WhyNotYourTurn {
				code = protocol.ErrCodeNotYourTurn
			}
			if err != nil || ok || !found || msg.Why != tc.why || msg.Code != code {
				t.Fatalf("seat %d %s: accepted=%v err=%v message=%+v want %s/%s", seat, tc.raw, ok, err, msg, code, tc.why)
			}
		}
	}
	if s.declarer >= 0 || s.table.Auction.Current() != current {
		t.Fatal("rejection advanced auction")
	}
	if err := s.applyLocked(current, move{Bid: "2+", Pass: true}); WhyOf(err) != WhyBadMove {
		t.Fatalf("combined internal move: %v", err)
	}
}

func TestAuctionOwnerLegacyGuards467(t *testing.T) {
	for _, mode := range []string{"active", "nil-leader", "passed-leader"} {
		t.Run(mode, func(t *testing.T) {
			s := silentPrice(t, "2+")
			if mode == "nil-leader" {
				s.table.Auction.Leader = nil
			}
			if mode == "passed-leader" {
				s.table.Auction.Passed[*s.table.Auction.Leader] = true
			}
			err := s.applyLocked(s.beneficiado, move{Bid: "2+"})
			if (err == nil) != (mode == "active") {
				t.Fatalf("legacy bid: %v", err)
			}
		})
	}
	for _, exhausted := range []bool{false, true} {
		s := silentPrice(t, "2+")
		if exhausted {
			exhaustLiveOffers(t, s)
		}
		if got := s.table.Auction.CanRetake(); got != exhausted {
			t.Fatalf("CanRetake=%v", got)
		}
		err := s.applyLocked(s.beneficiado, move{Pass: true})
		if (err == nil) != exhausted {
			t.Fatalf("pass exhausted=%v: %v", exhausted, err)
		}
	}
	for _, exhausted := range []bool{false, true} {
		for _, choice := range []string{"accept", "curto", "eight_or_nulos", "frustrado", "cartear", "nulos", "bogus"} {
			s := silentPrice(t, "2+")
			if exhausted {
				exhaustLiveOffers(t, s)
			}
			allowed := !exhausted && (choice == "accept" || choice == "curto" || choice == "eight_or_nulos") ||
				exhausted && (choice == "frustrado" || choice == "cartear" || choice == "nulos")
			if err := s.applyLocked((s.beneficiado+1)%Seats, move{Decision: choice}); WhyOf(err) != WhyNotYourTurn {
				t.Fatalf("other seat %s: %v", choice, err)
			}
			err := s.applyLocked(s.beneficiado, move{Decision: choice})
			if (err == nil) != allowed {
				t.Fatalf("exhausted=%v choice %s: %v", exhausted, choice, err)
			}
		}
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
