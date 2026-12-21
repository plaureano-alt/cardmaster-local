// Rotation tests for king.Table: rule 5 (quem ganha a vaza abre a seguinte)
// pins Table.Leader, TurnSeat and the order Play accepts.  These existed
// nowhere until the live session tests caught a stale leader, so they are
// pinned down directly, independent of the corpus replay.
package king

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"cardmaster-local/server/plugin"
)

// tableStep builds a plugin.Step with a raw payload (same shape as the
// scenario file, so the fixtures and these tests speak the same JSON).
func tableStep(t *testing.T, kind string, seat int, raw string) plugin.Step {
	t.Helper()
	fields := map[string]json.RawMessage{
		"kind":    json.RawMessage(`"` + kind + `"`),
		"seat":    json.RawMessage(strconv.Itoa(seat)),
		"payload": json.RawMessage(raw),
	}
	return plugin.Step{Kind: plugin.StepKind(kind), Fields: fields}
}

func play(t *testing.T, table *Table, seat int, token string) {
	t.Helper()
	step := tableStep(t, "play", seat, `{"card":"`+token+`"}`)
	if err := table.Play(step); err != nil {
		t.Fatalf("play seat %d %s: %v", seat, token, err)
	}
}

func TestKingFollowHeartsLegalMoves(t *testing.T) {
	table := &Table{Contract: NoKingOfHearts, Hands: [][]Card{gptkHand("2H KH 2C")}, Plays: gptkHand("3H")}
	got, err := table.LegalMoves(0)
	if err != nil || len(got) != 2 || !containsCard(got, KingOfHearts) || !containsCard(got, gptkHand("2H")[0]) {
		t.Fatalf("following hearts = %v, %v", got, err)
	}
}

// TestTrickWinnerLeadsNextTrick pins the rule-5 rotation of Table.Leader.
func TestTrickWinnerLeadsNextTrick(t *testing.T) {
	hands := [][]string{
		{"2C", "5C", "KC", "2D", "4D", "7D", "QD", "3H", "8H", "JH", "4S", "10S", "AS"},
		{"3C", "6C", "10C", "5D", "8D", "9D", "KD", "2H", "5H", "7H", "5S", "9S", "KS"},
		{"4C", "7C", "JC", "3D", "6D", "AD", "JD", "4H", "6H", "9H", "2S", "6S", "QS"},
		{"8C", "9C", "QC", "AC", "10D", "KH", "10H", "QH", "AH", "3S", "7S", "8S", "JS"},
	}
	rendered := make([]string, 0, len(hands))
	for _, hand := range hands {
		rendered = append(rendered, `["`+strings.Join(hand, `","`)+`"]`)
	}
	table := &Table{}
	setup := tableStep(t, "setup", 0,
		`{"hands":[`+strings.Join(rendered, ",")+`],"contract":"festa_up","trump":"S","leader":0}`)
	if err := table.Setup(setup); err != nil {
		t.Fatalf("setup: %v", err)
	}
	if table.TurnSeat() != 0 {
		t.Fatalf("a primeira vaza abre no seat %d (esperado 0)", table.TurnSeat())
	}

	play(t, table, 0, "2C")
	play(t, table, 1, "3C")
	play(t, table, 2, "4C")
	play(t, table, 3, "8C")
	if table.Tricks[0].Winner != 3 {
		t.Fatalf("vaza 1 ganha pelo seat %d (esperado 3)", table.Tricks[0].Winner)
	}
	// Rule 5: the winner of the closed trick takes the lead.
	if table.Leader != 3 || table.TurnSeat() != 3 {
		t.Fatalf("após a vaza 1 o líder é %d / a vez é %d (esperado 3/3)", table.Leader, table.TurnSeat())
	}

	play(t, table, 3, "9C")
	play(t, table, 0, "5C")
	play(t, table, 1, "10C")
	if table.TurnSeat() != 2 {
		t.Fatalf("no meio da vaza a vez é do seat %d (esperado 2)", table.TurnSeat())
	}
	play(t, table, 2, "JC")
	if table.Tricks[1].Winner != 2 {
		t.Fatalf("vaza 2 ganha pelo seat %d (esperado 2)", table.Tricks[1].Winner)
	}
	if table.Leader != 2 || table.TurnSeat() != 2 {
		t.Fatalf("após a vaza 2 o líder é %d / a vez é %d (esperado 2/2)", table.Leader, table.TurnSeat())
	}
}

// TestPlayRefusesTheStaleLeader is the regression guard: after seat 3 wins a
// trick, seat 0 (the old fixed leader) must no longer be able to open one.
func TestPlayRefusesTheStaleLeader(t *testing.T) {
	table := &Table{}
	if err := table.Setup(tableStep(t, "setup", 0, rotationSetupPayload())); err != nil {
		t.Fatalf("setup: %v", err)
	}
	play(t, table, 0, "2C")
	play(t, table, 1, "3C")
	play(t, table, 2, "4C")
	play(t, table, 3, "8C")
	if table.Tricks[0].Winner != 3 {
		t.Fatalf("vaza 1 ganha pelo seat %d (esperado 3)", table.Tricks[0].Winner)
	}
	step := tableStep(t, "play", 0, `{"card":"5C"}`)
	err := table.Play(step)
	if err == nil {
		t.Fatalf("seat 0 abriu a vaza 2 apesar de a ter ganho o seat 3")
	}
	if !strings.Contains(err.Error(), "fora da ordem") {
		t.Fatalf("erro inesperado: %v", err)
	}
}

func rotationSetupPayload() string {
	hands := [][]string{
		{"2C", "5C", "KC", "2D", "4D", "7D", "QD", "3H", "8H", "JH", "4S", "10S", "AS"},
		{"3C", "6C", "10C", "5D", "8D", "9D", "KD", "2H", "5H", "7H", "5S", "9S", "KS"},
		{"4C", "7C", "JC", "3D", "6D", "AD", "JD", "4H", "6H", "9H", "2S", "6S", "QS"},
		{"8C", "9C", "QC", "AC", "10D", "KH", "10H", "QH", "AH", "3S", "7S", "8S", "JS"},
	}
	rendered := make([]string, 0, len(hands))
	for _, hand := range hands {
		rendered = append(rendered, `["`+strings.Join(hand, `","`)+`"]`)
	}
	return `{"hands":[` + strings.Join(rendered, ",") + `],"contract":"festa_up","trump":"S","leader":0}`
}
