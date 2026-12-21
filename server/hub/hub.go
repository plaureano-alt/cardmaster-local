// Package hub is the game-agnostic room registry of protocol v0
// (docs/protocol-v0.md §2, §3, §5): room codes, anonymous seats, seat tokens,
// the join/resume/leave lifecycle with grace-then-bot-rescue, and the delivery
// helpers that serialize messages through the protocol encoder.
//
// It imports only the standard library plus cardmaster/server/ws and
// cardmaster/server/protocol: cards, phases and rules belong to the live-game
// layer, which subscribes with a Listener and is therefore never imported here.
package hub

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	mrand "math/rand"
	"sort"
	"sync"
	"time"

	"cardmaster-local/server/protocol"
)

// DefaultGrace is the 180 s disconnect grace of docs/protocol-v0.md §2; tests
// inject a shorter one with NewGrace.
const DefaultGrace = 180 * time.Second

// Hub owns the live rooms and the grace policy they share.
//
// Every method is safe for concurrent use.  Grace is exported so a hub can be
// configured by literal; change it at runtime with SetGrace.
type Hub struct {
	mu       sync.RWMutex
	rooms    map[string]*Room
	minted   map[string]bool // every code ever handed out, so none is reused
	words    []string
	sequence uint64
	// Grace is the disconnect grace period before a bot rescue (§2).
	Grace    time.Duration
	listener Listener
	botMu    sync.Mutex
	botRand  *mrand.Rand // nil: package-level (auto-seeded) source
}

// Option configures a Hub at construction.
type Option func(*Hub)

// NewGrace sets the disconnect grace period (DefaultGrace when unset).
func NewGrace(d time.Duration) Option {
	return func(h *Hub) {
		if d > 0 {
			h.Grace = d
		}
	}
}

// NewListener installs a hub-wide Listener: it receives every event of every
// room, in addition to any listener set on a single room.  This is how the
// live-game layer subscribes without the hub importing game code.
func NewListener(l Listener) Option {
	return func(h *Hub) { h.listener = l }
}

// NewBotSource makes default-bot sampling deterministic (tests, replays).
func NewBotSource(src mrand.Source) Option {
	return func(h *Hub) { h.botRand = mrand.New(src) }
}

// botPick draws an index in [0,n) for default-bot sampling.
func (h *Hub) botPick(n int) int {
	if n <= 1 {
		return 0
	}
	h.botMu.Lock()
	defer h.botMu.Unlock()
	if h.botRand != nil {
		return h.botRand.Intn(n)
	}
	return mrand.Intn(n)
}

// NewWords replaces the word list room codes are drawn from (tests).
func NewWords(words []string) Option {
	return func(h *Hub) {
		if len(words) > 0 {
			h.words = append([]string(nil), words...)
		}
	}
}

// NewHub builds an empty hub.
func NewHub(opts ...Option) *Hub {
	h := &Hub{
		rooms:  map[string]*Room{},
		minted: map[string]bool{},
		words:  roomWords,
		Grace:  DefaultGrace,
	}
	for _, opt := range opts {
		opt(h)
	}
	if h.minted == nil {
		h.minted = map[string]bool{}
	}
	return h
}

// Listener returns the hub-wide listener, or nil.
func (h *Hub) Listener() Listener {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.listener
}

// SetListener installs the hub-wide listener.
func (h *Hub) SetListener(l Listener) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.listener = l
}

// SetGrace changes the disconnect grace for seats detached from now on.
func (h *Hub) SetGrace(d time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d > 0 {
		h.Grace = d
	}
}

// graceDuration reads the grace period under the hub lock.
func (h *Hub) graceDuration() time.Duration {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.Grace <= 0 {
		return DefaultGrace
	}
	return h.Grace
}

// Create mints a room for a game id ("king" in v0).  The code is a fresh
// "WORD-DD" (§2) drawn from the embedded word list plus two digits.  The seat
// vector is established by the first Join, which is where the game plugin's
// seat count enters — keeping the hub itself game-agnostic.
func (h *Hub) Create(game string) (*Room, error) {
	if game == "" {
		return nil, Errorf("%w: empty game id", ErrUnknownGame)
	}
	code, err := h.mintCode()
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	room := newRoom(h, code, game, h.listener)
	h.sequence++
	room.sequence = h.sequence
	h.rooms[code] = room
	return room, nil
}

// ReserveCode claims a code without creating a room.
func (h *Hub) ReserveCode() (string, error) { return h.mintCode() }

// CreateReserved creates a room using a previously reserved, non-live code.
func (h *Hub) CreateReserved(code, game string) (*Room, error) {
	if game == "" {
		return nil, Errorf("%w: empty game id", ErrUnknownGame)
	}
	if !validCode(code) {
		return nil, Errorf("%w: %q", ErrBadCode, code)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.minted[code] || h.rooms[code] != nil {
		return nil, lobbyError(protocol.ErrCodeIllegal)
	}
	room := newRoom(h, code, game, h.listener)
	h.sequence++
	room.sequence = h.sequence
	h.rooms[code] = room
	return room, nil
}

// Room looks a room up by code.  Malformed codes fail with ErrBadCode, unknown
// ones with ErrNoRoom (§5); both map to wire codes through ErrorCode.
func (h *Hub) Room(code string) (*Room, error) {
	if !validCode(code) {
		return nil, Errorf("%w: %q", ErrBadCode, code)
	}
	h.mu.RLock()
	room := h.rooms[code]
	h.mu.RUnlock()
	if room == nil {
		return nil, Errorf("%w: %s", ErrNoRoom, code)
	}
	return room, nil
}

// Delete removes a room from the registry and stops its grace timers; the code
// is never minted again.  Deleting an unknown code fails with ErrNoRoom.
func (h *Hub) Delete(code string) error {
	h.mu.Lock()
	room := h.rooms[code]
	delete(h.rooms, code)
	h.mu.Unlock()
	if room == nil {
		return Errorf("%w: %s", ErrNoRoom, code)
	}
	room.cancelAllTimers()
	return nil
}

// Codes lists the live room codes, sorted — stable output for tests and ops.
func (h *Hub) Codes() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]string, 0, len(h.rooms))
	for code := range h.rooms {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// RoomsNewestFirst snapshots the creation index, independent of alphabetical Codes.
// Sequence numbers never repeat, including after deletion or equal creation times.
func (h *Hub) RoomsNewestFirst() []*Room {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]*Room, 0, len(h.rooms))
	for _, room := range h.rooms {
		out = append(out, room)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].sequence > out[j].sequence })
	return out
}

// Count reports how many rooms are live.
func (h *Hub) Count() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.rooms)
}

// mintCode draws an unused "WORD-DD" code.  Draws are crypto-random and the
// claim is atomic, so codes stay unique across concurrent creates.
func (h *Hub) mintCode() (string, error) {
	h.mu.RLock()
	words := h.words
	h.mu.RUnlock()
	if len(words) == 0 {
		return "", fmt.Errorf("hub: no words to mint a room code")
	}
	for attempt := 0; attempt < 4096; attempt++ {
		word, err := drawWord(words)
		if err != nil {
			return "", err
		}
		n, err := drawNumber(1, 99) // the digits are 01..99, never 00
		if err != nil {
			return "", err
		}
		code := fmt.Sprintf("%s-%02d", word, n)
		if h.reserve(code) {
			return code, nil
		}
	}
	return "", fmt.Errorf("hub: exhausted the code space (%d words x 99)", len(words))
}

// reserve claims a candidate code, reporting whether it was still free.
func (h *Hub) reserve(code string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.minted == nil {
		h.minted = map[string]bool{}
	}
	if h.minted[code] || h.rooms[code] != nil {
		return false
	}
	h.minted[code] = true
	return true
}

// drawWord picks one word uniformly at random.
func drawWord(words []string) (string, error) {
	i, err := drawNumber(0, len(words)-1)
	if err != nil {
		return "", err
	}
	return words[i], nil
}

// drawNumber returns a uniform crypto-random integer in [lo, hi].
func drawNumber(lo, hi int) (int, error) {
	if hi < lo {
		return 0, fmt.Errorf("hub: empty random range [%d,%d]", lo, hi)
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(hi-lo+1)))
	if err != nil {
		return 0, fmt.Errorf("hub: code entropy: %w", err)
	}
	return lo + int(n.Int64()), nil
}

// newToken returns 32 hex characters drawn from 16 crypto/rand bytes (§2).
func newToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", fmt.Errorf("hub: seat token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// validCode reports whether a string has the "WORD-DD" shape (§2).
func validCode(code string) bool {
	_, _, err := splitCode(code)
	return err == nil
}

// splitCode splits "WORD-DD" into its parts, failing with ErrBadCode.
func splitCode(code string) (word string, digits int, err error) {
	dash := len(code) - 3
	if dash <= 0 || code[dash] != '-' {
		return "", 0, Errorf("%w: %q is not WORD-DD", ErrBadCode, code)
	}
	word, tail := code[:dash], code[dash+1:]
	for _, r := range word {
		if r < 'A' || r > 'Z' {
			return "", 0, Errorf("%w: %q has a non-uppercase word", ErrBadCode, code)
		}
	}
	n := 0
	for _, r := range tail {
		if r < '0' || r > '9' {
			return "", 0, Errorf("%w: %q has a non-digit suffix", ErrBadCode, code)
		}
		n = n*10 + int(r-'0')
	}
	if n < 1 || n > 99 {
		return "", 0, Errorf("%w: %q suffix must be 01..99", ErrBadCode, code)
	}
	return word, n, nil
}
