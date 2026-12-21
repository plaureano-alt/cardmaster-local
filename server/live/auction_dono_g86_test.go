package live

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// Gitea #86 (Paulo ruling 2026-11-24, G1/G2/G3): the owner may refuse ANY
// offer (8+ .. 13+ included) and then declares; nulos is illegal once an 8+
// was offered; a declaration outside the menu is a hard error.

// refuseAt drives a real silent auction at code and passes as the owner.
func refuseAt(t *testing.T, code string) *Session {
	t.Helper()
	s := silentPrice(t, code)
	exhaustLiveOffers(t, s)
	s.actors[s.beneficiado] = actorHuman // a bot owner would answer inside Drive
	if err := s.HandleAction(s.beneficiado, action(map[string]any{"pass": true})); err != nil {
		t.Fatalf("refusing %s: %v", code, err)
	}
	return s
}

func declareWire(t *testing.T, s *Session, payload map[string]any) error {
	t.Helper()
	return s.HandleAction(s.declarer, action(map[string]any{"declare": payload}))
}

func TestDonoRefusalOfSixPlusIsAcceptedAndOpensDeclaration(t *testing.T) {
	s := refuseAt(t, "6+")
	if s.phase != "declaration" || s.declarer != s.beneficiado || s.table.AuctionClosed {
		t.Fatalf("refusal did not open the declaration: phase=%s declarer=%d", s.phase, s.declarer)
	}
	var legal struct {
		Declare []map[string]any `json:"declare"`
	}
	if err := json.Unmarshal(legalCodes(s.table, s.phase, s.declarer, s.beneficiado), &legal); err != nil {
		t.Fatal(err)
	}
	if len(legal.Declare) != 7 {
		t.Fatalf("declare menu = %v, want 4 suits + 2 no-trump openers + nulos", legal.Declare)
	}
}

// Ruling 2026-11-24 (Paulo, #86 comentário 1429: «G1: 3»): the owner may refuse
// at ANY rung, 8+ .. 13+ included; refusing opens the declaration.
func TestDonoRefusalOfEightPlusOpensDeclaration(t *testing.T) {
	for _, code := range []string{"8+", "13+"} {
		t.Run(code, func(t *testing.T) {
			s := refuseAt(t, code)
			if s.phase != "declaration" || s.declarer != s.beneficiado || s.table.AuctionClosed {
				t.Fatalf("%s: refusal did not open the declaration: phase=%s declarer=%d", code, s.phase, s.declarer)
			}
			if _, bad := lastErrorFor(t, s, s.beneficiado); bad {
				t.Fatalf("%s: refusal answered with a wire error", code)
			}
		})
	}
}

// At 8+ the beneficiary may still ask for more. Only exhausted offers unlock
// cartear/frustrado; nulos remains forbidden by the remembered 8+.
func TestEightPlusOfferedVoicesKeepRefusalAndDropNulos(t *testing.T) {
	s := silentPrice(t, "8+")
	if got := beneficiadoVoices(s.table.Auction); !reflect.DeepEqual(got, []string{"accept", "curto"}) {
		t.Fatalf("active bidder permits only accept/curto: %v", got)
	}
	exhaustLiveOffers(t, s)
	got := beneficiadoVoices(s.table.Auction)
	for _, want := range []string{"frustrado", "cartear"} {
		if !slices.Contains(got, want) {
			t.Fatalf("8+ voices %v lack %s", got, want)
		}
	}
	if slices.Contains(got, "nulos") {
		t.Fatalf("8+ voices %v still offer nulos", got)
	}
	if active := len(s.table.Auction.Active()) > 0; active != slices.Contains(got, "curto") {
		t.Fatalf("curto must be offered iff seats are active: active=%v voices=%v", active, got)
	}
}

// With an 8+ offered the declaration menu has 6 entries (4 suits + 2 no-trump
// openers) and no nulos; nulos on the wire is illegal/illegal_bid and the
// state does not move. Without an 8+ (7+) the menu has 7 entries.
func TestDeclareMenuHasSixEntriesAfterEightPlusAndNoNulos(t *testing.T) {
	menu := func(s *Session) []map[string]any {
		var legal struct {
			Declare []map[string]any `json:"declare"`
		}
		if err := json.Unmarshal(legalCodes(s.table, s.phase, s.declarer, s.beneficiado), &legal); err != nil {
			t.Fatal(err)
		}
		return legal.Declare
	}
	s := refuseAt(t, "8+")
	entries := menu(s)
	if len(entries) != 6 {
		t.Fatalf("declare menu after 8+ = %v, want 6 entries", entries)
	}
	for _, e := range entries {
		if e["mode"] == "nulos" {
			t.Fatalf("menu offers nulos after 8+: %v", entries)
		}
	}
	if err := declareWire(t, s, map[string]any{"mode": "nulos"}); err != nil {
		t.Fatal(err)
	}
	msg, ok := lastErrorFor(t, s, s.beneficiado)
	if !ok || msg.Code != protocol.ErrCodeIllegal || msg.Why != WhyIllegalBid {
		t.Fatalf("nulos after 8+ not answered illegal/illegal_bid: %+v ok=%v", msg, ok)
	}
	if s.phase != "declaration" || s.declarer != s.beneficiado || s.table.AuctionClosed || s.table.Contract == king.FestaDown {
		t.Fatalf("rejected nulos moved the state: phase=%s contract=%s", s.phase, s.table.Contract)
	}
	if again := menu(s); !reflect.DeepEqual(again, entries) {
		t.Fatalf("rejected nulos changed the menu: %v", again)
	}
	if got := menu(refuseAt(t, "7+")); len(got) != 7 {
		t.Fatalf("declare menu at 7+ = %v, want 7 entries", got)
	}
}

func TestDonoSuitDeclarationWinsTheContractAndTrump(t *testing.T) {
	s := refuseAt(t, "3+")
	if err := declareWire(t, s, map[string]any{"mode": "suit", "suit": "H"}); err != nil {
		t.Fatal(err)
	}
	if s.table.Contract != king.FestaUp || s.table.Trump == nil || *s.table.Trump != king.Hearts {
		t.Fatalf("contract=%s trump=%v", s.table.Contract, s.table.Trump)
	}
	if s.phase != PhasePlaying || s.table.Leader != (s.beneficiado+1)%Seats {
		t.Fatalf("phase=%s leader=%d", s.phase, s.table.Leader)
	}
	if r := s.table.AuctionResult; r.Buyer != nil || r.Owner != s.beneficiado {
		t.Fatalf("a refusal has no buyer: %+v", r)
	}
}

func TestDonoNoTrumpDeclarationWinsTheContractAndOpener(t *testing.T) {
	for opener, want := range map[string]func(int) int{
		"self": func(o int) int { return o }, "left": func(o int) int { return (o + 1) % Seats },
	} {
		s := refuseAt(t, "2+")
		if err := declareWire(t, s, map[string]any{"mode": "no_trump", "opener": opener}); err != nil {
			t.Fatal(err)
		}
		if s.table.Contract != king.FestaNoTrump || s.table.Trump != nil || s.table.Leader != want(s.beneficiado) {
			t.Fatalf("%s: contract=%s trump=%v leader=%d", opener, s.table.Contract, s.table.Trump, s.table.Leader)
		}
	}
}

func TestDonoNulosRejectedAfterEightPlusOffered(t *testing.T) {
	// The guard must hold in the declaration itself: force the flag on a
	// refused 6+ (the real 8+ path is TestDeclareMenuHasSixEntriesAfterEightPlusAndNoNulos).
	s := refuseAt(t, "6+")
	s.table.Auction.EightPlusOffered = true
	for _, entry := range ownerDeclarationMenu(s.table.Auction) {
		if entry.(map[string]any)["mode"] == "nulos" {
			t.Fatal("menu offers nulos after an 8+")
		}
	}
	if err := declareWire(t, s, map[string]any{"mode": "nulos"}); err != nil {
		t.Fatal(err) // HandleAction answers on the wire instead of returning
	}
	msg, ok := lastErrorFor(t, s, s.beneficiado)
	if !ok || msg.Code != protocol.ErrCodeIllegal {
		t.Fatalf("nulos after 8+ got no wire error: %+v", msg)
	}
	if s.phase != "declaration" || s.table.AuctionClosed {
		t.Fatal("rejected nulos changed the table")
	}
}

func TestDonoNulosWithoutEightPlusIsAccepted(t *testing.T) {
	s := refuseAt(t, "6+")
	if err := declareWire(t, s, map[string]any{"mode": "nulos"}); err != nil {
		t.Fatal(err)
	}
	if s.table.Contract != king.FestaDown || s.table.Trump != nil || s.phase != PhasePlaying {
		t.Fatalf("contract=%s phase=%s", s.table.Contract, s.phase)
	}
	if s.table.AuctionResult.Buyer != nil {
		t.Fatal("nulos retake has no buyer")
	}
}

func TestDonoDeclareWireKeysDoNotShareLegacyKeys(t *testing.T) {
	keys := func(v any) map[string]bool {
		out := map[string]bool{}
		typ := reflect.TypeOf(v)
		for i := 0; i < typ.NumField(); i++ {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			out[name] = true
		}
		return out
	}
	declare, trump := keys(king.OwnerDeclaration{}), keys(king.TrumpDeclaration{})
	for key := range declare {
		if trump[key] || key == "auction_decision" || key == "bid" || key == "pass" || key == "play" {
			t.Fatalf("declare shares legacy wire key %q", key)
		}
	}
	// A legacy payload can never parse as an owner declaration.
	var d king.OwnerDeclaration
	if err := json.Unmarshal([]byte(`{"trump":"H"}`), &d); err == nil {
		t.Fatal("legacy set_trump payload parsed as declare")
	}
	if _, err := parseMove(json.RawMessage(`{"declare":{"mode":"nulos"},"pass":true}`)); err == nil {
		t.Fatal("declare combined with another move accepted")
	}
}

// After the owner refuses (at a low rung and at 8+ / 13+) every tier's own
// declareOwner answers from the menu; after an 8+ nulos is never in it.
func TestDonoBotsDeclareAfterRefusal(t *testing.T) {
	for _, code := range []string{"4+", "8+", "13+"} {
		for _, tier := range []string{"h0", "h1", "bot_gptk", "bot_astra"} {
			t.Run(code+"/"+tier, func(t *testing.T) {
				s := refuseAt(t, code)
				seat := s.declarer
				s.botTiers[seat] = tier
				s.clearBotCache()
				view, err := s.buildBotView(seat)
				if err != nil {
					t.Fatal(err)
				}
				legal, err := s.buildBotLegal(seat)
				if err != nil {
					t.Fatal(err)
				}
				bot, err := king.NewBotProvider().NewBot(tier, 7)
				if err != nil {
					t.Fatal(err)
				}
				reply, err := bot.Decide(view, legal)
				if err != nil {
					t.Fatal(err)
				}
				m, err := s.validateBotMove(seat, reply, legal)
				if err != nil || m.Declare == nil {
					t.Fatalf("reply %v: %v", reply, err)
				}
				if code != "4+" && m.Declare.Mode == king.DeclareNulos {
					t.Fatalf("%s declared nulos after %s", tier, code)
				}
				if err := s.applyLocked(seat, m); err != nil {
					t.Fatal(err)
				}
				if s.phase != PhasePlaying {
					t.Fatalf("phase=%s", s.phase)
				}
			})
		}
	}
}
