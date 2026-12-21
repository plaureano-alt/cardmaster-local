// Package sueca implements the core server-side rules of Sueca (40-card deck).
// It is pure game logic: no transport, no protocol and no I/O.
package sueca

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
)

const (
	Seats         = 4
	CardsPerSeat  = 10
	TricksPerHand = 10
	DeckSize      = 40
	TargetRisks   = 4
)

type Suit string

const (
	Clubs    Suit = "C"
	Diamonds Suit = "D"
	Hearts   Suit = "H"
	Spades   Suit = "S"
)

var suitOrder = []Suit{Clubs, Diamonds, Hearts, Spades}

type Rank string

const (
	Two   Rank = "2"
	Three Rank = "3"
	Four  Rank = "4"
	Five  Rank = "5"
	Six   Rank = "6"
	Queen Rank = "Q"
	Jack  Rank = "J"
	King  Rank = "K"
	Seven Rank = "7"
	Ace   Rank = "A"
)

// Sueca rank strength from highest to lowest:
// A > 7 > K > J > Q > 6 > 5 > 4 > 3 > 2.
var rankStrength = map[Rank]int{
	Two: 1, Three: 2, Four: 3, Five: 4, Six: 5,
	Queen: 6, Jack: 7, King: 8, Seven: 9, Ace: 10,
}

// Sueca card points:
// A=11, 7=10, K=4, J=3, Q=2, others=0.
var rankPoints = map[Rank]int{
	Ace: 11, Seven: 10, King: 4, Jack: 3, Queen: 2,
}

var rankOrder = []Rank{Two, Three, Four, Five, Six, Queen, Jack, King, Seven, Ace}

type Card struct {
	Rank Rank
	Suit Suit
}

func (c Card) String() string { return string(c.Rank) + string(c.Suit) }

func ParseCard(token string) (Card, error) {
	text := strings.TrimSpace(strings.ToUpper(token))
	if len(text) < 2 {
		return Card{}, fmt.Errorf("invalid card %q", token)
	}
	suit := Suit(text[len(text)-1:])
	rank := Rank(text[:len(text)-1])
	if !isValidSuit(suit) || !isValidRank(rank) {
		return Card{}, fmt.Errorf("invalid card %q", token)
	}
	return Card{Rank: rank, Suit: suit}, nil
}

type Play struct {
	Seat int
	Card Card
}

type Trick struct {
	Lead   int
	Plays  []Play
	Winner int
}

type HandResult struct {
	// Dealer is the seat that dealt the hand this result closes.  settleHand
	// rotates Table.Dealer for the next hand, so a scoresheet row written after
	// the settle has to read the dealer from here (Gitea #150).
	Dealer     int
	TeamPoints [2]int
	TricksWon  [2]int
	RisksWon   [2]int
}

type Table struct {
	Dealer int
	Leader int
	Turn   int
	Trump  Suit
	// TrumpCard is the whole turned card, not just its suit.  Suecaria leaves
	// it face up next to the dealer until somebody plays it (Gitea #149), so
	// the table has to be able to say which card it was and whether it is gone.
	TrumpCard Card

	Hands [Seats][]Card

	Current []Play
	Tricks  []Trick

	Risks [2]int

	handResult *HandResult
	MatchOver  bool
	WinnerTeam int
}

func NewTable(dealer int) (*Table, error) {
	if dealer < 0 || dealer >= Seats {
		return nil, fmt.Errorf("dealer %d out of range", dealer)
	}
	return &Table{
		Dealer:     dealer,
		WinnerTeam: -1,
	}, nil
}

func FullDeck() []Card {
	deck := make([]Card, 0, DeckSize)
	for _, suit := range suitOrder {
		for _, rank := range rankOrder {
			deck = append(deck, Card{Rank: rank, Suit: suit})
		}
	}
	return deck
}

func ShuffledDeck(rng *rand.Rand) []Card {
	deck := FullDeck()
	rng.Shuffle(len(deck), func(i, j int) { deck[i], deck[j] = deck[j], deck[i] })
	return deck
}

const (
	PorCima  = "por_cima"
	PorBaixo = "por_baixo"
)

// StartHand preserves the default por baixo deal for existing callers.
func (t *Table) StartHand(deck []Card) error {
	return t.StartHandWithChoice(deck, PorBaixo)
}

// PacketSeat returns the seat receiving a ten-card packet. Both choices deal
// anticlockwise (Suecaria online): por baixo starts at the dealer's right and
// ends with the dealer (who turns deck[39]); por cima gives the dealer the
// first packet and then continues anticlockwise (deck[0] is turned).
func PacketSeat(dealer, packet int, choice string) int {
	if choice == PorCima {
		return (dealer - packet + Seats*2) % Seats
	}
	return (dealer - 1 - packet + Seats*2) % Seats
}

// StartHandWithChoice deals the packets in the dealer's chosen direction.
func (t *Table) StartHandWithChoice(deck []Card, choice string) error {
	if choice != PorCima && choice != PorBaixo {
		return fmt.Errorf("invalid trump choice %q", choice)
	}
	if t.MatchOver {
		return fmt.Errorf("match already over")
	}
	if len(deck) != DeckSize {
		return fmt.Errorf("deck size %d != %d", len(deck), DeckSize)
	}
	if err := validateDeck(deck); err != nil {
		return err
	}
	for i := 0; i < Seats; i++ {
		t.Hands[i] = t.Hands[i][:0]
	}
	t.Current = nil
	t.Tricks = t.Tricks[:0]
	t.handResult = nil

	for packet := 0; packet < Seats; packet++ {
		seat := PacketSeat(t.Dealer, packet, choice)
		start := packet * CardsPerSeat
		t.Hands[seat] = append(t.Hands[seat], deck[start:start+CardsPerSeat]...)
	}
	for i := 0; i < Seats; i++ {
		if len(t.Hands[i]) != CardsPerSeat {
			return fmt.Errorf("seat %d has %d cards", i, len(t.Hands[i]))
		}
	}
	t.TrumpCard = deck[DeckSize-1]
	if choice == PorCima {
		t.TrumpCard = deck[0]
	}
	t.Trump = t.TrumpCard.Suit
	t.Leader = rightOf(t.Dealer)
	t.Turn = t.Leader
	return nil
}

func (t *Table) LegalMoves(seat int) ([]Card, error) {
	if seat < 0 || seat >= Seats {
		return nil, fmt.Errorf("seat %d out of range", seat)
	}
	if t.handResult != nil {
		return nil, fmt.Errorf("hand already settled")
	}
	hand := t.Hands[seat]
	if len(hand) == 0 {
		return nil, fmt.Errorf("seat %d has no cards", seat)
	}
	if len(t.Current) == 0 {
		out := append([]Card(nil), hand...)
		return out, nil
	}
	led := t.Current[0].Card.Suit
	follow := make([]Card, 0, len(hand))
	for _, c := range hand {
		if c.Suit == led {
			follow = append(follow, c)
		}
	}
	if len(follow) > 0 {
		return follow, nil
	}
	return append([]Card(nil), hand...), nil
}

func (t *Table) Play(seat int, card Card) error {
	if t.handResult != nil {
		return fmt.Errorf("hand already settled")
	}
	if seat != t.Turn {
		return fmt.Errorf("not seat %d turn (expected %d)", seat, t.Turn)
	}
	hand := t.Hands[seat]
	if !containsCard(hand, card) {
		return fmt.Errorf("seat %d does not hold %s", seat, card.String())
	}
	legal, err := t.LegalMoves(seat)
	if err != nil {
		return err
	}
	if !containsCard(legal, card) {
		return fmt.Errorf("illegal play %s", card.String())
	}
	t.Hands[seat] = removeCard(hand, card)
	t.Current = append(t.Current, Play{Seat: seat, Card: card})
	if len(t.Current) < Seats {
		t.Turn = rightOf(t.Turn)
		return nil
	}

	winner := TrickWinner(t.Current, t.Trump)
	trick := Trick{
		Lead:   t.Leader,
		Plays:  append([]Play(nil), t.Current...),
		Winner: winner,
	}
	t.Tricks = append(t.Tricks, trick)
	t.Current = nil
	t.Leader = winner
	t.Turn = winner
	if len(t.Tricks) == TricksPerHand {
		return t.settleHand()
	}
	return nil
}

func TrickWinner(plays []Play, trump Suit) int {
	if len(plays) == 0 {
		return 0
	}
	led := plays[0].Card.Suit
	best := 0
	for i := 1; i < len(plays); i++ {
		if cardBeats(plays[i].Card, plays[best].Card, led, trump) {
			best = i
		}
	}
	return plays[best].Seat
}

func cardBeats(a, b Card, led, trump Suit) bool {
	return scalarCardBeats(a.Suit == trump, b.Suit == trump, a.Suit == b.Suit,
		a.Suit == led, b.Suit == led, rankStrength[a.Rank], rankStrength[b.Rank])
}

func scalarCardBeats(at, bt, same, al, bl bool, ar, br int) bool {
	if at != bt {
		return at
	}
	if same {
		return ar > br
	}
	return al && !bl
}

func CardPoints(card Card) int { return rankPoints[card.Rank] }

// SortHand returns a copy grouped by suit for display: trump first, then
// diamonds, clubs, hearts and spades, each in descending Sueca strength.
func SortHand(hand []Card, trump Suit) []Card {
	handSuitOrder := []Suit{Diamonds, Clubs, Hearts, Spades}
	out := slices.Clone(hand)
	slices.SortStableFunc(out, func(a, b Card) int {
		if at, bt := a.Suit == trump, b.Suit == trump; at != bt {
			if at {
				return -1
			}
			return 1
		}
		if sa, sb := slices.Index(handSuitOrder, a.Suit), slices.Index(handSuitOrder, b.Suit); sa != sb {
			return sa - sb
		}
		return rankStrength[b.Rank] - rankStrength[a.Rank]
	})
	return out
}

// TurnedCardPlayed reports whether the dealer's turned card (Table.TrumpCard)
// has already been played, in the trick in progress or in a finished one.  While
// it is false the card sits face up on the table for every seat to see (Gitea #149).
func (t *Table) TurnedCardPlayed() bool {
	if t.TrumpCard == (Card{}) {
		return true
	}
	for _, play := range t.Current {
		if play.Card == t.TrumpCard {
			return true
		}
	}
	for _, trick := range t.Tricks {
		for _, play := range trick.Plays {
			if play.Card == t.TrumpCard {
				return true
			}
		}
	}
	return false
}

func (t *Table) HandResult() *HandResult {
	if t.handResult == nil {
		return nil
	}
	copy := *t.handResult
	return &copy
}

func (t *Table) settleHand() error {
	if len(t.Tricks) != TricksPerHand {
		return fmt.Errorf("cannot settle with %d tricks", len(t.Tricks))
	}
	var result HandResult
	result.Dealer = t.Dealer
	for _, trick := range t.Tricks {
		team := teamOf(trick.Winner)
		result.TricksWon[team]++
		for _, play := range trick.Plays {
			result.TeamPoints[team] += CardPoints(play.Card)
		}
	}
	total := result.TeamPoints[0] + result.TeamPoints[1]
	if total != 120 {
		return fmt.Errorf("hand points %d != 120", total)
	}
	result.RisksWon = handRisks(result.TeamPoints, result.TricksWon)
	t.Risks[0] += result.RisksWon[0]
	t.Risks[1] += result.RisksWon[1]
	if t.Risks[0] >= TargetRisks || t.Risks[1] >= TargetRisks {
		t.MatchOver = true
		if t.Risks[0] > t.Risks[1] {
			t.WinnerTeam = 0
		} else if t.Risks[1] > t.Risks[0] {
			t.WinnerTeam = 1
		}
	}
	t.handResult = &result
	t.Dealer = rightOf(t.Dealer)
	return nil
}

// handRisks awards the validated, completed hand without changing match state.
func handRisks(pts, won [2]int) (risks [2]int) {
	switch {
	case pts[0] == pts[1]:
	case won[0] == TricksPerHand:
		risks[0] = 4
	case won[1] == TricksPerHand:
		risks[1] = 4
	case pts[0] > pts[1]:
		risks[0] = 1
		if pts[0] >= 91 {
			risks[0] = 2
		}
	default:
		risks[1] = 1
		if pts[1] >= 91 {
			risks[1] = 2
		}
	}
	return risks
}

func validateDeck(deck []Card) error {
	want := FullDeck()
	seen := make(map[string]bool, len(deck))
	for _, c := range deck {
		key := c.String()
		if seen[key] {
			return fmt.Errorf("duplicate card %s", key)
		}
		seen[key] = true
	}
	if len(seen) != DeckSize {
		return fmt.Errorf("unique cards %d != %d", len(seen), DeckSize)
	}
	for _, c := range want {
		if !seen[c.String()] {
			return fmt.Errorf("missing card %s", c.String())
		}
	}
	return nil
}

func teamOf(seat int) int {
	if seat%2 == 0 {
		return 0
	}
	return 1
}

func rightOf(seat int) int { return (seat + Seats - 1) % Seats }

func containsCard(cards []Card, card Card) bool { return slices.Contains(cards, card) }

func removeCard(cards []Card, card Card) []Card {
	out := make([]Card, 0, len(cards)-1)
	removed := false
	for _, c := range cards {
		if !removed && c == card {
			removed = true
			continue
		}
		out = append(out, c)
	}
	return out
}

func isValidSuit(s Suit) bool {
	switch s {
	case Clubs, Diamonds, Hearts, Spades:
		return true
	default:
		return false
	}
}

func isValidRank(r Rank) bool {
	_, ok := rankStrength[r]
	return ok
}
