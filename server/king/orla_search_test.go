package king

import (
	"math/bits"
	"math/rand"
	"sort"
	"testing"
)

func stateFromTable(t *Table, opener ...int) orlaState {
	s := orlaState{leader: uint8(t.Leader), completed: uint8(len(t.Tricks)), kind: t.Contract, trump: 4, penalties: trickPenaltyMask(t.Contract)}
	if t.Trump != nil {
		s.trump = uint8(suitOrderIndex(*t.Trump))
	}
	for seat, hand := range t.Hands {
		for _, c := range hand {
			s.hands[seat] |= astraBit(c)
		}
	}
	for trick, tr := range t.Tricks {
		leader := -1
		if trick > 0 {
			leader = t.Tricks[trick-1].Winner
		} else if len(opener) > 0 {
			leader = opener[0]
		}
		for i, c := range tr.Plays {
			s.penalties &^= astraBit(c)
			s.played |= astraBit(c)
			if i > 0 && leader >= 0 && c.Suit != tr.Plays[0].Suit {
				s.voids[(leader+i)%4] |= 1 << suitOrderIndex(tr.Plays[0].Suit)
			}
		}
	}
	for i, c := range t.Plays {
		s.played |= astraBit(c)
		if i > 0 && c.Suit != t.Plays[0].Suit {
			s.voids[(t.Leader+i)%4] |= 1 << suitOrderIndex(t.Plays[0].Suit)
		}
		s.trick[s.length] = uint8(astraIndex(c))
		s.length++
	}
	for i, n := range t.Scores() {
		s.scores[i] = int16(n)
	}
	return s
}

func TestOrlaEngineParity(t *testing.T) {
	kinds := []Contract{NoTricks, NoHearts, NoQueens, NoKingsJacks, NoKingOfHearts, LastTwoTricks, FestaUp, FestaDown, FestaNoTrump}
	rng := rand.New(rand.NewSource(489))
	steps := 0
	for _, kind := range kinds {
		for game := 0; game < 35; game++ {
			perm := rng.Perm(52)
			table := &Table{Hands: make([][]Card, 4), Contract: kind, Leader: game % 4}
			if kind == FestaUp {
				suit := [...]Suit{Clubs, Diamonds, Hearts, Spades}[game%4]
				table.Trump = &suit
			}
			for i, index := range perm {
				table.Hands[i/13] = append(table.Hands[i/13], astraDeck[index])
			}
			s := stateFromTable(table, game%4)
			for !s.terminal() {
				seat := table.TurnSeat()
				legal, err := table.LegalMoves(seat)
				if err != nil {
					t.Fatal(err)
				}
				var mask uint64
				for _, c := range legal {
					mask |= astraBit(c)
				}
				if mask != s.legal() {
					t.Fatalf("%s legal mask mismatch", kind)
				}
				card := legal[rng.Intn(len(legal))]
				if err := table.playCard(seat, card); err != nil {
					t.Fatal(err)
				}
				s = s.after(uint8(astraIndex(card)))
				steps++
				want := stateFromTable(table, game%4)
				if s != want {
					t.Fatalf("%s step %d\ngot  %+v\nwant %+v", kind, steps, s, want)
				}
			}
		}
	}
	if steps < 10000 {
		t.Fatalf("only %d transitions", steps)
	}
}

func exhaustiveOrla(t *Table) (orlaOutcome, bool) {
	if len(t.Plays) == 0 && (len(t.Tricks) >= 13 || t.PenaltiesExhausted()) {
		var out orlaOutcome
		for i, score := range t.Scores() {
			out[i] = int16(score)
		}
		return out, true
	}
	seat := t.TurnSeat()
	legal, err := t.LegalMoves(seat)
	if err != nil || len(legal) == 0 {
		return orlaOutcome{}, false
	}
	sort.Slice(legal, func(i, j int) bool { return astraIndex(legal[i]) < astraIndex(legal[j]) })
	var best orlaOutcome
	for i, c := range legal {
		copyTable := *t
		copyTable.Hands = append([][]Card(nil), t.Hands...)
		copyTable.Plays = append([]Card(nil), t.Plays...)
		copyTable.Tricks = append([]Trick(nil), t.Tricks...)
		if copyTable.playCard(seat, c) != nil {
			return orlaOutcome{}, false
		}
		out, ok := exhaustiveOrla(&copyTable)
		if !ok {
			return orlaOutcome{}, false
		}
		if i == 0 || out[seat] > best[seat] {
			best = out
		}
	}
	return best, true
}

func TestOrlaExactMaxN(t *testing.T) {
	rng := rand.New(rand.NewSource(490))
	kinds := []Contract{NoTricks, NoHearts, NoQueens, NoKingsJacks, NoKingOfHearts, LastTwoTricks, FestaUp, FestaDown, FestaNoTrump}
	q := new(orlaSearch)
	for _, kind := range kinds {
		for n := 1; n <= 3; n++ {
			for sample := 0; sample < 12; sample++ {
				perm := rng.Perm(52)
				table := &Table{Hands: make([][]Card, 4), Contract: kind, Leader: sample % 4}
				if kind == FestaUp {
					trump := Hearts
					table.Trump = &trump
				}
				for seat := 0; seat < 4; seat++ {
					for j := 0; j < n; j++ {
						table.Hands[seat] = append(table.Hands[seat], astraDeck[perm[seat*n+j]])
					}
				}
				for i := 0; i < 13-n; i++ {
					table.Tricks = append(table.Tricks, Trick{Winner: i % 4})
				}
				want, ok := exhaustiveOrla(table)
				got, actual := q.solve(stateFromTable(table))
				if !ok || !actual || got != want {
					t.Fatalf("%s n=%d want=%v/%v got=%v/%v", kind, n, want, ok, got, actual)
				}
			}
		}
	}

	// These positions exercise real branches beyond the random three-card
	// oracle, including a still-unfinished final KH trick with R=6.
	cases := []struct {
		name, kind string
		cards      [4][]string
		plays      []string
		completed  int
		leader     int
	}{
		{"squeeze", string(NoTricks), [4][]string{
			{"AC", "KC", "2D", "2H"}, {"QC", "JC", "3D", "2S"},
			{"10C", "9C", "AD", "3H"}, {"8C", "7C", "KD", "3S"},
		}, nil, 9, 0},
		{"last-two", string(LastTwoTricks), [4][]string{
			{"2C", "6C", "2D", "6D", "2H"}, {"3C", "7C", "3D", "7D", "3H"},
			{"4C", "8C", "4D", "8D", "4H"}, {"5C", "9C", "5D", "9D", "5H"},
		}, nil, 8, 0},
		{"king-hearts-partial", string(NoKingOfHearts), [4][]string{
			{"2D", "3D", "4D", "5D", "6D"}, {"2H", "3H", "4H", "5H", "6H"},
			{"7D", "8D", "9D", "10D", "JD"}, {"AC", "7H", "8H", "9H", "10H", "JH"},
		}, []string{"2C", "KH", "QC"}, 7, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table := &Table{Hands: make([][]Card, 4), Contract: Contract(tc.kind), Leader: tc.leader}
			for seat, cards := range tc.cards {
				for _, token := range cards {
					card, err := ParseCard(token)
					if err != nil {
						t.Fatal(err)
					}
					table.Hands[seat] = append(table.Hands[seat], card)
				}
			}
			for _, token := range tc.plays {
				card, err := ParseCard(token)
				if err != nil {
					t.Fatal(err)
				}
				table.Plays = append(table.Plays, card)
			}
			for i := 0; i < tc.completed; i++ {
				table.Tricks = append(table.Tricks, Trick{Winner: i % 4})
			}
			state := stateFromTable(table)
			want, ok := exhaustiveOrla(table)
			if !ok {
				t.Fatal("engine oracle failed")
			}
			for _, off := range []bool{false, true} {
				search := &orlaSearch{cap: 96000, allowSix: true, disableTT: off}
				// A colliding slot from the current generation must not be used
				// unless its entire state key matches.
				wrong := state
				wrong.scores[0]++
				search.table[orlaHash(state)%uint64(len(search.table))] = orlaEntry{key: wrong, value: orlaOutcome{123, 123, 123, 123}, generation: 1}
				got, solved := search.solve(state)
				if !solved || got != want {
					t.Fatalf("TT disabled=%v got %v/%v want %v (%d expansions)", off, got, solved, want, search.expansions)
				}
			}
			if tc.name == "king-hearts-partial" {
				if got, solved := new(orlaSearch).solve(state); solved || got != (orlaOutcome{}) {
					t.Fatalf("R=6 without explicit opt-in: %v/%v", got, solved)
				}
			}
			if tc.name == "last-two" {
				search := &orlaSearch{cap: 1}
				if got, solved := search.solve(state); solved || got != (orlaOutcome{}) {
					t.Fatalf("capped tail leaked partial vector: %v/%v", got, solved)
				}
				search.cap = 96000
				if got, solved := search.solve(state); !solved || got != want {
					t.Fatalf("retry after cap: %v/%v want %v", got, solved, want)
				}
			}
		})
	}
}

func TestOrlaIncompleteKingTrick(t *testing.T) {
	table := &Table{Contract: NoKingOfHearts, Leader: 0, Hands: make([][]Card, 4), Plays: []Card{KingOfHearts}}
	for i := 0; i < 8; i++ {
		table.Tricks = append(table.Tricks, Trick{Winner: i % 4})
	}
	for seat := 0; seat < 4; seat++ {
		for i := 0; i < 4; i++ {
			table.Hands[seat] = append(table.Hands[seat], astraDeck[seat*4+i])
		}
	}
	s := stateFromTable(table)
	if s.terminal() || table.PenaltiesExhausted() {
		t.Fatal("unfinished king trick ended early")
	}
	want, ok := exhaustiveOrla(table)
	got, solved := new(orlaSearch).solve(s)
	if !ok || !solved || got != want {
		t.Fatalf("incomplete KH: got %v/%v want %v/%v", got, solved, want, ok)
	}
}

func TestOrlaCapAtomic(t *testing.T) {
	s := orlaState{kind: NoTricks, trump: 4, completed: 10}
	for i := 0; i < 12; i++ {
		s.hands[i/3] |= 1 << i
	}
	q := &orlaSearch{cap: 1}
	if score, ok := q.solve(s); ok || score != (orlaOutcome{}) {
		t.Fatalf("partial result: %v %v", score, ok)
	}
}

func BenchmarkOrlaStep(b *testing.B) {
	s := orlaState{kind: NoTricks, trump: 4, completed: 12, hands: [4]uint64{1, 2, 4, 8}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = s.after(uint8(bits.TrailingZeros64(s.legal())))
	}
}

func BenchmarkOrlaSolve(b *testing.B) {
	s := orlaState{kind: NoTricks, trump: 4, completed: 12, hands: [4]uint64{1, 2, 4, 8}}
	q := new(orlaSearch)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = q.solve(s)
	}
}
