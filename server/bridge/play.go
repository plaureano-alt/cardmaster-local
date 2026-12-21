package bridge

import (
	"fmt"
	"strings"
)

// ErrorIllegalPlay is returned by Round.Play for an illegal card. Legal is the
// full set of cards the player to move could have played, for the UI.
type ErrorIllegalPlay struct {
	Player Player
	Card   Card
	Reason string
	Legal  []Card
}

// Error implements error.
func (e *ErrorIllegalPlay) Error() string {
	parts := make([]string, len(e.Legal))
	for i, c := range e.Legal {
		parts[i] = c.String()
	}
	return fmt.Sprintf("bridge: illegal play %s by %s: %s (legal: %s)",
		e.Card, e.Player, e.Reason, strings.Join(parts, " "))
}

// DummyReveal is the dummy hand exposed to the table once the opening lead has
// been made (rules-bridge-v0 §5). Hand is the dummy's remaining cards, sorted
// by suit then rank; it shrinks as dummy plays, so read it fresh each time.
type DummyReveal struct {
	Dummy Player
	Hand  []Card
}

// Trick is one trick: who led, the cards in play order, and (once four cards
// are down) the winner.
type Trick struct {
	Leader Player
	Cards  []Card
	Winner Player // valid only when len(Cards) == 4
}

// Round is the play of one board after the auction: the opening lead, the
// thirteen tricks and the declarer-side trick count. Create with NewRound.
type Round struct {
	// Number and Assignments describe a movement round returned by Movement.
	Number      int          `json:"number,omitempty"`
	Assignments []Assignment `json:"assignments,omitempty"`
	board       Board
	contract    Contract
	hands       [4][]Card
	done        []Trick // completed tricks
	cur         Trick   // trick in progress
	won         [2]int  // tricks won by side: 0 = N-S, 1 = E-W
	claimed     bool    // the board ended on an accepted claim (SettleClaim)
}

// NewRound starts the play of board under contract. The opening leader is the
// defender to the left of declarer.
func NewRound(b Board, c Contract) *Round {
	r := &Round{board: b, contract: c}
	for p := 0; p < 4; p++ {
		r.hands[p] = append([]Card(nil), b.Hands[p][:]...)
	}
	r.cur = Trick{Leader: c.Declarer.LeftHand()}
	return r
}

// Contract is the contract being played.
func (r *Round) Contract() Contract { return r.contract }

// Finished reports whether all 13 tricks have been played or the board was
// settled by an accepted claim.
func (r *Round) Finished() bool { return r.claimed || len(r.done) == 13 }

// Turn is the seat to play next (meaningless once Finished).
func (r *Round) Turn() Player {
	return Player((int(r.cur.Leader) + len(r.cur.Cards)) % 4)
}

// Controller is the player who chooses the card for Turn: declarer plays
// dummy's cards too.
func (r *Round) Controller() Player {
	if t := r.Turn(); t == r.contract.Dummy {
		return r.contract.Declarer
	}
	return r.Turn()
}

// Hand returns a copy of the seat's remaining cards, sorted ascending.
func (r *Round) Hand(p Player) []Card { return append([]Card(nil), r.hands[p]...) }

// CompletedTricks returns a copy of the finished tricks (oldest first, in order).
func (r *Round) CompletedTricks() []Trick {
	out := make([]Trick, len(r.done))
	for i, t := range r.done {
		out[i] = Trick{Leader: t.Leader, Cards: append([]Card(nil), t.Cards...), Winner: t.Winner}
	}
	return out
}

// CurrentTrick returns a copy of the trick in progress (empty between tricks).
func (r *Round) CurrentTrick() Trick {
	return Trick{Leader: r.cur.Leader, Cards: append([]Card(nil), r.cur.Cards...)}
}

// DummyReveal returns the exposed dummy. ok is false until the opening lead
// has been played.
func (r *Round) DummyReveal() (DummyReveal, bool) {
	if len(r.done) == 0 && len(r.cur.Cards) == 0 {
		return DummyReveal{}, false
	}
	d := r.contract.Dummy
	return DummyReveal{Dummy: d, Hand: r.Hand(d)}, true
}

// Legal lists the cards the player to move may play: the led suit if held,
// otherwise the whole hand. Empty once Finished.
func (r *Round) Legal() []Card {
	if r.Finished() {
		return nil
	}
	hand := r.hands[r.Turn()]
	if len(r.cur.Cards) > 0 {
		led := r.cur.Cards[0].Suit()
		var follow []Card
		for _, c := range hand {
			if c.Suit() == led {
				follow = append(follow, c)
			}
		}
		if len(follow) > 0 {
			return follow
		}
	}
	return append([]Card(nil), hand...)
}

// Play plays card c from the hand of the player to move (for dummy, declarer's
// choice), or returns *ErrorIllegalPlay listing the legal cards.
func (r *Round) Play(c Card) error {
	who := r.Turn()
	fail := func(reason string) error {
		return &ErrorIllegalPlay{Player: who, Card: c, Reason: reason, Legal: r.Legal()}
	}
	if r.Finished() {
		return fail("all 13 tricks have been played")
	}
	idx := -1
	for i, h := range r.hands[who] {
		if h == c {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fail("card is not in the hand of the player to move")
	}
	if len(r.cur.Cards) > 0 {
		led := r.cur.Cards[0].Suit()
		if c.Suit() != led {
			for _, h := range r.hands[who] {
				if h.Suit() == led {
					return fail("must follow suit")
				}
			}
		}
	}
	r.hands[who] = append(r.hands[who][:idx:idx], r.hands[who][idx+1:]...)
	r.cur.Cards = append(r.cur.Cards, c)
	if len(r.cur.Cards) == 4 {
		r.cur.Winner = r.trickWinner(r.cur)
		if r.cur.Winner.NS() {
			r.won[0]++
		} else {
			r.won[1]++
		}
		r.done = append(r.done, r.cur)
		r.cur = Trick{Leader: r.cur.Winner}
	}
	return nil
}

// trickWinner: highest trump if any trump was played, else highest led suit.
func (r *Round) trickWinner(t Trick) Player {
	led := t.Cards[0].Suit()
	best := 0
	for i := 1; i < 4; i++ {
		if beats(t.Cards[i], t.Cards[best], led, r.contract.Suit) {
			best = i
		}
	}
	return Player((int(t.Leader) + best) % 4)
}

// beats reports whether card c beats the current best card in a trick led in
// suit led, with trump as the trump suit (NoTrump: none).
func beats(c, best Card, led, trump Suit) bool {
	switch {
	case c.Suit() == best.Suit():
		return c.Rank() > best.Rank()
	case trump != NoTrump && c.Suit() == trump:
		return true
	}
	return false
}

// TricksWon returns the tricks won so far by the side of player p.
func (r *Round) TricksWon(p Player) int {
	if p.NS() {
		return r.won[0]
	}
	return r.won[1]
}

// Tricks is the number of tricks won by the declaring side so far; after the
// 13th trick it is the final count to feed Score.
func (r *Round) Tricks() int { return r.TricksWon(r.contract.Declarer) }

// Result scores the finished round. ok is false until all 13 tricks are played.
func (r *Round) Result() (Breakdown, bool) {
	if !r.Finished() {
		return Breakdown{}, false
	}
	return Score(r.board, r.contract, r.contract.Doubled, r.board.Vul, r.Tricks()), true
}
