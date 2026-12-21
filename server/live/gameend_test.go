// Game-end tests for the live King session: the v0.1 half of PLAN.md "Law D".
//
// A game is protocol.HandsPerGame hands; every settled hand is answered with
// hand_over, the tenth closes the game with game_over and the rematch poll, and
// from that moment a rematch (all humans accept, bots are answered server-side)
// or a refusal/leave (the game is closed for the whole table) decides what
// happens to these seats.  Helpers come from session_test.go, same package.
package live

import (
	"reflect"
	"testing"

	"cardmaster-local/server/protocol"
)

// lastHandOver is the newest hand_over the session recorded, decoded.
func lastHandOver(t *testing.T, s *Session) protocol.HandOver {
	t.Helper()
	overs := eventsOfType(s, protocol.THandOver)
	if len(overs) == 0 {
		t.Fatal("no hand_over emitted")
	}
	var msg protocol.HandOver
	decode(t, overs[len(overs)-1].Payload, &msg)
	return msg
}

// driveHandWithHuman plays one hand in which `human` answers for itself with the
// first legal code it is offered, while the other seats are driven as bots.  It
// is the human-seat path of a real table: Drive() stops at the person's turn and
// HandleAction keeps the table moving from there.
func driveHandWithHuman(t *testing.T, s *Session, human int) {
	t.Helper()
	for step := 0; step < 1000; step++ {
		if err := s.Drive(); err != nil {
			t.Fatalf("Drive: %v", err)
		}
		if s.Phase() == PhaseHandEnd || s.Phase() == PhaseMatchEnd {
			return
		}
		if s.Phase() == "declaration" {
			if err := s.HandleAction(human, action(map[string]any{"set_trump": map[string]any{"trump": nil, "first_leader": "self"}})); err != nil {
				t.Fatalf("human declaration: %v", err)
			}
			continue
		}
		seat := seatOwningCard(t, s)
		if s.Phase() == PhaseAuction {
			seat = seatOwningWord(t, s)
		}
		if seat != human {
			t.Fatalf("seat %d owes the move while seat %d holds the seat", seat, human)
		}
		codes := legalFor(t, s, human)
		switch {
		case len(codes.Bid) > 0:
			if err := s.HandleAction(human, action(map[string]any{"bid": codes.Bid[0]})); err != nil {
				t.Fatalf("bid for seat %d: %v", human, err)
			}
		case codes.Pass:
			if err := s.HandleAction(human, action(map[string]any{"pass": true})); err != nil {
				t.Fatalf("pass for seat %d: %v", human, err)
			}
		case len(codes.Play) > 0:
			if err := s.HandleAction(human, action(map[string]any{"play": codes.Play[0]})); err != nil {
				t.Fatalf("play for seat %d: %v", human, err)
			}
		default:
			t.Fatalf("seat %d has no legal code in phase %s", human, s.Phase())
		}
	}
	t.Fatal("hand did not end inside the step budget")
}

// playGameToTheTenthHandWithHuman opens a table of bots, plays nine hands, then
// hands seat 0 to a person and plays the tenth hand with them, so the game-end
// poll has a human seat to ask.
func playGameToTheTenthHandWithHuman(t *testing.T, s *Session) {
	t.Helper()
	s.UseBotProvider(menuBot{})
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	for hand := 1; hand < protocol.HandsPerGame; hand++ {
		if err := s.Drive(); err != nil {
			t.Fatalf("Drive hand %d: %v", hand, err)
		}
		if err := s.PlayNextHand(); err != nil {
			t.Fatalf("PlayNextHand before hand %d: %v", hand+1, err)
		}
	}
	if err := s.ClaimSeat(0); err != nil {
		t.Fatalf("ClaimSeat(0): %v", err)
	}
	driveHandWithHuman(t, s, 0)
}

// TestHandOverBroadcastPerHand pins the §4 hand_over stream across a whole game:
// one event per settled hand, hand_no 1..10, running totals in seat order, and
// next_dono naming the seat that deals the NEXT hand under the rotation law —
// cross-checked against the beneficiado the next hand actually had — with -1 on the
// tenth hand, when this game has no next hand (decisions D6/D7).
func TestHandOverBroadcastPerHand(t *testing.T) {
	s := newTestTable(t)
	s.UseBotProvider(menuBot{})
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	for hand := 1; hand <= protocol.HandsPerGame; hand++ {
		if err := s.Drive(); err != nil {
			t.Fatalf("Drive hand %d: %v", hand, err)
		}
		over := lastHandOver(t, s)
		if over.HandNo != hand {
			t.Fatalf("hand_over of hand %d carries hand_no %d", hand, over.HandNo)
		}
		if len(over.Scores) != Seats {
			t.Fatalf("hand_over of hand %d carries %d scores, want %d", hand, len(over.Scores), Seats)
		}
		for seat, total := range s.TotalBySeat() {
			if over.Scores[seat] != total {
				t.Fatalf("hand %d: hand_over score for seat %d is %d, session total is %d",
					hand, seat, over.Scores[seat], total)
			}
		}
		if hand < protocol.HandsPerGame {
			if err := s.PlayNextHand(); err != nil {
				t.Fatalf("PlayNextHand before hand %d: %v", hand+1, err)
			}
			if over.NextBeneficiado != s.Beneficiado() {
				t.Fatalf("hand_over of hand %d says next_dono %d, but hand %d is dealt by %d",
					hand, over.NextBeneficiado, hand+1, s.Beneficiado())
			}
			if want := (hand) % Seats; over.NextBeneficiado != want {
				t.Fatalf("hand_over of hand %d says next_dono %d, the rotation law says %d",
					hand, over.NextBeneficiado, want)
			}
		} else if over.NextBeneficiado != -1 {
			t.Fatalf("hand_over of the tenth hand says next_dono %d, want -1 (no next hand)", over.NextBeneficiado)
		}
	}
	if len(eventsOfType(s, protocol.THandOver)) != protocol.HandsPerGame {
		t.Fatalf("hand_over count = %d, want %d", len(eventsOfType(s, protocol.THandOver)), protocol.HandsPerGame)
	}
	if s.Phase() != PhaseMatchEnd {
		t.Fatalf("phase after the tenth hand = %s, want %s", s.Phase(), PhaseMatchEnd)
	}
	if !s.GameEnded() {
		t.Fatal("the tenth hand must leave the game waiting on the rematch poll")
	}
	// An all-bot table is never polled (decision D8): the prompt goes out with an
	// empty seat list and the session does not restart itself.
	prompts := eventsOfType(s, protocol.TRematchPrompt)
	if len(prompts) != 1 {
		t.Fatalf("rematch_prompt count = %d, want 1", len(prompts))
	}
	var prompt protocol.RematchPrompt
	decode(t, prompts[0].Payload, &prompt)
	if len(prompt.Seats) != 0 {
		t.Fatalf("rematch_prompt asked %v at an all-bot table, want nobody", prompt.Seats)
	}
	if pending := s.RematchPending(); len(pending) != 0 {
		t.Fatalf("pending rematch answers = %v at an all-bot table", pending)
	}
	if err := s.PlayNextHand(); err == nil {
		t.Fatal("PlayNextHand after the tenth hand must be refused: a game is ten hands")
	}
}

// TestGameOverOnlyPositiveWinners pins the game_over payload: exactly one, after
// the tenth hand, congratulating every seat with a STRICTLY positive final score
// and nobody else, and always carrying the score table plus the thanks.  The
// all-non-positive case (nobody congratulated, table still shown) is pinned on
// the same rule the broadcast uses, which the dice of a fixed deal may not give.
func TestGameOverOnlyPositiveWinners(t *testing.T) {
	s := newTestTable(t)
	s.UseBotProvider(menuBot{})
	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	for hand := 1; hand <= protocol.HandsPerGame; hand++ {
		if err := s.Drive(); err != nil {
			t.Fatalf("Drive hand %d: %v", hand, err)
		}
		if hand < protocol.HandsPerGame {
			if err := s.PlayNextHand(); err != nil {
				t.Fatalf("PlayNextHand: %v", err)
			}
		}
	}
	ends := eventsOfType(s, protocol.TGameOver)
	if len(ends) != 1 {
		t.Fatalf("game_over count = %d, want exactly 1 (only the tenth hand ends a game)", len(ends))
	}
	if ends[0].Seat >= 0 {
		t.Fatalf("game_over is a per-seat event (seat %d), it must be shared", ends[0].Seat)
	}
	var msg protocol.GameOver
	decode(t, ends[0].Payload, &msg)
	totals := s.TotalBySeat()
	positives := []int{}
	for seat, total := range totals {
		if total > 0 {
			positives = append(positives, seat)
		}
	}
	if !reflect.DeepEqual(msg.Winners, positives) {
		t.Fatalf("game_over winners = %v, the strictly positive seats are %v (totals %v)",
			msg.Winners, positives, totals)
	}
	for _, seat := range msg.Winners {
		if totals[seat] <= 0 {
			t.Fatalf("seat %d congratulated with a final score of %d", seat, totals[seat])
		}
	}
	if !msg.Congrats || !msg.Thanks {
		t.Fatalf("game_over congrats=%v thanks=%v, Law D shows the table and the thanks either way",
			msg.Congrats, msg.Thanks)
	}

	for _, scores := range [][]int{{-100, -1, 0, -25}, {0, 0, 0, 0}, {-5, 0, -7, -3}} {
		quiet := gameOutcome(scores)
		if len(quiet.Winners) != 0 {
			t.Fatalf("no seat of %v is positive, yet winners = %v", scores, quiet.Winners)
		}
		if !quiet.Congrats || !quiet.Thanks {
			t.Fatalf("congrats/thanks missing for %v", scores)
		}
		if !reflect.DeepEqual(quiet.Scores, scores) {
			t.Fatalf("score table lost for %v: %v", scores, quiet.Scores)
		}
	}
	loud := gameOutcome([]int{0, 40, -40, 75})
	if !reflect.DeepEqual(loud.Winners, []int{1, 3}) {
		t.Fatalf("winners of [0,40,-40,75] = %v, want seats 1 and 3 (zero is not positive)", loud.Winners)
	}
}

// TestRematchBothAccept is the happy path of Law D: the tenth hand polls the
// human seats, the bots are answered accept server-side and never asked, and once
// every asked seat accepts, the SAME seats start a new game with the scores reset
// to zero and the beneficiado rotation back at hand 1.
func TestRematchBothAccept(t *testing.T) {
	s := newTestTable(t)
	playGameToTheTenthHandWithHuman(t, s)
	if s.Phase() != PhaseMatchEnd {
		t.Fatalf("phase after the tenth hand = %s, want %s", s.Phase(), PhaseMatchEnd)
	}
	prompts := eventsOfType(s, protocol.TRematchPrompt)
	if len(prompts) != 1 {
		t.Fatalf("rematch_prompt count = %d, want 1", len(prompts))
	}
	var prompt protocol.RematchPrompt
	decode(t, prompts[0].Payload, &prompt)
	if !reflect.DeepEqual(prompt.Seats, []int{0}) {
		t.Fatalf("rematch_prompt asked %v, want the human seat [0]", prompt.Seats)
	}
	if err := s.HandleRematch(1, true); err == nil {
		t.Fatal("a bot seat answered the poll: §3 says bots never send rematch_answer")
	}
	if pending := s.RematchPending(); len(pending) != 1 || pending[0] != 0 {
		t.Fatalf("pending answers = %v, want the bots pre-answered and seat 0 owed", pending)
	}
	if err := s.HandleRematch(0, true); err != nil {
		t.Fatalf("HandleRematch(0,true): %v", err)
	}
	if s.GameEnded() {
		t.Fatal("the poll is over once every asked seat has answered")
	}
	if s.GameClosed() {
		t.Fatal("everyone accepted, the game must not be closed")
	}
	if s.Phase() != PhasePlaying {
		t.Fatalf("after the rematch the table deals again: phase = %s, want %s (a new game opens on the fixed round 1, no auction)", s.Phase(), PhasePlaying)
	}
	if s.HandIndex() != 0 {
		t.Fatalf("rematch hand index = %d, want 0 (the game starts again at hand 1)", s.HandIndex())
	}
	for seat, total := range s.TotalBySeat() {
		if total != 0 {
			t.Fatalf("rematch left seat %d with %d points; Law D resets the scores", seat, total)
		}
	}
	if s.Beneficiado() != 1 {
		t.Fatalf("rematch dono = %d, want 1 (starter advances from seat 0)", s.Beneficiado())
	}
	if got := s.Actor(0); got != protocol.ConnHuman {
		t.Fatalf("rematch seat 0 is %s, the same seats play on", got)
	}
	if len(s.BotSeats()) != Seats-1 {
		t.Fatalf("rematch bot seats = %v, want the other three", s.BotSeats())
	}
	if over := len(eventsOfType(s, protocol.THandOver)); over != protocol.HandsPerGame {
		t.Fatalf("hand_over count after the rematch = %d, want the closed game's %d only",
			over, protocol.HandsPerGame)
	}
}

// TestRematchDeclineRoutesOut pins the other half of the poll: one seat declining
// sends it to the game main menu and closes the game for the table — no further
// hand is ever dealt from this session.
func TestRematchDeclineRoutesOut(t *testing.T) {
	s := newTestTable(t)
	playGameToTheTenthHandWithHuman(t, s)
	if err := s.HandleRematch(0, false); err != nil {
		t.Fatalf("HandleRematch(0,false): %v", err)
	}
	if !s.GameClosed() {
		t.Fatal("a decline must close the game (Law D: decliners go to the main menu)")
	}
	if s.GameEnded() {
		t.Fatal("a closed game no longer waits on the poll")
	}
	if pending := s.RematchPending(); len(pending) != 0 {
		t.Fatalf("pending answers after the decline = %v, want none", pending)
	}
	if s.Phase() != PhaseMatchEnd {
		t.Fatalf("phase after a decline = %s, want %s", s.Phase(), PhaseMatchEnd)
	}
	if err := s.HandleRematch(0, true); err == nil {
		t.Fatal("a second answer after the decline must be refused")
	}
	if err := s.PlayNextHand(); err == nil {
		t.Fatal("a closed game still plays hands")
	}
	if len(eventsOfType(s, protocol.TGameOver)) != 1 {
		t.Fatal("the closed game emitted its game_over exactly once")
	}
}

// TestLeaveClosesGameAfterGameOver pins Law D's other closing rule: once the game
// has ended, any seat that goes away closes it for everyone — the poll is dropped
// and the table cannot play on.
func TestLeaveClosesGameAfterGameOver(t *testing.T) {
	s := newTestTable(t)
	playGameToTheTenthHandWithHuman(t, s)
	if !s.GameEnded() {
		t.Fatal("the tenth hand should leave the poll open before the leave")
	}
	if err := s.ReleaseSeat(0); err != nil {
		t.Fatalf("ReleaseSeat(0): %v", err)
	}
	if !s.GameClosed() {
		t.Fatal("a leave after the game ended must close the game")
	}
	if s.GameEnded() {
		t.Fatal("the poll is over once the game is closed")
	}
	if pending := s.RematchPending(); len(pending) != 0 {
		t.Fatalf("pending answers after the leave = %v, want none", pending)
	}
	if err := s.HandleRematch(0, true); err == nil {
		t.Fatal("an answer after the leave must be refused")
	}
	if err := s.PlayNextHand(); err == nil {
		t.Fatal("a game closed by a leave still plays hands")
	}
}
