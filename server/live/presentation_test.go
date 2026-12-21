package live

import "testing"

func TestPresentationReclaimInvalidatesBotTurn(t *testing.T) {
	s := newTestTable(t)
	s.EnablePresentationGate()
	if err := s.BeginAt(0); err != nil {
		t.Fatal(err)
	}
	before := s.StateFor(0)
	if before.ExpectedSeat == nil || !before.TurnBot {
		t.Fatal("missing bot turn")
	}
	if err := s.ClaimSeat(*before.ExpectedSeat); err != nil {
		t.Fatal(err)
	}
	after := s.StateFor(0)
	if after.TurnBot || after.TurnRevision <= before.TurnRevision {
		t.Fatalf("reclaim did not publish a new human turn: %+v", after)
	}
	if s.AcknowledgePresentation(before.TurnRevision) {
		t.Fatal("stale bot ACK accepted")
	}
}

func TestPresentationRevisionRejectsStaleAndHuman(t *testing.T) {
	s := newTestTable(t)
	s.EnablePresentationGate()
	if err := s.ClaimSeat(0); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginAt(0); err != nil {
		t.Fatal(err)
	}
	st := s.StateFor(0)
	turn, done := s.PresentationWait()
	if turn == 0 || done == nil || st.TurnRevision != turn || !st.TurnBot {
		t.Fatalf("bot state %+v turn %d", st, turn)
	}
	if s.AcknowledgePresentation(turn+1) || s.AcknowledgePresentation(0) {
		t.Fatal("accepted invalid turn")
	}
	select {
	case <-done:
		t.Fatal("stale confirmation opened gate")
	default:
	}
	if !s.AcknowledgePresentation(turn) || s.AcknowledgePresentation(turn) {
		t.Fatal("ack not exactly once")
	}
	select {
	case <-done:
	default:
		t.Fatal("ack did not open gate")
	}
	if err := s.Step(); err != nil {
		t.Fatal(err)
	}
	if s.AcknowledgePresentation(turn) {
		t.Fatal("old acknowledgement released new turn")
	}
	for s.BotTurn() {
		if err := s.Step(); err != nil {
			t.Fatal(err)
		}
	}
	st = s.StateFor(0)
	if st.ExpectedSeat == nil || *st.ExpectedSeat != 0 || st.TurnBot {
		t.Fatalf("human state %+v", st)
	}
	if s.AcknowledgePresentation(st.TurnRevision) {
		t.Fatal("human turn acknowledged")
	}
}
