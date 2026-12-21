package sueca

import (
	"math/rand"
	"testing"
)

func cloneASTRSTable(t *Table) *Table {
	c := *t
	for i := range c.Hands {
		c.Hands[i] = append([]Card(nil), t.Hands[i]...)
	}
	c.Current = append([]Play(nil), t.Current...)
	c.Tricks = append([]Trick(nil), t.Tricks...)
	return &c
}

func exhaustiveASTRS(t *Table) int32 {
	if t.HandResult() != nil {
		return astrsEquity[t.Risks[0]][t.Risks[1]][t.Dealer&1]
	}
	moves, _ := t.LegalMoves(t.Turn)
	best := -astrsWindow
	if t.Turn&1 != 0 {
		best = astrsWindow
	}
	for _, c := range moves {
		n := cloneASTRSTable(t)
		if err := n.Play(n.Turn, c); err != nil {
			panic(err)
		}
		v := exhaustiveASTRS(n)
		if t.Turn&1 == 0 && v > best || t.Turn&1 != 0 && v < best {
			best = v
		}
	}
	return best
}

// exhaustiveASTRSLimited uses only the engine and stops before an expensive
// candidate consumes the test budget; incomplete values are never compared.
func exhaustiveASTRSLimited(t *Table, nodes *int, limit int) (int32, bool) {
	if *nodes >= limit {
		return 0, false
	}
	*nodes++
	if t.HandResult() != nil {
		return astrsEquity[t.Risks[0]][t.Risks[1]][t.Dealer&1], true
	}
	moves, _ := t.LegalMoves(t.Turn)
	best := -astrsWindow
	if t.Turn&1 != 0 {
		best = astrsWindow
	}
	for _, c := range moves {
		n := cloneASTRSTable(t)
		if err := n.Play(n.Turn, c); err != nil {
			panic(err)
		}
		v, complete := exhaustiveASTRSLimited(n, nodes, limit)
		if !complete {
			return 0, false
		}
		if t.Turn&1 == 0 && v > best || t.Turn&1 != 0 && v < best {
			best = v
		}
	}
	return best, true
}

func TestASTRSCuratedDeepEndings(t *testing.T) {
	// Fixed, tractable independent engine trees, with three cards in the open
	// trick (which is included in R). The seed offset also chooses the dealer.
	for _, tc := range []struct {
		remaining int
		offset    int64
	}{{5, 0}, {6, 62}} {
		rng := rand.New(rand.NewSource(tc.offset + 900))
		table, _ := NewTable(int(tc.offset % 4))
		table.Risks = [2]int{2, 3}
		_ = table.StartHand(ShuffledDeck(rng))
		for len(table.Tricks) < 10-tc.remaining || len(table.Current) < 3 {
			moves, _ := table.LegalMoves(table.Turn)
			if err := table.Play(table.Turn, moves[rng.Intn(len(moves))]); err != nil {
				t.Fatal(err)
			}
		}
		nodes := 0
		want, complete := exhaustiveASTRSLimited(table, &nodes, 2000000)
		if !complete {
			t.Fatalf("R=%d independent tree exceeded budget", tc.remaining)
		}
		var work astrsWork
		work.limit = 1000000
		got, ok := solve(testASTRSState(table), -astrsWindow, astrsWindow, &work)
		if !ok || got != want {
			t.Fatalf("R=%d seed=%d got %d (%v), want %d", tc.remaining, tc.offset+900, got, ok, want)
		}
		t.Logf("R=%d seed=%d exhaustive nodes=%d solver nodes=%d", tc.remaining, tc.offset+900, nodes, work.nodes)
	}
}

func TestASTRSExactVsExhaustive(t *testing.T) {
	for seed := int64(0); seed < 8; seed++ {
		rng := rand.New(rand.NewSource(seed + 44))
		table, _ := NewTable(int(seed % 4))
		table.Risks = [2]int{int(seed % 4), int((seed + 2) % 4)}
		_ = table.StartHand(ShuffledDeck(rng))
		target := 7
		if seed == 0 {
			target = 6
		} // Also compare a complete four-trick ending.
		for len(table.Tricks) < target {
			moves, _ := table.LegalMoves(table.Turn)
			if err := table.Play(table.Turn, moves[rng.Intn(len(moves))]); err != nil {
				t.Fatal(err)
			}
		}
		for step := 0; step < 12 && table.HandResult() == nil; step++ {
			s := testASTRSState(table)
			want := exhaustiveASTRS(table)
			lo, hi := astrsBounds(&s)
			if want < lo || want > hi {
				t.Fatalf("unsafe score bounds [%d,%d] for %d", lo, hi, want)
			}
			var work astrsWork
			work.limit = 1000000
			got, ok := solve(s, -astrsWindow, astrsWindow, &work)
			if !ok || got != want {
				t.Fatalf("seed %d step %d got %d complete %v want %d nodes %d", seed, step, got, ok, want, work.nodes)
			}
			// A bound must not become an exact value on later wider searches.
			var bounded astrsWork
			bounded.limit = 1000000
			if v, complete := solve(s, want-1, want, &bounded); !complete || v < want {
				t.Fatalf("invalid lower bound %d", v)
			}
			bounded.nodes = 0
			if v, complete := solve(s, -astrsWindow, astrsWindow, &bounded); !complete || v != want {
				t.Fatalf("lower bound reused as exact: %d", v)
			}
			bounded = astrsWork{}
			bounded.limit = 1000000
			if v, complete := solve(s, want, want+1, &bounded); !complete || v > want {
				t.Fatalf("invalid upper bound %d", v)
			}
			bounded.nodes = 0
			if v, complete := solve(s, -astrsWindow, astrsWindow, &bounded); !complete || v != want {
				t.Fatalf("upper bound reused as exact: %d", v)
			}
			var collision astrsWork
			collision.limit = 1000000
			fake := s
			fake.turn = (fake.turn + 1) % 4
			collision.tt[astrsHash(&s)&4095] = astrsEntry{key: fake, kind: astrsExact, value: astrsWindow}
			if v, complete := solve(s, -astrsWindow, astrsWindow, &collision); !complete || v != want {
				t.Fatal("hash collision accepted")
			}
			var short astrsWork
			short.limit = 0
			if _, ok := solve(s, -astrsWindow, astrsWindow, &short); ok {
				t.Fatal("zero budget completed")
			}
			if work.nodes > 1 {
				short.limit = 1
				if _, ok := solve(s, -astrsWindow, astrsWindow, &short); ok {
					t.Fatal("exhausted search completed")
				}
				entry := short.tt[astrsHash(&s)&4095]
				if entry.kind != 0 && entry.key == s {
					t.Fatal("partial root stored in TT")
				}
			}
			moves, _ := table.LegalMoves(table.Turn)
			_ = table.Play(table.Turn, moves[rng.Intn(len(moves))])
		}
	}
}
