package live

import (
	"encoding/json"
	"reflect"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/sueca"
)

// TestSuecaStatePublishesRisksDealerAndLastTrick is Gitea #215/#232: the public
// snapshot carries cumulative risks, the dealer during play and the last trick.
func TestSuecaStatePublishesRisksDealerAndLastTrick(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("sueca")
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.sueca.Risks = [2]int{2, 1}
	s.mu.Unlock()
	for steps := 0; steps < 200; steps++ {
		s.mu.Lock()
		n := len(s.sueca.Tricks)
		playing := s.phase == PhasePlaying
		s.mu.Unlock()
		if playing && n >= 2 {
			break
		}
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.suecaStateForLocked(1)
	if state.RisksTotal == nil || *state.RisksTotal != [2]int{2, 1} {
		t.Fatalf("risks_total = %v, want [2 1]", state.RisksTotal)
	}
	if state.Dealer == nil || *state.Dealer != s.sueca.Dealer {
		t.Fatalf("dealer = %v, want %d", state.Dealer, s.sueca.Dealer)
	}
	last := s.sueca.Tricks[len(s.sueca.Tricks)-1]
	if state.LastTrick == nil || len(state.LastTrick.Plays) != 4 ||
		state.LastTrick.Winner != last.Winner || state.LastTrick.Lead != last.Lead {
		t.Fatalf("last_trick = %+v, want trick %+v", state.LastTrick, last)
	}
	pts := 0
	for i, play := range last.Plays {
		pts += sueca.CardPoints(play.Card)
		if state.LastTrick.Plays[i].Seat != play.Seat || state.LastTrick.Plays[i].Card != play.Card.String() {
			t.Fatalf("last_trick play %d = %+v, want %+v", i, state.LastTrick.Plays[i], play)
		}
	}
	if state.LastTrick.Points != pts {
		t.Fatalf("last_trick points = %d, want %d", state.LastTrick.Points, pts)
	}
	raw, _ := json.Marshal(state)
	var wire map[string]any
	_ = json.Unmarshal(raw, &wire)
	for _, key := range []string{"risks_total", "dealer", "last_trick", "card_points"} {
		if _, ok := wire[key]; !ok {
			t.Fatalf("wire snapshot lacks %q", key)
		}
	}
}

// TestSuecaGameOutcomeCrownsOnlyTheWinnerTeam is Gitea #194.
func TestSuecaGameOutcomeCrownsOnlyTheWinnerTeam(t *testing.T) {
	cases := []struct {
		name   string
		risks  [2]int
		winner int
		want   []int
	}{
		{"2-1 hand race, team 0 at 4-2", [2]int{4, 2}, 0, []int{0, 2}},
		{"3-1 team 1", [2]int{1, 4}, 1, []int{1, 3}},
		{"4-0 team 0", [2]int{4, 0}, 0, []int{0, 2}},
		{"4-3 team 1 wins only if flagged", [2]int{3, 5}, 1, []int{1, 3}},
		{"tie crowns nobody", [2]int{4, 4}, -1, []int{}},
	}
	for _, tc := range cases {
		totals := make([]int, Seats)
		for seat := range totals {
			totals[seat] = tc.risks[teamForSeat(seat)]
		}
		got := suecaGameOutcome(totals, tc.winner)
		if !reflect.DeepEqual(got.Winners, tc.want) {
			t.Errorf("%s: winners = %v, want %v", tc.name, got.Winners, tc.want)
		}
		if !reflect.DeepEqual(got.Scores, totals) {
			t.Errorf("%s: scores = %v, want %v", tc.name, got.Scores, totals)
		}
	}
}

// TestSuecaMatchEndGameOverUsesWinnerTeam drives a real table to match end with
// both teams holding risks and checks the broadcast outcome (#194).
func TestSuecaMatchEndGameOverUsesWinnerTeam(t *testing.T) {
	h := hub.NewHub()
	room, err := h.Create("sueca")
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.sueca.Risks = [2]int{3, 3}
	s.mu.Unlock()
	playSuecaMatchOut(t, s)
	s.mu.Lock()
	defer s.mu.Unlock()
	want := suecaGameOutcome(s.totalBySeat, s.sueca.WinnerTeam)
	if !reflect.DeepEqual(s.lastGameOver.Winners, want.Winners) {
		t.Fatalf("winners = %v, want %v", s.lastGameOver.Winners, want.Winners)
	}
	if len(s.lastGameOver.Winners) > 2 {
		t.Fatalf("both teams crowned: %v", s.lastGameOver.Winners)
	}
}

// playSuecaMatchOut drives an all-bot table hand after hand until the match ends.
func playSuecaMatchOut(t *testing.T, s *Session) {
	t.Helper()
	for hands := 0; hands < 40 && !s.GameEnded(); hands++ {
		if err := s.Drive(); err != nil {
			t.Fatal(err)
		}
		if s.GameEnded() {
			return
		}
		if err := s.playNextSuecaHand(); err != nil {
			t.Fatal(err)
		}
	}
	if !s.GameEnded() {
		t.Fatal("match did not end")
	}
}

// suecaMatchEndWithHumans plays an all-bot Sueca match to its end, then seats
// two humans (0 = host, 1 = non-host) and re-asks both, as a reconnect does.
func suecaMatchEndWithHumans(t *testing.T) *Session {
	t.Helper()
	h := hub.NewHub()
	room, err := h.Create("sueca")
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	playSuecaMatchOut(t, s)
	for _, seat := range []int{0, 1} {
		if err := s.ClaimSeat(seat); err != nil {
			t.Fatal(err)
		}
		if err := s.ReplayEndgame(seat); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// TestSuecaNonHostHumanRematchVote is Gitea #195: the poll covers every human
// seat, so a non-host human accepts/declines through the same rematch_answer.
func TestSuecaNonHostHumanRematchVote(t *testing.T) {
	s := suecaMatchEndWithHumans(t)
	if got := s.RematchPending(); !reflect.DeepEqual(got, []int{0, 1}) {
		t.Fatalf("pending = %v, want both humans", got)
	}
	if err := s.HandleRematch(1, true); err != nil {
		t.Fatalf("non-host accept: %v", err)
	}
	if got := s.RematchPending(); !reflect.DeepEqual(got, []int{0}) {
		t.Fatalf("pending after non-host accept = %v", got)
	}
	if err := s.HandleRematch(0, true); err != nil {
		t.Fatal(err)
	}
	if s.Phase() == PhaseMatchEnd || s.GameClosed() {
		t.Fatalf("unanimous rematch did not restart (phase %s)", s.Phase())
	}
}

func TestSuecaNonHostHumanRematchDecline(t *testing.T) {
	s := suecaMatchEndWithHumans(t)
	if err := s.HandleRematch(1, false); err != nil {
		t.Fatalf("non-host decline: %v", err)
	}
	if !s.GameClosed() {
		t.Fatal("non-host decline must close the table")
	}
}
