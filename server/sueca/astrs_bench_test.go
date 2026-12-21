package sueca

import (
	"fmt"
	"math/rand"
	"testing"
)

func BenchmarkASTRSKernel(b *testing.B) {
	table, _ := NewTable(0)
	_ = table.StartHand(FullDeck())
	s := testASTRSState(table)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x := s
		x.play(0)
	}
}

func BenchmarkASTRSSolve(b *testing.B) {
	for remaining := 4; remaining <= 7; remaining++ {
		b.Run(fmt.Sprintf("R%d", remaining), func(b *testing.B) {
			var states [8]suecaState
			for seed := range states {
				rng := rand.New(rand.NewSource(int64(500 + seed)))
				table, _ := NewTable(seed % 4)
				_ = table.StartHand(ShuffledDeck(rng))
				for len(table.Tricks) < 10-remaining {
					moves, _ := table.LegalMoves(table.Turn)
					_ = table.Play(table.Turn, moves[rng.Intn(len(moves))])
				}
				states[seed] = testASTRSState(table)
			}
			var work astrsWork
			var complete, nodes uint64
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				work = astrsWork{}
				work.limit = 80000
				_, ok := solve(states[i%len(states)], -astrsWindow, astrsWindow, &work)
				if ok {
					complete++
				}
				nodes += work.nodes
			}
			b.ReportMetric(float64(complete)/float64(b.N), "complete/op")
			b.ReportMetric(float64(nodes)/float64(b.N), "nodes/op")
		})
	}
}

func BenchmarkASTRSBelief(b *testing.B) {
	table, _ := NewTable(0)
	_ = table.StartHand(FullDeck())
	view, _ := BotView(table, table.Turn, "playing")
	moves, _ := table.LegalMoves(table.Turn)
	menu := make([]any, 0, len(moves))
	for _, c := range moves {
		menu = append(menu, c.String())
	}
	o, err := parseASTRS(view, map[string]any{"play": menu})
	if err != nil {
		b.Fatal(err)
	}
	var belief astrsBelief
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := buildASTRSBelief(&o, &belief); err != nil {
			b.Fatal(err)
		}
		_ = belief.unrank(0)
	}
}
