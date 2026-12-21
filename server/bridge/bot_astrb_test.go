package bridge

import (
	"go/ast"
	"go/parser"
	"go/token"
	"math/bits"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func astrbTestLead() (map[string]any, map[string]any) {
	return almirantePlayFixture(1, 0, 1, "3NT", "8H 5H 2H KS 9S 7S 4S 3C 5C 7C 2D 4D 6D", "", "", "1H 3NT P P P")
}
func TestBotAstrbIsolation(t *testing.T) {
	published := map[string]bool{}
	for _, k := range strings.Fields("phase you dealer seed hand calls turn declarer dummy contract table current dummy_hand vul") {
		published[k] = true
	}
	allowedImports := map[string]bool{"fmt": true, "math": true, "math/bits": true, "sort": true, "slices": true, "strings": true}
	fs := token.NewFileSet()
	for _, path := range []string{"bot_astrb.go", "bot_astrb_belief.go", "bot_astrb_auction.go", "bot_astrb_play.go"} {
		f, err := parser.ParseFile(fs, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range f.Imports {
			p, _ := strconv.Unquote(im.Path.Value)
			if !allowedImports[p] {
				t.Errorf("non-approved import %s", p)
			}
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil && !strings.HasPrefix(d.Name.Name, "astrb") {
					t.Errorf("unprefixed %s", d.Name.Name)
				}
			case *ast.GenDecl:
				for _, sp := range d.Specs {
					switch sp := sp.(type) {
					case *ast.TypeSpec:
						if !strings.HasPrefix(sp.Name.Name, "astrb") {
							t.Errorf("unprefixed %s", sp.Name.Name)
						}
					case *ast.ValueSpec:
						for _, name := range sp.Names {
							if !strings.HasPrefix(name.Name, "astrb") {
								t.Errorf("unprefixed %s", name.Name)
							}
						}
					}
				}
			}
		}
		allowed := map[*ast.Ident]bool{}
		views := map[*ast.Object]bool{}
		ast.Inspect(f, func(n ast.Node) bool {
			if ix, ok := n.(*ast.IndexExpr); ok {
				if id, ok := ix.X.(*ast.Ident); ok && (id.Name == "v" || id.Name == "view") {
					lit, ok := ix.Index.(*ast.BasicLit)
					key := ""
					if ok {
						key, _ = strconv.Unquote(lit.Value)
					}
					if !published[key] {
						t.Errorf("non-public/dynamic key %q at %s", key, fs.Position(ix.Pos()))
					}
					allowed[id] = true
					views[id.Obj] = true
				}
			}
			if call, ok := n.(*ast.CallExpr); ok {
				if fn, ok := call.Fun.(*ast.Ident); ok {
					switch fn.Name {
					case "astrbAuction", "astrbVulnerability", "ChooseConventionCall", "conventionContext", "DescribeCall":
						for _, a := range call.Args {
							if id, ok := a.(*ast.Ident); ok && id.Name == "v" {
								allowed[id] = true
								views[id.Obj] = true
							}
						}
					}
				}
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				switch id.Name {
				case "Deal", "Board", "Round", "Auction", "LegalCalls", "NewRound", "NewAuction":
					t.Errorf("engine access %s at %s", id, fs.Position(id.Pos()))
				}
				if views[id.Obj] && !allowed[id] && (id.Obj == nil || id.Obj.Pos() != id.Pos()) {
					t.Errorf("view escape at %s", fs.Position(id.Pos()))
				}
			}
			return true
		})
	}
}
func TestBotAstrbSeedAndOpeningLeadNonLeak(t *testing.T) {
	v, l := astrbTestLead()
	a, _ := NewBotProvider().NewBot("bot_astrb", 1)
	b, _ := NewBotProvider().NewBot("bot_astrb", 9999)
	first := almiranteDecision(t, a, v, l)
	slices.Reverse(l["play"].([]any))
	for _, dummy := range []any{nil, "malformed hidden dummy", almiranteTokens("AS AC AD AH")} {
		v["dummy_hand"] = dummy
		v["hands"] = map[string]any{"unpublished": "poison"}
		if got := almiranteDecision(t, b, v, l); got != first {
			t.Fatalf("construction seed, menu order or hidden dummy leaked: %s/%s", first, got)
		}
	}
	v["seed"] = int64(158)
	if x, y := almiranteDecision(t, a, v, l), almiranteDecision(t, b, v, l); x != y {
		t.Fatal("same published seed differs")
	}
}
func TestBotAstrbMixedConventionExplanationParity(t *testing.T) {
	for _, tier := range []string{"bot_almirante", "bot_timoneiro", "h0", "h1"} {
		for _, tc := range [][2]string{
			{"AK32.AK2.KQ3.K32", ""}, {"432.432.5432.432", "2C P"},
			{"AQ32.KJ2.KQ3.765", ""}, {"K32.76.Q98765.32", ""},
			{"AK43.KQ42.432.J2", "1S P"}, {"A32.432.Q543.432", "1H P"},
		} {
			v, l := almiranteBiddingFixture(t, tc[0], tc[1], VulNone)
			bot := &astrbBot{}
			m, e, err := bot.DecideWithExplanation(v, l)
			if err != nil {
				t.Fatal(err)
			}
			plain, err := bot.Decide(v, l)
			if err != nil || !reflect.DeepEqual(m, plain) {
				t.Fatal("explanation changed move")
			}
			partner, _ := NewBotProvider().NewBot(tier, 55)
			pm, err := partner.Decide(v, l)
			if err != nil || !reflect.DeepEqual(m, pm) {
				t.Fatalf("mixed %s agreement: %v/%v: %v", tier, m, pm, err)
			}
			call := PassCall
			if code, ok := m["bid"].(string); ok {
				call, _ = ParseCall(code)
			}
			if !reflect.DeepEqual(e, DescribeCall(v, call)) {
				t.Fatal("dishonest explanation")
			}
			if bot.convProfile() != ProfileBBO2Over1SAYC {
				t.Fatal("wrong profile")
			}
		}
	}
	// Competitive search must explain its actual move as well.
	v, l := almiranteBiddingFixture(t, "AK32.KQ2.KQ3.J32", "4H P P", VulNone)
	m, e, err := (&astrbBot{}).DecideWithExplanation(v, l)
	if err != nil {
		t.Fatal(err)
	}
	call := PassCall
	if code, ok := m["bid"].(string); ok {
		call, _ = ParseCall(code)
	}
	want := DescribeCall(v, call)
	if want.Tags == nil {
		want.Tags = []string{}
	}
	if !reflect.DeepEqual(e, want) {
		t.Fatal("competitive tooltip not selected call")
	}
}
func TestBotAstrbPointsMatchLaw77(t *testing.T) {
	for level := 1; level <= 7; level++ {
		for suit := Clubs; suit <= NoTrump; suit++ {
			for doubled := 0; doubled < 3; doubled++ {
				for _, vul := range []bool{false, true} {
					for tricks := 0; tricks <= 13; tricks++ {
						v := VulNone
						if vul {
							v = VulAll
						}
						want := Score(Board{}, Contract{Level: level, Suit: suit}, Doubled(doubled), v, tricks).Declarer
						if got := astrbPoints(BidCall(level, suit), doubled, vul, tricks); got != want {
							t.Fatalf("Law77 %d/%d/%d/%t/%d: %d/%d", level, suit, doubled, vul, tricks, got, want)
						}
					}
				}
			}
		}
	}
}
func TestBotAstrbMatchingAndSoftImpossibleBids(t *testing.T) {
	p := astrbPosition{}
	p.public.visible[0] = true
	p.public.hands[0] = almiranteHolding{almiranteFull, 0, 0, 0}
	p.public.void[1][Hearts] = true
	p.public.void[1][Spades] = true
	p.public.void[2][Diamonds] = true
	p.public.void[3][Diamonds] = true
	for seat := range p.belief {
		p.belief[seat].hcp = astrbInterval{37, 37}
		for suit := range p.belief[seat].length {
			p.belief[seat].length[suit] = astrbInterval{13, 13}
		}
	}
	s, err := astrbNewSampler(&p, 158)
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 128; n++ {
		h := s.sample()
		var seen [4]uint16
		for seat, hand := range h {
			count := 0
			for suit, mask := range hand {
				if seen[suit]&mask != 0 || p.public.void[seat][suit] && mask != 0 {
					t.Fatal("duplicate or show-out violated")
				}
				seen[suit] |= mask
				count += bits.OnesCount16(mask)
			}
			if count != 13 {
				t.Fatal("wrong capacity")
			}
		}
		for _, mask := range seen {
			if mask != almiranteFull {
				t.Fatal("missing cards")
			}
		}
	}
}
func TestBotAstrbSoftContractLikelihoodAndIntervals(t *testing.T) {
	p := astrbPosition{public: almirantePosition{con: BidCall(4, Hearts), decl: North}}
	p.public.won[0] = 9
	if got := p.likelihood(astrbState{}); got != 0.5 {
		t.Fatalf("one down likelihood %v", got)
	}
	p.public.won[0] = 10
	if got := p.likelihood(astrbState{}); got != 1 {
		t.Fatalf("make likelihood %v", got)
	}
	p.public.won[0] = 0
	if got := p.likelihood(astrbState{}); got <= 0 || got != 1.0/1024 {
		t.Fatalf("soft evidence rejected a deal: %v", got)
	}
	a, err := almiranteCalls(almiranteTokens("P 1NT P P"), North)
	if err != nil {
		t.Fatal(err)
	}
	b := astrbBeliefs(a, North)
	if b[North].hcp.hi != 11 || b[East].hcp != (astrbInterval{15, 17}) {
		t.Fatal("missing passed/NT ceilings")
	}
	for _, length := range b[East].length {
		if length != (astrbInterval{2, 5}) {
			t.Fatal("missing balanced suit intervals")
		}
	}
	a, _ = almiranteCalls(almiranteTokens("2C P 2D P"), North)
	if astrbBeliefs(a, North)[South].length[Diamonds].lo != 0 {
		t.Fatal("waiting diamonds treated as natural length")
	}
}

func astrbBrute(d astrbState, decl Player) int {
	var cards [13]Card
	n := d.legal(&cards)
	if n == 0 {
		return 0
	}
	best := 14
	if d.turn.SameSide(decl) {
		best = -1
	}
	for i := 0; i < n; i++ {
		next := d
		gain := next.play(cards[i], decl)
		v := gain + astrbBrute(next, decl)
		if d.turn.SameSide(decl) {
			best = max(best, v)
		} else {
			best = min(best, v)
		}
	}
	return best
}
func TestBotAstrbExactEndgameAndEquivalence(t *testing.T) {
	rng := astrbRNG(158)
	for fixture := 0; fixture < 40; fixture++ {
		d := astrbState{turn: Player(fixture % 4), trump: Suit(fixture % 5)}
		var used [4]uint16
		cardsPerHand := 3
		if fixture < 4 {
			cardsPerHand = 4
		}
		for seat := 0; seat < 4; seat++ {
			for j := 0; j < cardsPerHand; j++ {
				for {
					suit, rank := rng.n(4), rng.n(13)
					if used[suit]&(1<<rank) != 0 {
						continue
					}
					used[suit] |= 1 << rank
					d.hands[seat][suit] |= 1 << rank
					break
				}
			}
		}
		s := astrbSolver{decl: North}
		if got, want := s.solve(d, -1, 14), astrbBrute(d, North); got != want {
			t.Fatalf("solver %d/%d", got, want)
		}
		if got, want := s.solve(d, -1, 14), astrbBrute(d, North); got != want {
			t.Fatalf("TT %d/%d", got, want)
		}
	}
	// A single equivalence class returns without requiring a complete deal.
	v, l := almirantePlayFixture(1, 0, 1, "3NT", "KC QC JC", "", "", "")
	if got := almiranteDecision(t, &astrbBot{}, v, l); got != "JC" {
		t.Fatal(got)
	}
}

// Regression: the first Lab sweep lost 251 points/match to the oracle when
// penalty search doubled in a slot the shared system explains as takeout.
func TestBotAstrbPenaltySearchPreservesDoubleAgreement(t *testing.T) {
	v, l := almiranteBiddingFixture(t, "32.KJ9.KQ532.K42", "1C P 2S P 2NT P 3NT", VulNone)
	base, _, err := ChooseConventionCall(v, l)
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := (&astrbBot{}).DecideWithExplanation(v, l)
	if err != nil {
		t.Fatal(err)
	}
	if base != DoubleCall && m["bid"] == "X" && DescribeCall(v, DoubleCall).ConventionID != "penalty-double" {
		t.Fatal("penalty search violated mixed-partnership takeout agreement")
	}
}

func BenchmarkBotAstrbDecide(b *testing.B) {
	v, l := astrbTestLead()
	bot := &astrbBot{}
	times := make([]int64, 0, b.N)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		start := time.Now()
		if _, err := bot.Decide(v, l); err != nil {
			b.Fatal(err)
		}
		times = append(times, time.Since(start).Nanoseconds())
	}
	b.StopTimer()
	slices.Sort(times)
	if len(times) > 0 {
		b.ReportMetric(float64(times[(len(times)-1)*95/100])/1e6, "p95-ms")
	}
}
