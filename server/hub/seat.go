package hub

import (
	"sync"
	"time"

	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

// Seat states are exactly the §4 seat_state values; the hub re-exports them so
// a lifecycle comparison needs no protocol import.
const (
	SeatConnected    = protocol.SeatConnected
	SeatDisconnected = protocol.SeatDisconnected
	SeatBot          = protocol.SeatBot
	SeatGone         = protocol.SeatGone
)

// Rescue reasons are exactly the §4 seat_rescued values.
const (
	RescueTimeout = protocol.RescueTimeout
	RescueLeft    = protocol.RescueLeft
)

// Seat is one place at a table (§2).  Index is stable for the room's
// lifetime, Token is the only credential ever handed out (32 hex chars drawn
// from crypto/rand, "" while the seat is free), State is one of the four seat
// states and Conn is the live server socket — nil while the seat is not
// attached.
//
// Seats are only shared as pointers and never copied.  Index is immutable;
// Token, State and Conn are guarded by the mutex of the owning Room.  mu guards
// the grace timer and the hand bookkeeping; wmu serializes this seat's socket
// writes so two concurrent sends can never interleave frames.
type Seat struct {
	Index                int
	Token                string
	State                string
	Conn                 *ws.Conn
	Registered           bool      // registered-account presence, independent of anonymous ranking; Room.mu
	identity             Identity  // immutable for this occupation; guarded by Room.mu
	identitySet          bool      // send additive attribution only for identity-aware joins
	identityTransitioned bool      // preserve waiting-room attribution across resume
	reclaimable          bool      // timeout-rescued bot still belongs to its token; Room.mu
	reservedUntil        time.Time // cold joins cannot overwrite the owner during Grace; Room.mu
	owner                *ws.Conn  // socket occupation, retained on leave to distinguish stale sessions; Room.mu
	botHands             []int     // presentation-only hand indices driven during timeout; Room.mu
	interruptions        uint64    // disconnect/leave transitions for this fixed seat; Room.mu

	mu        sync.Mutex
	timer     *time.Timer
	handIndex int // hand occupied when the seat dropped; -1 when none

	// Presentation-only rate limit, guarded by the room mutex, not game state.
	lastEmote time.Time
	wmu       sync.Mutex
}

// occupied reports whether the seat still belongs to a (possibly absent) human,
// i.e. it is neither rescued as a bot nor gone.
func (s *Seat) occupied() bool {
	return s.State == SeatConnected || s.State == SeatDisconnected
}

// writeFrame sends an already-encoded text frame over conn, serialized by this
// seat's write mutex so concurrent sends never interleave frames.  conn is
// snapshotted by the room under its own lock; a nil conn means the seat has no
// live socket and the message is dropped — the state snapshot sent on resume is
// the recovery path (§1).
func (s *Seat) writeFrame(conn *ws.Conn, data []byte) error {
	if conn == nil {
		return nil
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	return conn.WriteText(data)
}

// deliveryConn returns the socket to write to for this seat, or nil when the
// seat is not attached.  Token, State and Conn are guarded by the room mutex, so
// the caller must hold it.
func (s *Seat) deliveryConn() *ws.Conn {
	if s.State != SeatConnected {
		return nil
	}
	return s.Conn
}

// armGrace starts the disconnect countdown that ends in a bot rescue (§2).  It
// replaces any pending timer, so a seat has at most one grace in flight.
func (s *Seat) armGrace(d time.Duration, after func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopTimerLocked()
	s.timer = time.AfterFunc(d, after)
}

// stopGrace cancels a pending grace timer, so a rescue fires exactly once or
// not at all: a resumed seat can never be turned into a zombie bot afterwards.
func (s *Seat) stopGrace() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopTimerLocked()
}

// stopTimerLocked cancels the timer; the caller must hold s.mu.
func (s *Seat) stopTimerLocked() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// gracePending reports whether a grace countdown is running.
func (s *Seat) gracePending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.timer != nil
}
