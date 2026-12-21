package live

import (
	"bytes"
	"encoding/json"
	"testing"

	"cardmaster-local/server/bridge"
	"cardmaster-local/server/hub"
	"cardmaster-local/server/protocol"
)

func TestBridgeASTRBSystem(t *testing.T) {
	if got := bridgeSystemOfTier("bot_astrb"); got != bridge.ProfileBBO2Over1SAYC {
		t.Fatalf("bot_astrb system = %q", got)
	}
}

func humanBridgeSession(t *testing.T, humans ...int) *Session {
	t.Helper()
	room, err := hub.NewHub().Create(protocol.GameBridge)
	if err != nil {
		t.Fatal(err)
	}
	s := New(room)
	for _, h := range humans {
		s.claimed[h] = true
	}
	if err := s.Begin(); err != nil {
		t.Fatal(err)
	}
	if err := s.Drive(); err != nil {
		t.Fatal(err)
	}
	return s
}

type explainLegal struct {
	Bid  []string `json:"bid"`
	Pass bool     `json:"pass"`
}

func TestBridgeBotPartnerCandidatesAndCallExplanations(t *testing.T) {
	s := humanBridgeSession(t, 0)
	st := s.StateFor(0)
	var l explainLegal
	if err := json.Unmarshal(st.Legal, &l); err != nil {
		t.Fatal(err)
	}
	if !l.Pass {
		t.Fatalf("seat 0 not on turn: %s", st.Legal)
	}
	if len(st.Bridge.Candidates) == 0 {
		t.Fatalf("bot partner: want candidate explanations on bridge, got none")
	}
	for _, code := range append([]string{"P"}, l.Bid...) {
		if _, ok := st.Bridge.Candidates[code]; !ok {
			t.Logf("legal call %s unmapped (honest no-data)", code)
		}
	}
	for code, e := range st.Bridge.Candidates {
		if e.System != "bbo-2over1-sayc" || e.MeaningKey == "" || e.Tags == nil {
			t.Errorf("%s: bad explanation %+v", code, e)
		}
	}
	// A bot's earlier call carries its meaning; the human's own call does not.
	if err := s.HandleAction(0, json.RawMessage(`{"pass":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := s.Drive(); err != nil {
		t.Fatal(err)
	}
	for _, c := range s.StateFor(0).Bridge.Calls {
		if c.Seat == 0 && c.Explanation != nil {
			t.Errorf("human call %+v carries an explanation", c)
		}
		if c.Seat != 0 && c.Call != "P" && c.Explanation == nil {
			t.Logf("bot call %s unmapped (honest no-data)", c.Call)
		}
	}
}

func TestBridgeHumanPartnerOmitsExplanations(t *testing.T) {
	s := humanBridgeSession(t, 0, 2)
	for seat := 0; seat < 4; seat++ {
		st := s.StateFor(seat)
		if st.Bridge.Candidates != nil {
			t.Errorf("seat %d: candidates with human or non-bot partner: %v", seat, st.Bridge.Candidates)
		}
		if seat == 0 || seat == 2 {
			if bytes.Contains(st.Legal, []byte("explanation")) {
				t.Errorf("seat %d legal carries explanations: %s", seat, st.Legal)
			}
		}
	}
	raw, _ := json.Marshal(s.StateFor(0).Bridge.Calls)
	if string(raw) == "" {
		t.Fatal("no calls json")
	}
	for _, c := range s.StateFor(0).Bridge.Calls {
		if c.Seat == 0 || c.Seat == 2 {
			if c.Explanation != nil {
				t.Errorf("human call %+v explained", c)
			}
		}
	}
}

// Explanations are public: identical for every seat and observer except that
// candidates only ride the seat on turn.
func TestBridgeCallExplanationsArePublicAcrossSeats(t *testing.T) {
	s := humanBridgeSession(t, 0)
	_ = s.HandleAction(0, json.RawMessage(`{"pass":true}`))
	_ = s.Drive()
	a, _ := json.Marshal(s.StateFor(0).Bridge.Calls)
	for seat := 1; seat < 4; seat++ {
		b, _ := json.Marshal(s.StateFor(seat).Bridge.Calls)
		if string(a) != string(b) {
			t.Errorf("seat %d sees different calls:\n%s\n%s", seat, a, b)
		}
	}
}

func TestBridgeExplanationProtocolRoundtrip(t *testing.T) {
	in := protocol.BridgeInfo{
		Calls: []protocol.BridgeCall{
			{Seat: 1, Call: "1NT", Explanation: &protocol.BridgeCallExplanation{System: "bbo-2over1-sayc", Convention: "natural", MeaningKey: "balanced opening", Tags: []string{"15-17 HCP"}}},
			{Seat: 2, Call: "P"},
		},
		Candidates: map[string]protocol.BridgeCallExplanation{"2C": {System: "bbo-2over1-sayc", Convention: "stayman", MeaningKey: "k", Tags: []string{}}},
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out protocol.BridgeInfo
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Calls[0].Explanation == nil || out.Calls[0].Explanation.Convention != "natural" || out.Calls[1].Explanation != nil || out.Candidates["2C"].Convention != "stayman" {
		t.Fatalf("roundtrip lost data: %s", raw)
	}
	var m struct {
		Calls []map[string]any `json:"calls"`
	}
	_ = json.Unmarshal(raw, &m)
	if _, has := m.Calls[1]["explanation"]; has {
		t.Errorf("absent explanation must be omitted: %s", raw)
	}
	var bare protocol.BridgeInfo
	b, _ := json.Marshal(bare)
	if string(b) != `{"board":0,"dealer":0,"vul":"","calls":null,"tricks":null,"score":{"ns":0,"ew":0,"boards":0,"boards_total":0}}` {
		t.Errorf("additive fields changed the empty payload: %s", b)
	}
}
