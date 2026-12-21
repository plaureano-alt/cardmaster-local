package bridge

import (
	"fmt"
	"strings"
)

// CallKind is the type of a call in the auction.
type CallKind uint8

// Call kinds.
const (
	CallPass CallKind = iota
	CallBid
	CallDouble
	CallRedouble
)

// Call is one call: Pass, Bid (Level 1..7 + Suit), Double or Redouble.
// Level and Suit are zero for non-bids.
type Call struct {
	Kind  CallKind
	Level int
	Suit  Suit
}

// Pass, Double and Redouble are the non-bid calls.
var (
	PassCall     = Call{Kind: CallPass}
	DoubleCall   = Call{Kind: CallDouble}
	RedoubleCall = Call{Kind: CallRedouble}
)

// BidCall builds a bid call.
func BidCall(level int, suit Suit) Call { return Call{Kind: CallBid, Level: level, Suit: suit} }

// String returns "P", "X", "XX" or e.g. "3NT", "1C".
func (c Call) String() string {
	switch c.Kind {
	case CallPass:
		return "P"
	case CallDouble:
		return "X"
	case CallRedouble:
		return "XX"
	case CallBid:
		return fmt.Sprintf("%d%s", c.Level, c.Suit)
	}
	return "?"
}

// outranks reports whether bid a is strictly higher than bid b.
func (a Call) outranks(b Call) bool {
	return a.Level > b.Level || (a.Level == b.Level && a.Suit > b.Suit)
}

// ErrorInvalidBid is returned for an illegal call. Legal is the full set of
// calls the player to move could have made, for the UI.
type ErrorInvalidBid struct {
	Player Player
	Call   Call
	Reason string
	Legal  []Call
}

// Error implements error.
func (e *ErrorInvalidBid) Error() string {
	parts := make([]string, len(e.Legal))
	for i, c := range e.Legal {
		parts[i] = c.String()
	}
	return fmt.Sprintf("bridge: invalid call %s by %s: %s (legal: %s)",
		e.Call, e.Player, e.Reason, strings.Join(parts, " "))
}

// Doubled is the double state of a contract.
type Doubled uint8

// Double states.
const (
	Undoubled Doubled = iota
	DoubledX
	RedoubledXX
)

// Contract is the result of a closed, non-passed-out auction.
type Contract struct {
	Level    int
	Suit     Suit
	Doubled  Doubled
	Declarer Player
	Dummy    Player
}

// String returns e.g. "4H by N", "3NTX by E".
func (c Contract) String() string {
	d := ""
	switch c.Doubled {
	case DoubledX:
		d = "X"
	case RedoubledXX:
		d = "XX"
	}
	return fmt.Sprintf("%d%s%s by %s", c.Level, c.Suit, d, c.Declarer)
}

// Auction is the bidding state machine. Create with NewAuction; the calls are
// made in turn by the player returned by Turn.
type Auction struct {
	dealer Player
	calls  []Call
}

// NewAuction starts an auction opened by dealer.
func NewAuction(dealer Player) *Auction { return &Auction{dealer: dealer} }

// Dealer is the player who made (or will make) the first call.
func (a *Auction) Dealer() Player { return a.dealer }

// Calls returns a copy of the calls made so far (oldest first, in order).
func (a *Auction) Calls() []Call { return append([]Call(nil), a.calls...) }

// Turn is the player to call next (meaningless once Closed).
func (a *Auction) Turn() Player { return Player((int(a.dealer) + len(a.calls)) % 4) }

// playerAt is the player who made call i.
func (a *Auction) playerAt(i int) Player { return Player((int(a.dealer) + i) % 4) }

// lastBid returns the index of the last Bid call, or -1.
func (a *Auction) lastBid() int {
	for i := len(a.calls) - 1; i >= 0; i-- {
		if a.calls[i].Kind == CallBid {
			return i
		}
	}
	return -1
}

// lastNonPass returns the index of the last non-pass call, or -1.
func (a *Auction) lastNonPass() int {
	for i := len(a.calls) - 1; i >= 0; i-- {
		if a.calls[i].Kind != CallPass {
			return i
		}
	}
	return -1
}

// Closed reports whether the auction is over: three passes after a bid, or
// four passes with no bid (pass-out).
func (a *Auction) Closed() bool {
	n := len(a.calls)
	if n < 4 {
		return false
	}
	if a.lastBid() < 0 {
		return n == 4 // four opening passes; non-pass calls would imply a bid
	}
	return a.calls[n-1].Kind == CallPass && a.calls[n-2].Kind == CallPass && a.calls[n-3].Kind == CallPass
}

// PassedOut reports a closed auction with no bid.
func (a *Auction) PassedOut() bool { return a.Closed() && a.lastBid() < 0 }

// canDouble / canRedouble apply the Law 19/23 conditions for the player to move.
func (a *Auction) canDouble() bool {
	i := a.lastNonPass()
	return i >= 0 && a.calls[i].Kind == CallBid && !a.playerAt(i).SameSide(a.Turn())
}

func (a *Auction) canRedouble() bool {
	i := a.lastNonPass()
	return i >= 0 && a.calls[i].Kind == CallDouble && !a.playerAt(i).SameSide(a.Turn())
}

// LegalCalls lists every legal call for the player to move, in order: Pass,
// Double, Redouble, then bids ascending. Empty once the auction is closed.
func (a *Auction) LegalCalls() []Call {
	if a.Closed() {
		return nil
	}
	out := []Call{PassCall}
	if a.canDouble() {
		out = append(out, DoubleCall)
	}
	if a.canRedouble() {
		out = append(out, RedoubleCall)
	}
	cur := Call{}
	if i := a.lastBid(); i >= 0 {
		cur = a.calls[i]
	}
	for l := 1; l <= 7; l++ {
		for s := Clubs; s <= NoTrump; s++ {
			b := BidCall(l, s)
			if cur.Kind != CallBid || b.outranks(cur) {
				out = append(out, b)
			}
		}
	}
	return out
}

func (a *Auction) fail(c Call, reason string) error {
	return &ErrorInvalidBid{Player: a.Turn(), Call: c, Reason: reason, Legal: a.LegalCalls()}
}

// Make applies call c for the player to move, or returns *ErrorInvalidBid.
func (a *Auction) Make(c Call) error {
	if a.Closed() {
		return a.fail(c, "auction is closed")
	}
	switch c.Kind {
	case CallPass:
	case CallDouble:
		if !a.canDouble() {
			return a.fail(c, "double needs an undoubled bid by the opponents as the last call")
		}
	case CallRedouble:
		if !a.canRedouble() {
			return a.fail(c, "redouble needs an opposing double of your side's bid")
		}
	case CallBid:
		if c.Level < 1 || c.Level > 7 || c.Suit > NoTrump {
			return a.fail(c, "bid out of range (level 1-7, clubs..notrump)")
		}
		if i := a.lastBid(); i >= 0 && !c.outranks(a.calls[i]) {
			return a.fail(c, "bid must outrank the last bid "+a.calls[i].String())
		}
	default:
		return a.fail(c, "unknown call kind")
	}
	a.calls = append(a.calls, c)
	return nil
}

// Bid makes a bid of level 1..7 in suit (Clubs..NoTrump).
func (a *Auction) Bid(level int, suit Suit) error { return a.Make(BidCall(level, suit)) }

// Pass makes a pass.
func (a *Auction) Pass() error { return a.Make(PassCall) }

// Double makes a double.
func (a *Auction) Double() error { return a.Make(DoubleCall) }

// Redouble makes a redouble.
func (a *Auction) Redouble() error { return a.Make(RedoubleCall) }

// Contract returns the final contract of a closed auction. ok is false while
// the auction is open or when it was passed out.
//
// Declarer is the player of the declaring side (the side that made the final
// bid) who FIRST named the contract's denomination, at any level, whether or
// not that earlier bid was overcalled. Dummy is declarer's partner. Doubles
// never change the side or the declarer.
func (a *Auction) Contract() (c Contract, ok bool) {
	if !a.Closed() {
		return Contract{}, false
	}
	li := a.lastBid()
	if li < 0 {
		return Contract{}, false
	}
	last := a.calls[li]
	side := a.playerAt(li)
	for i := 0; i <= li; i++ {
		if a.calls[i].Kind == CallBid && a.calls[i].Suit == last.Suit && a.playerAt(i).SameSide(side) {
			c.Declarer = a.playerAt(i)
			break
		}
	}
	c.Level, c.Suit, c.Dummy = last.Level, last.Suit, c.Declarer.Partner()
	for _, k := range a.calls[li+1:] {
		switch k.Kind {
		case CallDouble:
			c.Doubled = DoubledX
		case CallRedouble:
			c.Doubled = RedoubledXX
		}
	}
	return c, true
}
