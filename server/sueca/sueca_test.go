package sueca

import (
	"math/rand"
	"slices"
	"testing"
)

func TestFullDeckHas40UniqueCards(t *testing.T) {
	deck := FullDeck()
	if len(deck) != DeckSize {
		t.Fatalf("deck has %d cards, want %d", len(deck), DeckSize)
	}
	seen := map[string]bool{}
	for _, c := range deck {
		if seen[c.String()] {
			t.Fatalf("duplicate card %s", c.String())
		}
		seen[c.String()] = true
	}
	if len(seen) != DeckSize {
		t.Fatalf("unique cards %d, want %d", len(seen), DeckSize)
	}
}

func TestTrickWinnerMatrix(t *testing.T) {
	tests := []struct {
		name   string
		trump  Suit
		plays  []Play
		winner int
	}{
		{
			name:   "same suit higher rank wins",
			trump:  Hearts,
			plays:  []Play{{Seat: 0, Card: mustCard(t, "6C")}, {Seat: 1, Card: mustCard(t, "KC")}},
			winner: 1,
		},
		{
			name:   "jack beats queen in same suit",
			trump:  Hearts,
			plays:  []Play{{Seat: 0, Card: mustCard(t, "QC")}, {Seat: 1, Card: mustCard(t, "JC")}},
			winner: 1,
		},
		{
			name:   "trump beats non trump even low rank",
			trump:  Spades,
			plays:  []Play{{Seat: 0, Card: mustCard(t, "AC")}, {Seat: 1, Card: mustCard(t, "2S")}},
			winner: 1,
		},
		{
			name:   "higher trump beats lower trump",
			trump:  Diamonds,
			plays:  []Play{{Seat: 0, Card: mustCard(t, "2D")}, {Seat: 1, Card: mustCard(t, "7D")}},
			winner: 1,
		},
		{
			name:   "off suit non trump never beats led suit",
			trump:  Hearts,
			plays:  []Play{{Seat: 0, Card: mustCard(t, "4C")}, {Seat: 1, Card: mustCard(t, "AS")}},
			winner: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := TrickWinner(tc.plays, tc.trump)
			if got != tc.winner {
				t.Fatalf("winner=%d, want %d", got, tc.winner)
			}
		})
	}
}

func TestLegalMovesRequiresFollowSuit(t *testing.T) {
	table, _ := NewTable(0)
	table.Hands[0] = []Card{mustCard(t, "2C")}
	table.Hands[1] = []Card{mustCard(t, "3C"), mustCard(t, "AS")}
	table.Hands[2] = []Card{mustCard(t, "4C")}
	table.Hands[3] = []Card{mustCard(t, "5C")}
	table.Trump = Hearts
	table.Leader = 0
	table.Turn = 1
	table.Current = []Play{{Seat: 0, Card: mustCard(t, "2C")}}

	legal, err := table.LegalMoves(1)
	if err != nil {
		t.Fatalf("LegalMoves: %v", err)
	}
	if len(legal) != 1 || legal[0] != mustCard(t, "3C") {
		t.Fatalf("legal=%v, want [3C]", legal)
	}
}

func TestHandScoringTotals120AndRisks(t *testing.T) {
	table, _ := NewTable(0)
	table.Tricks = fullDeckTricksWithWinners([]int{0, 2, 1, 3, 0, 2, 1, 3, 0, 2})
	if err := table.settleHand(); err != nil {
		t.Fatalf("settleHand: %v", err)
	}
	result := table.HandResult()
	if result == nil {
		t.Fatalf("missing hand result")
	}
	total := result.TeamPoints[0] + result.TeamPoints[1]
	if total != 120 {
		t.Fatalf("points total %d, want 120", total)
	}
	if result.RisksWon[0]+result.RisksWon[1] == 0 {
		t.Fatalf("expected one team to score risks, got %v", result.RisksWon)
	}
}

func TestCapoteScoresFourRisksAndEndsMatch(t *testing.T) {
	table, _ := NewTable(0)
	table.Risks = [2]int{3, 0}
	table.Tricks = fullDeckTricksWithWinners([]int{0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	if err := table.settleHand(); err != nil {
		t.Fatalf("settleHand: %v", err)
	}
	if !table.MatchOver {
		t.Fatalf("expected match over")
	}
	if table.WinnerTeam != 0 {
		t.Fatalf("winner team %d, want 0", table.WinnerTeam)
	}
}

// TestSettleHandResultCarriesTheDealingDealer is the Gitea #150 regression: the
// engine rotates Table.Dealer for the next hand inside settleHand, so anything
// that reports the finished hand afterwards has to read the dealer out of the
// result, not out of the table.
func TestSettleHandResultCarriesTheDealingDealer(t *testing.T) {
	table, _ := NewTable(2)
	table.Tricks = fullDeckTricksWithWinners([]int{0, 2, 1, 3, 0, 2, 1, 3, 0, 2})
	if err := table.settleHand(); err != nil {
		t.Fatalf("settleHand: %v", err)
	}
	result := table.HandResult()
	if result == nil {
		t.Fatalf("missing hand result")
	}
	if result.Dealer != 2 {
		t.Fatalf("result dealer %d, want 2, the seat that dealt this hand", result.Dealer)
	}
	if table.Dealer != rightOf(2) {
		t.Fatalf("table dealer %d, want %d: the table still rotates for the next hand", table.Dealer, rightOf(2))
	}
}

// TestStartHandKeepsTheTurnedCard is the Gitea #149 engine half: Suecaria keeps
// the turned card face up on the table until it is played, so the engine has to
// remember the whole card, not just its suit.
func TestStartHandKeepsTheTurnedCard(t *testing.T) {
	table, _ := NewTable(1)
	deck := ShuffledDeck(rand.New(rand.NewSource(7)))
	if err := table.StartHand(deck); err != nil {
		t.Fatalf("StartHand: %v", err)
	}
	turned := table.Hands[table.Dealer][CardsPerSeat-1]
	if table.TrumpCard != turned {
		t.Fatalf("turned card %s, want the dealer's last dealt card %s", table.TrumpCard, turned)
	}
	if table.TrumpCard.Suit != table.Trump {
		t.Fatalf("turned card suit %s, trump %s: they must be the same card", table.TrumpCard.Suit, table.Trump)
	}
	if table.TurnedCardPlayed() {
		t.Fatal("the turned card has not been played yet")
	}
}

// TestTurnedCardPlayedFlagFlipsOnceTheCardIsPlayed is the other half of #149:
// once that card wins or loses a trick, the table no longer shows it.
func TestTurnedCardPlayedFlagFlipsOnceTheCardIsPlayed(t *testing.T) {
	table, _ := NewTable(1)
	deck := ShuffledDeck(rand.New(rand.NewSource(7)))
	if err := table.StartHand(deck); err != nil {
		t.Fatalf("StartHand: %v", err)
	}
	turned := table.TrumpCard
	for !table.TurnedCardPlayed() && len(table.Tricks) < TricksPerHand {
		seat := table.Turn
		legal, err := table.LegalMoves(seat)
		if err != nil {
			t.Fatalf("legal moves seat %d: %v", seat, err)
		}
		if len(legal) == 0 {
			t.Fatalf("seat %d has no legal play", seat)
		}
		card := legal[0]
		for _, c := range legal {
			if c == turned {
				card = turned
				break
			}
		}
		if err := table.Play(seat, card); err != nil {
			t.Fatalf("play seat %d %s: %v", seat, card, err)
		}
		if card == turned && !table.TurnedCardPlayed() {
			t.Fatalf("turned card %s was played but the flag stayed false", turned)
		}
	}
	if !table.TurnedCardPlayed() {
		t.Fatalf("turned card %s was never played in a full hand of random deals", turned)
	}
}

func TestStartHandDeterminesTrumpFromDealersLastCard(t *testing.T) {
	table, _ := NewTable(1)
	deck := ShuffledDeck(rand.New(rand.NewSource(7)))
	if err := table.StartHand(deck); err != nil {
		t.Fatalf("StartHand: %v", err)
	}
	turned := table.Hands[table.Dealer][CardsPerSeat-1]
	if table.Trump != turned.Suit {
		t.Fatalf("trump %s, want %s", table.Trump, turned.Suit)
	}
	if table.Leader != rightOf(table.Dealer) {
		t.Fatalf("leader %d, want %d", table.Leader, rightOf(table.Dealer))
	}
}

func mustCard(t *testing.T, token string) Card {
	t.Helper()
	card, err := ParseCard(token)
	if err != nil {
		t.Fatalf("ParseCard(%q): %v", token, err)
	}
	return card
}

func fullDeckTricksWithWinners(winners []int) []Trick {
	deck := FullDeck()
	out := make([]Trick, 0, TricksPerHand)
	for i := 0; i < TricksPerHand; i++ {
		base := i * Seats
		out = append(out, Trick{
			Lead: 0,
			Plays: []Play{
				{Seat: 0, Card: deck[base]},
				{Seat: 1, Card: deck[base+1]},
				{Seat: 2, Card: deck[base+2]},
				{Seat: 3, Card: deck[base+3]},
			},
			Winner: winners[i],
		})
	}
	return out
}

func TestSortHandSparseGroupsAndAbsentTrump(t *testing.T) {
	hand := []Card{
		mustCard(t, "AS"), mustCard(t, "2D"), mustCard(t, "7C"),
		mustCard(t, "KC"), mustCard(t, "JD"), mustCard(t, "7D"),
		mustCard(t, "AC"), mustCard(t, "AD"), mustCard(t, "QC"),
	}
	original := slices.Clone(hand)
	for _, tc := range []struct {
		name  string
		trump Suit
		want  []string
	}{
		{"no trump", "", []string{"AD", "7D", "JD", "2D", "AC", "7C", "KC", "QC", "AS"}},
		{"absent hearts trump", Hearts, []string{"AD", "7D", "JD", "2D", "AC", "7C", "KC", "QC", "AS"}},
		{"clubs trump", Clubs, []string{"AC", "7C", "KC", "QC", "AD", "7D", "JD", "2D", "AS"}},
		{"spades trump", Spades, []string{"AS", "AD", "7D", "JD", "2D", "AC", "7C", "KC", "QC"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var want []Card
			for _, token := range tc.want {
				want = append(want, mustCard(t, token))
			}
			got := SortHand(hand, tc.trump)
			if !slices.Equal(got, want) {
				t.Errorf("SortHand(%q) = %v, want %v", tc.trump, got, want)
			}
			got[0] = Card{}
			if !slices.Equal(hand, original) {
				t.Fatal("SortHand returned a slice sharing the input")
			}
		})
	}
}

func TestSortHandTrumpFirstThenSuitAndStrength(t *testing.T) {
	suits := []Suit{Diamonds, Clubs, Hearts, Spades}
	ranks := []Rank{Ace, Seven, King, Jack, Queen, Six, Five, Four, Three, Two}
	var hand []Card
	for i := len(suits) - 1; i >= 0; i-- {
		for j := len(ranks) - 1; j >= 0; j-- {
			hand = append(hand, Card{Rank: ranks[j], Suit: suits[i]})
		}
	}
	original := slices.Clone(hand)
	for _, trump := range []Suit{"", Diamonds, Clubs, Hearts, Spades} {
		var groups []Suit
		if trump != "" {
			groups = append(groups, trump)
		}
		for _, suit := range suits {
			if suit != trump {
				groups = append(groups, suit)
			}
		}
		var want []Card
		for _, suit := range groups {
			for _, rank := range ranks {
				want = append(want, Card{Rank: rank, Suit: suit})
			}
		}
		if got := SortHand(hand, trump); !slices.Equal(got, want) {
			t.Errorf("SortHand(trump %q) = %v, want %v", trump, got, want)
		}
	}
	if !slices.Equal(hand, original) {
		t.Fatal("SortHand mutated its input")
	}
}
