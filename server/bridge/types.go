// Package bridge is the pure rules engine for contract bridge (WBF scoring
// laws, substantive subset): board, deal, auction and contract determination.
//
// The authority is docs/rules-bridge-v0.md (research: docs/research-bridge-rules.md).
// This package has no network or client code; the live glue is a later wave.
// Convention systems are deliberately out of scope: the auction takes explicit
// calls and enforces only the legality of the call order.
package bridge

import "fmt"

// Player is a seat at the table, numbered clockwise from North.
type Player uint8

// Seats in clockwise order: the player to the left of N is E.
const (
	North Player = iota
	East
	South
	West
)

// String returns the one-letter seat name.
func (p Player) String() string {
	if p > West {
		return fmt.Sprintf("Player(%d)", uint8(p))
	}
	return "NESW"[p : p+1]
}

// Next is the player to the left (clockwise).
func (p Player) Next() Player { return (p + 1) % 4 }

// Partner is the player sitting opposite.
func (p Player) Partner() Player { return (p + 2) % 4 }

// LeftHand is the player to p's left (the next to act); same as Next.
func (p Player) LeftHand() Player { return p.Next() }

// NS reports the partnership: true for N-S, false for E-W.
func (p Player) NS() bool { return p == North || p == South }

// SameSide reports whether p and q are partners (or the same player).
func (p Player) SameSide(q Player) bool { return p%2 == q%2 }

// Vul is the board vulnerability.
type Vul uint8

// Vulnerability values.
const (
	VulNone Vul = iota
	VulNS
	VulEW
	VulAll
)

// String returns "none", "ns", "ew" or "all".
func (v Vul) String() string {
	switch v {
	case VulNone:
		return "none"
	case VulNS:
		return "ns"
	case VulEW:
		return "ew"
	case VulAll:
		return "all"
	}
	return fmt.Sprintf("Vul(%d)", uint8(v))
}

// Vulnerable reports whether the given player's side is vulnerable.
func (v Vul) Vulnerable(p Player) bool {
	switch v {
	case VulAll:
		return true
	case VulNS:
		return p.NS()
	case VulEW:
		return !p.NS()
	}
	return false
}

// Suit is a denomination. Clubs..Spades are ordered by the auction ranking;
// NoTrump is the fifth denomination ("NT as trump").
type Suit uint8

// Denominations in auction order (lowest first).
const (
	Clubs Suit = iota
	Diamonds
	Hearts
	Spades
	NoTrump
)

// String returns "C", "D", "H", "S" or "NT".
func (s Suit) String() string {
	switch s {
	case Clubs:
		return "C"
	case Diamonds:
		return "D"
	case Hearts:
		return "H"
	case Spades:
		return "S"
	case NoTrump:
		return "NT"
	}
	return fmt.Sprintf("Suit(%d)", uint8(s))
}

// Rank is a card rank: 2..10 are numeric, Jack 11, Queen 12, King 13, Ace 14.
type Rank uint8

// Face ranks.
const (
	Two   Rank = 2
	Ten   Rank = 10
	Jack  Rank = 11
	Queen Rank = 12
	King  Rank = 13
	Ace   Rank = 14
)

// String returns "2".."9", "T", "J", "Q", "K", "A".
func (r Rank) String() string {
	switch {
	case r >= 2 && r <= 9:
		return string(rune('0' + r))
	case r == Ten:
		return "T"
	case r == Jack:
		return "J"
	case r == Queen:
		return "Q"
	case r == King:
		return "K"
	case r == Ace:
		return "A"
	}
	return fmt.Sprintf("Rank(%d)", uint8(r))
}

// Card is one of 52 cards encoded in a byte: suit*13 + (rank-2), i.e. 0 is
// the 2 of clubs and 51 is the ace of spades. Pinned by tests.
type Card uint8

// NewCard builds a card from a suit (Clubs..Spades) and rank (2..14).
func NewCard(s Suit, r Rank) Card { return Card(uint8(s)*13 + uint8(r) - 2) }

// Suit of the card.
func (c Card) Suit() Suit { return Suit(c / 13) }

// Rank of the card.
func (c Card) Rank() Rank { return Rank(c%13) + 2 }

// Valid reports whether c encodes one of the 52 cards.
func (c Card) Valid() bool { return c < 52 }

// String returns rank then suit, e.g. "AS", "TD", "2C".
func (c Card) String() string {
	if !c.Valid() {
		return fmt.Sprintf("Card(%d)", uint8(c))
	}
	return c.Rank().String() + c.Suit().String()
}
