package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"cardmaster-local/server/plugin"
)

func newAlmiranteForTest(t *testing.T) plugin.BotPlayer {
	t.Helper()
	b, err := NewBotProvider().NewBot("bot_almirante", 1)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func almiranteTokens(s string) []any {
	out := []any{}
	for _, v := range strings.Fields(s) {
		out = append(out, v)
	}
	return out
}

// Rank groups in wire suit order: clubs.diamonds.hearts.spades.
func almiranteTestHand(groups string) []any {
	var out []any
	for s, group := range strings.Split(groups, ".") {
		for _, rank := range group {
			out = append(out, string(rank)+string("CDHS"[s]))
		}
	}
	return out
}

func almiranteBiddingFixture(t *testing.T, hand, calls string, vul Vul) (map[string]any, map[string]any) {
	t.Helper()
	a := NewAuction(North)
	for _, c := range strings.Fields(calls) {
		if err := a.Make(parse(t, c)); err != nil {
			t.Fatal(err)
		}
	}
	h := almiranteTestHand(hand)
	if len(h) != 13 {
		t.Fatalf("fixture %q has %d cards", hand, len(h))
	}
	legal := map[string]any{"pass": false, "bid": []any{}, "play": []any{}}
	for _, c := range a.LegalCalls() {
		if c == PassCall {
			legal["pass"] = true
		} else {
			legal["bid"] = append(legal["bid"].([]any), c.String())
		}
	}
	return map[string]any{
		"phase": "auction", "dealer": 0, "you": int(a.Turn()), "hand": h,
		"calls": almiranteTokens(calls), "seed": int64(71),
		"vul": map[string]any{"ns": vul.Vulnerable(North), "ew": vul.Vulnerable(East), "code": vul.String()},
	}, legal
}

func almiranteDecision(t *testing.T, b plugin.BotPlayer, view, legal map[string]any) string {
	t.Helper()
	move, err := b.Decide(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	if len(move) == 1 {
		if move["pass"] == true && legal["pass"] == true {
			return "P"
		}
		for _, field := range []string{"bid", "play"} {
			if s, ok := move[field].(string); ok && slices.Contains(legal[field].([]any), any(s)) {
				return s
			}
		}
	}
	t.Fatalf("illegal reply %v to %v", move, legal)
	return ""
}

func TestBotAlmiranteBidsTheBBOProfile(t *testing.T) {
	b := newAlmiranteForTest(t)
	if p, ok := b.(interface{ convProfile() string }); !ok || p.convProfile() != "bbo-2over1-sayc" {
		t.Fatal("missing bbo-2over1-sayc profile")
	}
	for _, tc := range []struct {
		name, hand, calls, want string
		vul                     Vul
	}{
		{"opening-12", "A32.K2.KQ543.762", "", "1H", VulNone},
		{"higher-five-five", "A2.2.KQ543.KJ876", "", "1S", VulNone},
		{"four-four-minors", "KJ32.AQ42.8.Q432", "", "1D", VulNone},
		{"4432-three-clubs-two-diamonds", "AQ43.K2.754.KJ32", "", "1C", VulNone},
		{"4432-three-diamonds-two-clubs", "AK43.KJ32.85.Q32", "", "1D", VulNone},
		{"notrump-15", "AQ32.KJ2.KQ3.765", "", "1NT", VulNone},
		{"notrump-17-minor-five", "AK432.KQ2.QJ3.Q2", "", "1NT", VulNone},
		{"outside-nt-18", "AK43.KQ2.KJ3.Q32", "", "1C", VulNone},
		{"balanced-five-card-major", "A32.K2.KQ543.KJ2", "", "1NT", VulNone},
		{"weak-two-floor", "K32.76.Q98765.32", "", "2H", VulNone},
		{"weak-two-ceiling", "A2.72.Q32.KJ8765", "", "2S", VulNone},
		{"weak-two-diamonds", "K32.QJ9876.32.32", "", "2D", VulNone},
		{"no-weak-clubs", "KQ9876.Q32.32.32", "", "P", VulNone},
		{"eleven-is-not-weak", "A2.72.K32.KJ8765", "", "P", VulNone},
		{"strong-clubs-22", "AK32.AK2.KQ3.K32", "", "2C", VulNone},
		{"strong-clubs-nine-tricks", "2.AKQJ987.A32.A2", "", "2C", VulNone},
		{"strong-clubs-forcing", "432.432.5432.432", "2C P", "2D", VulNone},
		{"waiting-does-not-promise-diamonds", "2.AK2.AKQJ987.32", "2C P 2D P", "2H", VulNone},
		{"strong-opener-places-positive-nt", "AK32.AK2.KQ3.K32", "2C P 2NT P", "3NT", VulNone},
		{"positive-nt-small-slam", "AK32.AK2.AQ3.AJ2", "2C P 2NT P", "6NT", VulNone},
		{"single-raise-six", "A32.432.Q543.432", "1H P", "2H", VulNone},
		{"limit-raise-ten", "A32.K32.K543.432", "1H P", "3H", VulNone},
		{"three-card-major-constructive-nine", "AQ32.K32.543.432", "1H P", "2H", VulNone},
		{"show-major-before-minor-support", "432.543.KQ32.J32", "1D P", "1H", VulNone},
		{"two-over-one-forcing", "AK43.KQ42.432.J2", "1S P", "2D", VulNone},
		{"two-over-one-patient-rebid", "543.K2.AKJ76.Q32", "1H P 2C P", "2H", VulNone},
		{"two-over-one-without-stoppers-rebids-suit", "KQ43.2.AK543.432", "1H P 2C P", "2H", VulNone},
		{"two-over-one-does-not-jump-to-slam", "AKQJ.K.AK543.432", "1H P 2C P", "2H", VulNone},
		{"one-over-one", "K32.32.Q432.J432", "1D P", "1H", VulNone},
		{"four-spades-starts-Stayman", "A32.K32.Q32.J432", "1NT P", "2C", VulNone},
		{"small-slam-investigation-Gerber", "AK32.KQ2.KQ3.J32", "1NT P", "4C", VulNone},
		{"balanced-game-without-major", "AK32.KQ2.KQ3.A32", "1C P", "3NT", VulNone},
		{"strong-without-major-fit-starts-two-over-one", "AKQ43.KQ2.A2.K43", "1H P", "2C", VulNone},
		{"major-slam-starts-Jacoby", "AK2.AQ2.AKJ54.32", "1H P", "2NT", VulNone},
		{"long-major-starts-Jacoby", "K.A.AKQJT987654.", "1H P", "2NT", VulNone},
		{"stop-at-six", "AK32.KQ2.KQ3.J32", "1NT P 6NT P", "P", VulNone},
		{"overcall-good-five-eight", "32.A32.432.KJ987", "1H", "1S", VulNone},
		{"no-phantom-with-bad-five", "AQ2.K32.32.98765", "1H", "P", VulNone},
		{"minor-overcall-needs-eight", "32.KQJ87.432.432", "1C", "P", VulNone},
		{"natural-overcall-advance", "AQ32.KQ32.A2.Q32", "1C 1D 1S", "2D", VulNone},
		{"takeout-values-and-tolerance", "AQ32.K432.2.KJ32", "1H", "X", VulNone},
		{"five-five-lowest-unbid-suits", "AQ432.KQ432.2.32", "1H", "2NT", VulNone},
		{"advance-partners-takeout", "432.432.32.98765", "1H X P", "1S", VulNone},
		{"forced-advance-promises-no-points", "AQ32.K432.2.KJ32", "1H X P 1S P", "P", VulNone},
		{"sacrifice-favourable", "2.K32.QJ987.5432", "1H 3S", "4H", VulEW},
		{"decline-vulnerable-sacrifice", "2.K32.QJ987.5432", "1H 3S", "P", VulAll},
		{"penalty-with-cashable-set", "A32.K32.432.5432", "7NT", "X", VulNone},
		{"no-speculative-penalty", "432.432.432.J432", "7NT", "P", VulNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, l := almiranteBiddingFixture(t, tc.hand, tc.calls, tc.vul)
			if got := almiranteDecision(t, b, v, l); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func almiranteTestTrick(leader int, codes string) map[string]any {
	var plays []any
	for i, card := range strings.Fields(codes) {
		plays = append(plays, map[string]any{"seat": (leader + i) % 4, "card": card})
	}
	return map[string]any{"leader": leader, "cards": plays}
}

func almirantePlayFixture(you, declarer, leader int, contract, own, dummy, current, calls string, table ...any) (map[string]any, map[string]any) {
	d := (declarer + 2) % 4
	turn := (leader + len(strings.Fields(current))) % 4
	plays := almiranteTokens(own)
	if turn == d {
		plays = almiranteTokens(dummy)
	}
	// The caller supplies the host's follow-suit set for non-leads.
	v := map[string]any{
		"phase": "play", "seed": int64(71), "dealer": 0, "you": you, "turn": turn,
		"declarer": declarer, "dummy": d, "contract": contract, "trump": contract[1:],
		"hand": almiranteTokens(own), "calls": almiranteTokens(calls), "table": table,
		"current": almiranteTestTrick(leader, current), "tricks_left": 13 - len(table),
	}
	if dummy != "" {
		v["dummy_hand"] = almiranteTokens(dummy)
	}
	return v, map[string]any{"play": plays, "pass": false, "bid": []any{}}
}

func TestBotAlmiranteUsesAuctionAndTrickHistory(t *testing.T) {
	b := newAlmiranteForTest(t)
	check := func(t *testing.T, v, l map[string]any, with, without string) {
		t.Helper()
		if got := almiranteDecision(t, b, v, l); got != with {
			t.Fatalf("history: got %s, want %s", got, with)
		}
		v["calls"], v["table"] = []any{}, []any{}
		if got := almiranteDecision(t, b, v, l); got != without {
			t.Fatalf("same position minus history: got %s, want %s", got, without)
		}
	}
	t.Run("spent-ace-establishes-the-king", func(t *testing.T) {
		// With AH gone, run the established hearts. Otherwise cash AD.
		v, l := almirantePlayFixture(0, 0, 0, "3NT", "KH QH 4H AD 3D 2C JC 8C 5D QD 8H",
			"2H 2D 4D 6D 3C 4C 5C 6C 5S 6S 7S", "", "1H P 2C P 3NT P P P",
			almiranteTestTrick(1, "AH 3H 6H 5H"), almiranteTestTrick(1, "2S 3S 4S AS"))
		check(t, v, l, "KH", "AD")
	})
	t.Run("spent-honour-never-played-again", func(t *testing.T) {
		// Deliberately inconsistent cache: the completed trick is the
		// receipt for AS, even if hand and offered plays still contain it.
		v, l := almirantePlayFixture(0, 0, 0, "4S", "AS 2S AH 3H", "4S 5H", "", "",
			almiranteTestTrick(1, "3S 5S 6S AS"))
		check(t, v, l, "AH", "AS")
	})
	t.Run("return-partners-established-suit", func(t *testing.T) {
		// North opened hearts and led AH (East showed out). South won
		// the next trick with AS. Both declarer and dummy are now known
		// void in hearts; 4H gives partner's long hearts the lead at NT.
		v, l := almirantePlayFixture(2, 1, 2, "3NT", "4H 7C 8C 9C TC JC 6D 7D 8D 9S",
			"2D 4D 9D TD JD QD 8S TS QS JS", "", "1H 1NT P 3NT P P P",
			almiranteTestTrick(2, "2S 5S KS 7S"), almiranteTestTrick(0, "AH 3D 2H 5D"), almiranteTestTrick(0, "3S 4S AS 6S"))
		check(t, v, l, "4H", "JC")
	})
	t.Run("auction-alone-changes-opening-lead", func(t *testing.T) {
		v, l := almirantePlayFixture(2, 1, 2, "3NT", "8H 5H 2H KS 9S 7S 4S 3C 5C 7C 2D 4D 6D", "", "", "1H 3NT P P P")
		check(t, v, l, "2H", "4S")
	})
	t.Run("declarer-holds-up-in-bid-suit", func(t *testing.T) {
		v, l := almirantePlayFixture(0, 0, 1, "3NT", "AS 3S 2S 8C", "2C", "TS 7S JS", "1C 1S 2D P 3NT P P P")
		l["play"] = almiranteTokens("AS 3S 2S")
		check(t, v, l, "2S", "AS")
	})
	t.Run("shown-void-changes-declarer-line", func(t *testing.T) {
		// West discarded on a club. With trumps outstanding AC risks
		// a ruff; cash AD instead. Without the show-out run long clubs.
		v, l := almirantePlayFixture(0, 0, 0, "4S", "AC KC QC AD 2D 5D 4S 5S 8S 9S QS 7H",
			"3C 5C 6C 4D 6D 8D 3S 7S TS JS 8H 9H", "", "1S P 2C P 4S P P P",
			almiranteTestTrick(1, "2C 4C 2H JC"))
		check(t, v, l, "AD", "AC")
	})
}

func TestBotAlmiranteSafetyPlays(t *testing.T) {
	b := newAlmiranteForTest(t)
	for _, tc := range []struct {
		name                                          string
		you, decl, lead                               int
		contract, own, dummy, cur, calls, legal, want string
	}{
		{"top-of-sequence", 1, 0, 1, "3NT", "KH QH JH 4H AS 2S", "", "", "3NT P P P", "", "KH"},
		{"fourth-best", 1, 0, 1, "3NT", "KH TH 8H 5H 2H 3C 4C", "", "", "3NT P P P", "", "5H"},
		{"protect-ace-in-declarers-suit", 1, 0, 1, "3NT", "AS 9S 7S 5S 2S 8C 6C 4C", "", "", "1S P 2D P 3NT P P P", "", "4C"},
		{"draw-trumps-in-control", 0, 0, 0, "4H", "AH KH QH 4H AC 2C", "3H 4C", "", "4H P P P", "", "AH"},
		{"dummy-plays-cheapest-winner-last", 0, 0, 3, "3NT", "3C", "AD QD 3D", "JD TD 4D", "", "AD QD 3D", "QD"},
		{"dummy-leaves-partners-jack-alone", 0, 0, 3, "3NT", "3C", "AD QD 3D", "TD JD 4D", "", "AD QD 3D", "3D"},
		{"hold-up-single-nt-stopper", 0, 0, 1, "3NT", "AS 3S 2S 8C", "2C", "KS 7S 4S", "1C 1S 2D P 3NT P P P", "AS 3S 2S", "2S"},
		{"win-with-queen-without-spending-ace", 0, 0, 1, "3NT", "AS QS 2S 8C", "2C", "TS 7S JS", "1C 1S 2D P 3NT P P P", "AS QS 2S", "QS"},
		{"finesse-only-toward-tenace", 0, 0, 0, "3NT", "2C", "AS QS 3S 3C", "2S 4S", "3NT P P P", "AS QS 3S", "QS"},
		{"cover-for-promotion", 1, 0, 0, "3NT", "KH 4H", "AH 3H", "QH", "", "KH 4H", "KH"},
		{"do-not-cover-touching-honours-in-dummy", 3, 0, 2, "3NT", "KH 4H", "JH 3H", "QH", "", "KH 4H", "4H"},
		{"do-not-trump-partners-winner", 2, 1, 0, "4S", "2S 3C", "2D", "AH 3H", "", "", "3C"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, l := almirantePlayFixture(tc.you, tc.decl, tc.lead, tc.contract, tc.own, tc.dummy, tc.cur, tc.calls)
			if tc.legal != "" {
				l["play"] = almiranteTokens(tc.legal)
			}
			if got := almiranteDecision(t, b, v, l); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestBotAlmiranteSurvivesARandomPartner(t *testing.T) {
	b := newAlmiranteForTest(t)
	for _, seq := range []string{"7C P", "7NT X", "1H P 7D P"} {
		v, l := almiranteBiddingFixture(t, "AK32.KQ2.KQ3.J32", seq, VulNS)
		if got := almiranteDecision(t, b, v, l); got != "P" {
			t.Fatalf("invented meaning for %q: %s", seq, got)
		}
	}
}

func TestBotAlmiranteDeterministicOnPublicState(t *testing.T) {
	b := newAlmiranteForTest(t)
	v, l := almirantePlayFixture(1, 0, 1, "3NT", "KS 9S 7S 4S KH 9H 7H 4H", "", "", "3NT P P P")
	first := almiranteDecision(t, b, v, l)
	if first != "4H" && first != "4S" {
		t.Fatalf("not a fourth-best lead: %s", first)
	}
	slices.Reverse(l["play"].([]any))
	seen := map[string]bool{}
	for seed := int64(0); seed < 32; seed++ {
		v["seed"] = seed
		seen[almiranteDecision(t, b, v, l)] = true
	}
	v["seed"] = int64(71)
	if got := almiranteDecision(t, b, v, l); got != first || len(seen) != 2 {
		t.Fatalf("same position %s then %s; seeded ties %v", first, got, seen)
	}
}

func TestBotAlmiranteErrorsInsteadOfSubstituting(t *testing.T) {
	b := newAlmiranteForTest(t)
	v, l := almiranteBiddingFixture(t, "A32.K2.KQ543.762", "", VulNone)
	l["bid"] = almiranteTokens("1C") // opening hand wants 1H, pass is offered too
	p, m := almirantePlayFixture(1, 0, 1, "1NT", "AS 2S", "", "", "")
	m["play"] = almiranteTokens("AC")
	stale, offered := almirantePlayFixture(0, 0, 0, "4S", "AS AH", "4S", "", "",
		almiranteTestTrick(0, "AS 3S 5S 6S"))
	offered["play"] = almiranteTokens("AS")
	for _, args := range [][2]any{{v, l}, {p, m}, {stale, offered}, {nil, l}, {v, nil}} {
		reply, err := b.Decide(args[0], args[1])
		if reply != nil || err == nil || !strings.HasPrefix(err.Error(), "bot_almirante:") {
			t.Errorf("silent substitution: reply=%v err=%v", reply, err)
		}
	}
}

func TestBotAlmiranteReadsNoHiddenInformation(t *testing.T) {
	fs := token.NewFileSet()
	parseFile := func(path string) *ast.File {
		t.Helper()
		f, err := parser.ParseFile(fs, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	literal := func(e ast.Expr) string {
		s, ok := e.(*ast.BasicLit)
		if !ok || s.Kind != token.STRING {
			return ""
		}
		v, _ := strconv.Unquote(s.Value)
		return v
	}
	published := map[string]bool{}
	for _, d := range parseFile("../live/bridge_live.go").Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || f.Name.Name != "buildBridgeBotView" {
			continue
		}
		for _, stmt := range f.Body.List {
			if ret, ok := stmt.(*ast.ReturnStmt); ok {
				if m, ok := ret.Results[0].(*ast.CompositeLit); ok {
					for _, e := range m.Elts {
						published[literal(e.(*ast.KeyValueExpr).Key)] = true
					}
				}
			}
		}
	}
	read := map[string]bool{}
	// Audit the shared auction engine too. Whole-view handoff is allowed
	// only to these audited, package-local convention entry points.
	for _, path := range []string{"bot_almirante.go", "conventions.go", "conventions_explain.go"} {
		file := parseFile(path)
		allowed := map[*ast.Ident]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if fn, ok := call.Fun.(*ast.Ident); ok && (fn.Name == "conventionMove" || fn.Name == "conventionContext" || fn.Name == "describeConventionCall" || fn.Name == "ChooseConventionCall") {
					for _, arg := range call.Args {
						if id, ok := arg.(*ast.Ident); ok && id.Name == "view" {
							allowed[id] = true
						}
					}
				}
			}
			idx, ok := n.(*ast.IndexExpr)
			if !ok {
				return true
			}
			id, ok := idx.X.(*ast.Ident)
			if ok && id.Name == "view" {
				k := literal(idx.Index)
				if k == "" || !published[k] {
					t.Errorf("unpublished/dynamic view key %q at %s", k, fs.Position(idx.Pos()))
				}
				allowed[id], read[k] = true, true
			}
			return true
		})
		ast.Inspect(file, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "view" && !allowed[id] && (id.Obj == nil || id.Obj.Pos() != id.Pos()) {
				t.Errorf("raw view escapes at %s", fs.Position(id.Pos()))
			}
			if id, ok := n.(*ast.Ident); ok {
				switch id.Name {
				case "Deal", "Board", "Round", "Auction", "LegalCalls", "NewRound", "NewAuction":
					t.Errorf("bot reaches for engine state/legality %s at %s", id, fs.Position(id.Pos()))
				}
			}
			return true
		})
	}
	for _, k := range []string{"calls", "table", "current", "hand", "dummy_hand", "seed"} {
		if !read[k] {
			t.Errorf("missing audited public input %q", k)
		}
	}
	// Even a misbehaving caller cannot reveal dummy to the opening leader.
	b := newAlmiranteForTest(t)
	v, l := almirantePlayFixture(1, 0, 1, "2S", "KH TH 8H 5H 2H 8C 6C 4C", "", "", "2S P P P")
	for _, dummy := range []any{nil, almiranteTokens("AS 2C")} {
		v["dummy_hand"] = dummy
		if lead := almiranteDecision(t, b, v, l); lead != "5H" {
			t.Errorf("opening lead used unexposed dummy: %s", lead)
		}
	}
}
