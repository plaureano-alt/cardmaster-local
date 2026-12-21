package sueca

import (
	"math/bits"
	"math/rand"
	"testing"
)

func testASTRSState(t *Table) suecaState {
	s := suecaState{dealer: uint8(t.Dealer), turn: uint8(t.Turn), lead: uint8(t.Leader), turned: 40, risks: [2]uint8{uint8(t.Risks[0]), uint8(t.Risks[1])}}
	for i, suit := range suitOrder {
		if suit == t.Trump {
			s.trump = uint8(i)
		}
	}
	for seat, hand := range t.Hands {
		for _, c := range hand {
			id, _ := astrsCard(c.String())
			s.hand[seat] |= uint64(1) << id
		}
	}
	if !t.TurnedCardPlayed() {
		s.turned, _ = astrsCard(t.TrumpCard.String())
	}
	for _, tr := range t.Tricks {
		s.won[tr.Winner&1]++
		for _, p := range tr.Plays {
			id, _ := astrsCard(p.Card.String())
			s.played |= uint64(1) << id
			s.pts[tr.Winner&1] += uint8(CardPoints(p.Card))
		}
	}
	for i, p := range t.Current {
		id, _ := astrsCard(p.Card.String())
		s.played |= uint64(1) << id
		s.table[i] = id
		s.pot += uint8(CardPoints(p.Card))
	}
	s.n = uint8(len(t.Current))
	if s.n > 0 {
		w := TrickWinner(t.Current, t.Trump)
		for i, p := range t.Current {
			if p.Seat == w {
				s.best = uint8(i)
			}
		}
	}
	return s
}

func TestASTRSKernelVsTable(t *testing.T) {
	for seed := int64(0); seed < 32; seed++ {
		rng := rand.New(rand.NewSource(seed))
		table, _ := NewTable(int(seed % 4))
		table.Risks = [2]int{int(seed % 4), int((seed / 4) % 4)}
		_ = table.StartHandWithChoice(ShuffledDeck(rng), []string{PorBaixo, PorCima}[seed%2])
		s := testASTRSState(table)
		for table.HandResult() == nil {
			moves, _ := table.LegalMoves(table.Turn)
			var want uint64
			for _, c := range moves {
				id, _ := astrsCard(c.String())
				want |= uint64(1) << id
			}
			led := uint8(4)
			if s.n > 0 {
				led = s.table[0] / 10
			}
			if got := legalMask(s.hand[s.turn], led); got != want {
				t.Fatalf("seed %d legal mask", seed)
			}
			// Check every legal successor, not just the randomly chosen path.
			for _, card := range moves {
				id, _ := astrsCard(card.String())
				next := s
				next.play(id)
				engine := cloneASTRSTable(table)
				if err := engine.Play(engine.Turn, card); err != nil {
					t.Fatal(err)
				}
				if result := engine.HandResult(); result != nil {
					if [2]int{int(next.pts[0]), int(next.pts[1])} != result.TeamPoints ||
						[2]int{int(next.won[0]), int(next.won[1])} != result.TricksWon ||
						handRisks(result.TeamPoints, result.TricksWon) != result.RisksWon {
						t.Fatalf("seed %d card %s: settlement differs", seed, card.String())
					}
				} else {
					wantState := testASTRSState(engine)
					wantState.void = next.void
					if next != wantState {
						t.Fatalf("seed %d card %s: successor differs", seed, card.String())
					}
				}
			}
			c := moves[rng.Intn(len(moves))]
			id, _ := astrsCard(c.String())
			s.play(id)
			if err := table.Play(table.Turn, c); err != nil {
				t.Fatal(err)
			}
			if table.HandResult() == nil {
				wantState := testASTRSState(table)
				wantState.void = s.void
				if s != wantState {
					t.Fatalf("seed %d state differs: got %+v want %+v", seed, s, wantState)
				}
			} else {
				r := table.HandResult()
				if [2]int{int(s.pts[0]), int(s.pts[1])} != r.TeamPoints || [2]int{int(s.won[0]), int(s.won[1])} != r.TricksWon || handRisks(r.TeamPoints, r.TricksWon) != r.RisksWon {
					t.Fatal("settlement differs")
				}
			}
		}
	}
}

func TestASTRSRiskAndEquityEdges(t *testing.T) {
	for _, tc := range []struct{ pts, won, risks [2]int }{
		{[2]int{60, 60}, [2]int{5, 5}, [2]int{0, 0}}, {[2]int{61, 59}, [2]int{5, 5}, [2]int{1, 0}}, {[2]int{90, 30}, [2]int{9, 1}, [2]int{1, 0}}, {[2]int{91, 29}, [2]int{9, 1}, [2]int{2, 0}}, {[2]int{120, 0}, [2]int{9, 1}, [2]int{2, 0}}, {[2]int{120, 0}, [2]int{10, 0}, [2]int{4, 0}},
	} {
		if got := handRisks(tc.pts, tc.won); got != tc.risks {
			t.Fatalf("%v: %v", tc, got)
		}
		mirror := handRisks([2]int{tc.pts[1], tc.pts[0]}, [2]int{tc.won[1], tc.won[0]})
		if mirror != [2]int{tc.risks[1], tc.risks[0]} {
			t.Fatal("mirror")
		}
	}
	for a := 0; a < 8; a++ {
		for b := 0; b < 8; b++ {
			for d := 0; d < 2; d++ {
				if astrsEquity[a][b][d] != -astrsEquity[b][a][1-d] {
					t.Fatalf("equity asymmetry %d %d", a, b)
				}
			}
		}
	}
	if astrsEquity[7][3][0] <= astrsEquity[4][3][0] || astrsEquity[4][3][0] <= astrsEquity[3][3][0] {
		t.Fatal("overshoot ordering")
	}
	for a := 0; a < 4; a++ {
		for b := 0; b < 4; b++ {
			for d := 0; d < 2; d++ {
				if astrsEquity[a+1][b][d] <= astrsEquity[a][b][d] || astrsEquity[a][b+1][d] >= astrsEquity[a][b][d] {
					t.Fatalf("non-monotone equity at %d-%d dealer parity %d", a, b, d)
				}
			}
		}
	}
}

// Settlement only consumes the closed trick record. These complete-deck
// records deliberately hit thresholds that random legal games seldom reach.
func TestASTRSSettlementThresholdsVsTable(t *testing.T) {
	deck := FullDeck()
	for _, tc := range []struct{ points, tricks, award int }{
		{60, 5, 0}, {61, 5, 1}, {90, 9, 1}, {91, 9, 2}, {120, 9, 2}, {120, 10, 4},
	} {
		// Find cards for the losing team's tricks, including a zero-point
		// trick for the 120-point non-capote case.
		type subset struct {
			mask uint64
			ok   bool
		}
		var dp [41][121]subset
		dp[0][0].ok = true
		for id, card := range deck {
			points := CardPoints(card)
			for n := id + 1; n > 0; n-- {
				for p := 120; p >= points; p-- {
					if !dp[n][p].ok && dp[n-1][p-points].ok {
						dp[n][p] = subset{dp[n-1][p-points].mask | uint64(1)<<id, true}
					}
				}
			}
		}
		losingCards := 4 * (10 - tc.tricks)
		chosen := dp[losingCards][120-tc.points]
		if !chosen.ok {
			t.Fatalf("no threshold fixture: %+v", tc)
		}
		for winnerTeam := 0; winnerTeam < 2; winnerTeam++ {
			for dealer := 0; dealer < 4; dealer++ {
				table, _ := NewTable(dealer)
				table.Risks = [2]int{3, 3}
				var cards [2][]Card
				for id, card := range deck {
					team := winnerTeam
					if chosen.mask&(uint64(1)<<id) != 0 {
						team = 1 - winnerTeam
					}
					cards[team] = append(cards[team], card)
				}
				for team := 0; team < 2; team++ {
					for i := 0; i < len(cards[team]); i += 4 {
						trick := Trick{Lead: team, Winner: team}
						for j, card := range cards[team][i : i+4] {
							trick.Plays = append(trick.Plays, Play{Seat: (team - j + 4) % 4, Card: card})
						}
						table.Tricks = append(table.Tricks, trick)
					}
				}
				if err := table.settleHand(); err != nil {
					t.Fatal(err)
				}
				r := table.HandResult()
				if r.TeamPoints[winnerTeam] != tc.points || r.TricksWon[winnerTeam] != tc.tricks || r.RisksWon[winnerTeam] != tc.award || r.RisksWon[1-winnerTeam] != 0 {
					t.Fatalf("fixture %+v team=%d result=%+v", tc, winnerTeam, r)
				}
				if table.Risks[winnerTeam] != 3+tc.award || table.MatchOver != (tc.award != 0) || table.Dealer != rightOf(dealer) {
					t.Fatalf("incorrect match settlement: %+v", table)
				}
			}
		}
	}
}

func TestASTRSRankBlocksAndBounds(t *testing.T) {
	s := suecaState{turned: 40}
	s.hand[0] = 1<<2 | 1<<4
	if !astrsEquivalent(&s, 2, 4) {
		t.Fatal("expected block")
	}
	s.table[0] = 3
	s.n = 1
	if astrsEquivalent(&s, 2, 4) {
		t.Fatal("table rank merged")
	}
	s.n = 0
	s.turned = 2
	if astrsEquivalent(&s, 2, 4) {
		t.Fatal("turned merged")
	}
	lo, hi := astrsBounds(&s)
	if lo > hi {
		t.Fatal("invalid bounds")
	}
}

func TestASTRSKernelAllocs(t *testing.T) {
	table, _ := NewTable(0)
	_ = table.StartHand(FullDeck())
	s := testASTRSState(table)
	view, _ := BotView(table, table.Turn, "playing")
	o, err := parseASTRS(view, astrsTestLegal(t, table))
	if err != nil {
		t.Fatal(err)
	}
	for len(table.Tricks) < 8 {
		moves, _ := table.LegalMoves(table.Turn)
		if err := table.Play(table.Turn, moves[0]); err != nil {
			t.Fatal(err)
		}
	}
	late := testASTRSState(table)
	var b astrsBelief
	var w astrsWork
	allocs := testing.AllocsPerRun(10, func() {
		x := s
		id := uint8(bits.TrailingZeros64(legalMask(x.hand[x.turn], 4)))
		x.play(id)
		if err := buildASTRSBelief(&o, &b); err != nil {
			panic(err)
		}
		_ = b.unrank(0)
		w = astrsWork{}
		w.limit = 100000
		if _, complete := solve(late, -astrsWindow, astrsWindow, &w); !complete {
			panic("incomplete")
		}
	})
	if allocs != 0 {
		t.Fatalf("allocations: %v", allocs)
	}
}
