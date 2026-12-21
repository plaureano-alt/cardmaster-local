package sueca

import "testing"

func BenchmarkASTRSDecision(b *testing.B) {
	b.Run("blockers", func(b *testing.B) { benchmarkASTRSDecision(b, astrsLowRuffTable(b)) })
	b.Run("long_trump", func(b *testing.B) {
		table, _ := NewTable(0)
		if err := table.StartHand(FullDeck()); err != nil {
			b.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			moves, _ := table.LegalMoves(table.Turn)
			if err := table.Play(table.Turn, moves[0]); err != nil {
				b.Fatal(err)
			}
		}
		benchmarkASTRSDecision(b, table)
	})
}

func benchmarkASTRSDecision(b *testing.B, table *Table) {
	view, err := BotView(table, table.Turn, "playing")
	if err != nil {
		b.Fatal(err)
	}
	cards, err := table.LegalMoves(table.Turn)
	if err != nil {
		b.Fatal(err)
	}
	menu := make([]any, len(cards))
	for i, c := range cards {
		menu[i] = c.String()
	}
	o, err := parseASTRS(view, map[string]any{"play": menu})
	if err != nil {
		b.Fatal(err)
	}
	var belief astrsBelief
	if err = buildASTRSBelief(&o, &belief); err != nil {
		b.Fatal(err)
	}
	var work astrsWork
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err = chooseASTRS(&o, &belief, &work, 211); err != nil {
			b.Fatal(err)
		}
	}
}
