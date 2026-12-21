// Package live runs ONE live King room: it drives the king plugin through the
// phases of docs/protocol-v0.md (lobby -> auction -> playing -> hand_end, then
// the next hand) and emits the frozen §4 events.
//
// The Session is the only authority.  Every client action arrives as
// HandleAction(seat, move); it is validated by the plugin, an illegal move
// answers error{code:"illegal"|"not_your_turn"} and changes nothing (the
// unchanged state is re-sent so the client re-syncs), and an accepted move is
// followed by the events of that transition plus a fresh per-seat `state`
// snapshot for every seat.  Snapshots are private: seat X only ever sees X's
// own hand and the codes legal for X.
package live

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/king"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/sueca"
)

// Seats is the seat count of a King table.
const Seats = king.NSeats

// Phase names are the frozen protocol values.
const (
	PhaseLobby       = protocol.PhaseLobby
	PhaseAuction     = protocol.PhaseAuction
	PhasePlaying     = protocol.PhasePlaying
	PhaseTrumpChoice = protocol.PhaseTrumpChoice
	PhaseHandEnd     = protocol.PhaseHandEnd
	PhaseMatchEnd    = protocol.PhaseMatchEnd
)

// why codes are the locale-neutral §5 "why" values the client resolves.
const (
	WhyBadMove      = "bad_move"
	WhyNotInAuction = "not_in_auction"
	WhyWrongPhase   = "wrong_phase"
	WhyNotYourTurn  = protocol.ErrCodeNotYourTurn
	WhyIllegalBid   = "illegal_bid"
	WhyIllegalPlay  = "illegal_play"
	WhySeatOffTable = "seat_off_table"
)

// MaxNickRunes is the length cap of a stored display name, counted in RUNES
// (§3 `nick`, protocol v0.2): the cap is what a client's one-line name field
// renders, and counting runes is what makes a PT accent or an emoji cost one
// slot instead of three (i18n I1/I4).
const MaxNickRunes = 24

// SanitizeNick turns a client-supplied nick into the display name the server
// stores and echoes (§3 `nick`, protocol v0.2, design/shell-v0.md D4 amended
// 2026-11-16): trim, strip control characters, collapse every internal run of
// whitespace to one space, then truncate to MaxNickRunes runes.
//
// A nick that is empty after sanitizing is ABSENT: the caller stores no entry,
// so that seat renders client-side (the persona prefill, D4) — the server never
// supplies a display string of its own (i18n I1).  Everything else it stores is
// the user's own text, verbatim apart from the four rules above: no case
// folding, no transliteration, no name policy (a v0 non-goal).
func SanitizeNick(raw string) string { return sanitizeName(raw, MaxNickRunes) }

// UniqueNick resolves a display-name clash by appending the SMALLEST decimal
// number from 2 upward that produces a free name (owner decision 2026-11-25:
// an anonymous seat may never wear a registered account's reserved label, and
// two seats at one table never share a name — the clash is fixed silently by
// renaming the newcomer, Paulo2, never by an error frame).  `taken` decides
// what clashes (the transport consults auth.db reservations and the table's
// current names); UniqueNick itself owns only the numbering and the cap: the
// suffix costs slots of MaxNickRunes, so the BASE loses runes, never the total
// grow past the cap (i18n I4).  A free name comes back byte-identical — no
// case or accent rewriting (the server still never rewrites kept text, I1).
func UniqueNick(name string, taken func(string) bool) string {
	if name == "" || !taken(name) {
		return name
	}
	for n := 2; ; n++ {
		suffix := strconv.Itoa(n)
		base := []rune(name)
		if budget := MaxNickRunes - len(suffix); len(base) > budget {
			base = base[:budget]
		}
		candidate := string(base) + suffix
		if !taken(candidate) || n >= 99999 {
			return candidate
		}
	}
}

// SanitizeRoomName applies the nick sanitizer with the v0.3 40-rune title cap.
func SanitizeRoomName(raw string) string { return sanitizeName(raw, 40) }

func sanitizeName(raw string, limit int) string {
	runes := []rune(raw)
	var b strings.Builder
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case unicode.IsControl(r):
			// Control characters are dropped, never replaced: a name must not
			// smuggle line-breaking or terminal bytes onto the wire.
		case unicode.IsSpace(r):
			// Whitespace collapses to one space that only survives between two
			// kept runes — which is also how the trim rule gets enforced.
			for i+1 < len(runes) && (unicode.IsSpace(runes[i+1]) || unicode.IsControl(runes[i+1])) {
				i++
			}
			if b.Len() > 0 && i+1 < len(runes) {
				b.WriteRune(' ')
			}
		default:
			b.WriteRune(r)
		}
	}
	kept := []rune(b.String())
	if len(kept) > limit {
		kept = kept[:limit]
	}
	return strings.TrimSpace(string(kept))
}

// MaxStepsPerHand is the maximum number of steps (bot moves) allowed per hand.
// This prevents infinite loops when bots are stuck in an infinite loop.
const MaxStepsPerHand = 5000

// move is the King shape of protocol.Action.move (§6): exactly one auction,
// declaration or play action.
type move struct {
	Bid         string                 `json:"bid"`
	Pass        bool                   `json:"pass"`
	Play        string                 `json:"play"`
	Decision    string                 `json:"auction_decision,omitempty"`
	SetTrump    *king.TrumpDeclaration `json:"set_trump,omitempty"`
	Declare     *king.OwnerDeclaration `json:"declare,omitempty"`
	TrumpChoice string                 `json:"trump_choice,omitempty"`
	// Bridge claim moves (#413): a proposal, an opponent's answer, a withdrawal.
	Claim       *claimMove `json:"claim,omitempty"`
	ClaimAnswer string     `json:"claim_answer,omitempty"`
	ClaimCancel bool       `json:"claim_cancel,omitempty"`
	failure     error
}

// String renders the move the way an action frame carries it.
func (m move) String() string {
	raw, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// Event is one protocol message the session emitted, recorded for observers and
// tests.  Seat is -1 for a shared (broadcast) event and 0..3 for a per-seat
// state snapshot.
type Event struct {
	Seq     int
	Type    string
	Seat    int
	Payload any
}

// scoresRow is one per-hand row of the King scoresheet, the payload of
// hand_history_append.  Every number comes from the plugin: Scores() for the
// per-hand row, the trick vector and the settled auction.
type scoresRow struct {
	Hand      int    `json:"hand"`
	Contract  string `json:"contract"`
	Bid       string `json:"bid,omitempty"`
	Owner     int    `json:"owner"`
	Buyer     *int   `json:"buyer"`
	Trump     string `json:"trump,omitempty"`
	TricksWon []int  `json:"tricks_won"`
	Scores    []int  `json:"scores"`
	Total     int    `json:"total"`
}

// actorKind is who drives a seat once FillBots has run.
type actorKind int

const (
	actorEmpty actorKind = iota
	actorHuman
	actorBot
)

// Session is one live King room.  It is safe for concurrent use: every public
// method takes the session lock, and the hub is only called from outside it or
// as a leaf (the event log has its own leaf lock), so no hub lock is ever held
// while game state is being mutated.
type Session struct {
	sessionOnlineFields
	mu sync.Mutex

	// fanMu orders every state-snapshot fan-out on the wire (sendStates,
	// sendState, pushSnapshots) and guards fanLast, the exact bytes of the
	// last snapshot each seat's socket actually received.
	//
	// Without it, two transitions racing on different goroutines — a human
	// action answered on the socket's read pump and the paced bot driver
	// (#72 flake; also the hand pump at startHand) — each build a snapshot
	// of "current" state after the other's move applied, and the second one
	// lands as a byte-identical copy of the first: the same offer re-issued
	// to the same seat, which a strict client answers twice and the server
	// correctly rejects with not_your_turn.  It can also interleave the two
	// fan-outs' per-seat writes, so one socket sees B before A while
	// another sees A before B.  One ordering mutex fixes both: under it,
	// build-then-write is atomic per fan-out, so writes land in state order,
	// and a snapshot equal to what the seat already holds is not re-sent.
	//
	// Lock order is fanMu → s.mu (fan-outs take s.mu briefly to build, then
	// release it before the write).  No path takes fanMu while holding s.mu,
	// so this cannot deadlock against the state lock.
	//
	// De-duplication is per SOCKET, never absolute: fanID records the hub
	// delivery handle of the socket that received fanLast, and a snapshot is
	// only skipped while the seat still sits on that same socket.  A resume
	// or join attaches a new handle, so the fresh socket always gets its
	// snapshot, and a snapshot that was dropped while the seat had no live
	// socket can never mute the joiner's first one.  A rejected-move re-send
	// (§6: "state is re-sent") bypasses the comparison — the law says re-send.
	// Observer snapshots are tracked per subscription under the same lock.
	fanMu   sync.Mutex
	fanLast [Seats][]byte
	fanID   [Seats]any

	room *hub.Room
	rng  *rand.Rand
	game string

	presentationEnabled  bool
	presentationRevision uint64
	presentationDone     chan struct{}
	presentationAcked    bool

	phase  string
	hand   int // 0-based index of the current hand (-1 before the first)
	anchor string

	table           *king.Table
	sueca           *sueca.Table
	bridge          *bridgeGame
	beneficiado     int
	beneficiadoBase int // beneficiado of hand 0 for this session (0 = the §7 law verbatim)

	// firstLeader is the seat that opened trick 1 of the current hand.  The
	// engine only keeps the LEADER OF THE CURRENT trick, and `king.Trick` does
	// not record its own leader, so a hand that has played a trick cannot say
	// who started it.  The bot view needs that seat to put the first trick's
	// four cards back on the right seats (buildBotView), and it is NOT always
	// the seat left of the beneficiado: the Lei da saída re-points it when the auction
	// sells (lawALeader, Gitea #54).  Assuming beneficiado+1 mis-attributes every card
	// of trick 1, which poisons the void inferences a reasoning bot makes from
	// the record — measured on 2026-11-23 as 14 BotGPTK decisions in 40 lab
	// games that could not sample a single deal and had to fall back.
	firstLeader int

	// lastTrickAt is the instant the most recent trick RESOLVED on this
	// table (D3, Gitea #78): the driver in cmd/cardmasterd reads it through
	// LastTrickAt and refuses to lead the next trick before the client has
	// had time to finish choreographing the one that just closed.  The
	// session keeps no clock of its own (Law D pump comment), so this is a
	// plain recorded stamp, never a timer, and the zero value means "no
	// trick has closed in this hand yet".
	lastTrickAt time.Time
	declarer    int // seat that owes the accept/refuse answer, -1 when decided
	actors      [Seats]actorKind
	claimed     [Seats]bool

	// nick is the per-seat display name the seat's human sent on create/join
	// (§3 `nick`, protocol v0.2, D4 amended 2026-11-16), already sanitized by
	// SetNick.  It is indexed by SEAT, so it survives a resume of the same
	// token (the seat owns the name, not the socket); a release — leave or bot
	// rescue — clears it, so a fresh joiner never inherits a stranger's name.
	// "" means the seat has no name: it gets no entry in the §4 `names` map and
	// the client renders its own persona name (i18n I1).
	nick [Seats]string

	history     []json.RawMessage
	totalBySeat []int

	// Game-end state (PLAN.md "Law D", protocol v0.1): the tenth hand ends the
	// game, and the rematch poll decides whether these seats play another.
	gameEnded     bool         // the tenth hand has closed and the poll is open
	gameClosed    bool         // ended for good: a decline, or a leave after game end
	rematchAsked  []int        // the human seats the poll was sent to
	rematchAccept map[int]bool // accepts in hand (bots are pre-answered server-side)

	// The two payloads a `resume` owes a seat that was offline when they were
	// emitted (#72): the §4 snapshot carries no endgame data and Broadcast's
	// liveTargets skips a seat with no socket, so without this cache the
	// hand_over/game_over pair a dropped player missed is unrecoverable and
	// the felt stays frozen on "Playing…" forever.
	lastHandOver *protocol.HandOver
	lastGameOver *protocol.GameOver

	emu      sync.Mutex // leaf lock: event log only
	seq      int
	events   []Event
	observer func(Event)

	// watchers are the sockets observing this room without holding a seat.
	// omu is a second leaf lock (like emu): the list is only ever read to fan
	// a broadcast out, so an observer joining mid-hand cannot deadlock against
	// the session lock.
	omu      sync.Mutex
	watchers []*observerDelivery

	// observerFullState is guarded by mu; default rooms retain the original
	// declaration-only observer snapshots.
	observerFullState bool

	// botCache caches bot instances per (seat, hand) pair.
	botCache botCache

	// botProviderOverride is an optional per-session bot provider override.
	// When set, it takes precedence over the registry lookup.
	botProviderOverride plugin.BotProvider

	// botTiers holds per-seat tier overrides for bot selection.
	// When unset, all seats use "h0" as the default tier.
	botTiers         [Seats]string
	botTiersExplicit bool

	// listener is the room listener that captures seat_rescued events.
	listener hub.Listener

	// pacedRescue delegates rescue follow-up to the server's room worker.
	pacedRescue bool
}

// New wraps a King room (hub.NewHub + Create("king") + Join(4)) into a live
// session with a deterministic deal.
func New(room *hub.Room) *Session { return NewWithSource(room, rand.NewSource(1)) }

// NewWithSource is New with an explicit deal RNG source, so tests and replays
// are reproducible.
func NewWithSource(room *hub.Room, src rand.Source) *Session {
	s := &Session{
		room:        room,
		rng:         rand.New(src),
		game:        room.Game(),
		phase:       PhaseLobby,
		hand:        -1,
		declarer:    -1,
		totalBySeat: make([]int, Seats),
	}
	// Install a listener to capture seat_rescued events from the hub.
	s.listener = &sessionListener{s: s}
	room.SetListener(s.listener)
	return s
}

// DelegateRescueDrive leaves rescue bot follow-up to the server room worker.
// Call before the session is published to other goroutines.
func (s *Session) DelegateRescueDrive() { s.pacedRescue = true }

// SetObserver installs a callback invoked with every event the session emits,
// after delivery.  Observers must not block.
func (s *Session) SetObserver(fn func(Event)) {
	s.emu.Lock()
	s.observer = fn
	s.emu.Unlock()
}

// Room is the hub room this session drives.
func (s *Session) Room() *hub.Room { return s.room }

// ObserverSocket is the only thing the session needs of a socket that watches a
// room: a way to write one frame to it.  An observer is NOT a seat — it is not
// in the hub roster, it is not counted by the hub's live-seat bookkeeping (so
// it neither keeps a room alive nor closes one, §2), and it never appears in
// the Law D rematch poll.  *ws.Conn satisfies this, and the live layer stays
// free of the transport's types.
type ObserverSocket interface {
	WriteText(data []byte) error
}

// EnableObserverState opts this session into complete public observer snapshots.
func (s *Session) EnableObserverState() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observerFullState = true
}

// observerStateLocked selects the observer projection. The initial full
// snapshot waits until play has started; later explicit sends may show a lobby.
func (s *Session) observerStateLocked(initial bool) (protocol.State, bool) {
	if !s.observerFullState {
		return s.publicDeclarationStateLocked()
	}
	if initial && s.hand < 0 {
		return protocol.State{}, false
	}
	return s.stateForLocked(-1), true
}

// AddObserver starts one socket watching this room.  Adding the same socket
// twice is a no-op: observers are sockets, not seats, so there is no seat
// vector to run out of and a full room still takes watchers.
func (s *Session) AddObserver(conn ObserverSocket) {
	if conn == nil {
		return
	}
	s.fanMu.Lock()
	defer s.fanMu.Unlock()
	s.omu.Lock()
	for _, other := range s.watchers {
		if other.conn == conn {
			s.omu.Unlock()
			return
		}
	}
	target := &observerDelivery{conn: conn, done: make(chan struct{})}
	s.watchers = append(s.watchers, target)
	s.omu.Unlock()
	s.mu.Lock()
	state, ok := s.observerStateLocked(true)
	s.mu.Unlock()
	if ok {
		if raw, err := protocol.Encode(state); err == nil {
			// A seated socket already receives its own private state.
			seated := false
			for i := 0; i < s.room.SeatCount(); i++ {
				if s.room.DeliveryIdentity(i) == conn {
					seated = true
					break
				}
			}
			if !seated && s.writeObserver(target, raw) {
				target.lastState = raw
			}
		}
	}
}

// RemoveObserver stops one socket watching this room and cancels an in-flight
// delivery wait. It is idempotent: a watcher leaving changes no seat or room
// teardown countdown. An interrupted in-flight stream is closed asynchronously;
// an idle removed socket is left open.
func (s *Session) RemoveObserver(conn ObserverSocket) {
	s.omu.Lock()
	defer s.omu.Unlock()
	for i, other := range s.watchers {
		if other.conn == conn {
			other.stop()
			s.watchers = append(s.watchers[:i], s.watchers[i+1:]...)
			return
		}
	}
}

// Observers is how many sockets watch this room (diagnostics and tests).
func (s *Session) Observers() int {
	s.omu.Lock()
	defer s.omu.Unlock()
	return len(s.watchers)
}

// Phase is the current protocol phase of the table.
func (s *Session) Phase() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phase
}

// HandIndex is the 0-based index of the current hand (-1 before the first).
func (s *Session) HandIndex() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hand
}

// TotalBySeat is a snapshot of the running match totals per seat.
func (s *Session) TotalBySeat() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]int(nil), s.totalBySeat...)
}

// Events is a snapshot of every event the session has emitted, in order.
func (s *Session) Events() []Event {
	s.emu.Lock()
	defer s.emu.Unlock()
	return append([]Event(nil), s.events...)
}

// Types is the event-type sequence of the session, for ordering assertions.
func (s *Session) Types() []string {
	events := s.Events()
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.Type)
	}
	return out
}

// SharedTypes is the sequence of the broadcast events only (states and errors
// are per-seat), which is what the §4 ordering assertions look at.
func (s *Session) SharedTypes() []string {
	events := s.Events()
	out := make([]string, 0, len(events))
	for _, e := range events {
		if e.Seat < 0 {
			out = append(out, e.Type)
		}
	}
	return out
}

// ResetEvents clears the recorded event log.
func (s *Session) ResetEvents() {
	s.emu.Lock()
	s.events = nil
	s.emu.Unlock()
}

// ClaimSeat marks a seat as human-held, so the bots stop there and wait for the
// person's actions.  The transport calls it after a Join/Resume succeeds.
func (s *Session) ClaimSeat(seat int) error {
	if seat < 0 || seat >= Seats {
		return NewError(protocol.ErrCodeIllegal, WhySeatOffTable)
	}
	s.mu.Lock()
	if expected, waiting := s.turnLocked(); waiting && expected == seat && s.actors[seat] != actorHuman {
		s.newPresentationTurnLocked()
	}
	s.claimed[seat] = true
	s.actors[seat] = actorHuman
	s.touchHumanLocked(seat)
	s.onSeatOccupationLocked(seat, false)
	s.mu.Unlock()
	return nil
}

// SetNick stores one seat's display name (§3 `nick`, protocol v0.2).  The raw
// client text goes through SanitizeNick; a nick that sanitizes to empty clears
// the seat (no entry in `names`) — the same state as never having sent one.
//
// The name belongs to the SEAT, so it survives a resume of the same token,
// including timeout bot cover. ReleaseSeat clears it only on a terminal leave,
// so the next holder starts nameless instead of wearing the previous name.
//
// A name change re-pushes BOTH payloads that carry the map: the §4 room roster
// (to every seat AND every observer) and then every seat's state snapshot.  The
// snapshot push is not decoration — `names` rides EVERY snapshot by law (D4
// amended 2026-11-16), so a snapshot that is not re-sent is a stale view of the
// table until the next phase event happens to send one, and a client (or a
// test) that waits for the map in a snapshot would be racing the clock instead
// of reading the frame the change itself produced.  Roster first, snapshots
// right behind it, is the order a socket parses, and it is deterministic.
//
// Both pushes follow only a REAL change.  A nick that stores exactly what the
// seat already had is not a change, and the create/join of a peer that sends no
// nick — every v0 peer, and every v0.2 peer that stays anonymous — stores
// nothing, so its message stream stays exactly the v0 stream (§1 additive law:
// v0.2 adds an optional field and an optional key, it adds no frames).
// It returns what was stored.
func (s *Session) SetNick(seat int, raw string) (string, error) {
	if seat < 0 || seat >= Seats {
		return "", NewError(protocol.ErrCodeIllegal, WhySeatOffTable)
	}
	nick := SanitizeNick(raw)
	s.mu.Lock()
	changed := s.nick[seat] != nick
	s.nick[seat] = nick
	s.onSeatInitLocked(seat)
	s.mu.Unlock()
	if !changed {
		return nick, nil
	}
	roomErr := s.SendRoom()
	// The roster alone would leave every seat looking at an old snapshot: the
	// map rides state too, so the snapshots go right behind the roster.
	var seatErr error
	if roomErr == nil {
		seatErr = s.pushSnapshots()
	}
	s.fanMu.Lock()
	observerErr := s.sendObserverStateFan(true)
	s.fanMu.Unlock()
	if roomErr != nil {
		return nick, roomErr
	}
	if seatErr != nil {
		return nick, seatErr
	}
	if observerErr != nil {
		return nick, observerErr
	}
	return nick, nil
}

// Nick reports the stored display name of one seat, "" when it has none.
func (s *Session) Nick(seat int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if seat < 0 || seat >= Seats {
		return ""
	}
	return s.nick[seat]
}

// Names is the §4 `names` map (protocol v0.2): decimal seat index → display
// name, for the seats that HAVE one and nobody else.  Repeated names are allowed
// and kept — the server never resolves two people calling themselves Sardinha,
// and it never invents a name for a seat that has none (i18n I1).  nil when no
// seat is named, so the key is simply absent from the payload.
func (s *Session) Names() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.namesLocked()
}

// namesLocked builds the map.  Caller holds s.mu.
func (s *Session) namesLocked() map[string]string {
	names := make(map[string]string, Seats)
	for seat, nick := range s.nick {
		if nick == "" {
			continue
		}
		names[strconv.Itoa(seat)] = nick
	}
	if len(names) == 0 {
		return nil
	}
	return names
}

// SendRoom re-broadcasts the §4 room roster carrying the current names map.
// The hub owns the roster (seat vector + conn labels) and emits `room` on its
// own lifecycle changes; the live layer owns the display names, so it re-pushes
// the roster when the map changes.  A broadcast reaches every live seat AND
// every observer (fanoutObservers), which is how a watcher gets the same map.
func (s *Session) SendRoom() error {
	return s.room.PublishRoom(func(info protocol.Room) error {
		info.Names = s.Names()
		return s.broadcast(protocol.TRoom, info)
	})
}

// SendRoomToObservers sends a fresh roster without duplicating seated delivery.
func (s *Session) SendRoomToObservers() {
	_ = s.room.PublishRoom(func(info protocol.Room) error {
		s.ForwardRoomToObservers(info)
		return nil
	})
}

// ForwardRoomToObservers completes a hub lifecycle publication. The caller
// holds the room's publication transaction: reuse that roster, never reacquire
// PublishRoom from its listener callback. Names are captured inside it too.
func (s *Session) ForwardRoomToObservers(info protocol.Room) {
	info.Names = s.Names()
	s.fanoutObservers(info)
}

// pushSnapshots re-sends the snapshot of every seat the ROOM has, which is the
// roster's own seat vector — the same seats sendStates walks.  A session whose
// room has no seat vector yet (nobody has joined it) has nothing to send to, so
// it is skipped rather than answered with a hub seat error: a name stored on a
// seatless table is stored for the joiner that comes next.
func (s *Session) pushSnapshots() error {
	for _, info := range s.room.Seats() {
		if err := s.sendState(info.I); err != nil {
			return err
		}
	}
	return nil
}

// ReleaseSeat drops a human claim: the seat is bot-filled again at the next
// hand start.
func (s *Session) ReleaseSeat(seat int) error {
	if seat < 0 || seat >= Seats {
		return NewError(protocol.ErrCodeIllegal, WhySeatOffTable)
	}
	s.mu.Lock()
	s.onSeatAbandonLocked(seat)
	if expected, waiting := s.turnLocked(); waiting && expected == seat && s.actors[seat] != actorEmpty {
		s.newPresentationTurnLocked()
	}
	s.claimed[seat] = false
	s.actors[seat] = actorEmpty
	// Timeout changes the driver, not the owner. Keep the human name in the
	// one names store while a bot covers; an explicit leave still clears it.
	if !s.room.SeatHasOwner(seat) {
		s.nick[seat] = ""
	}
	// Law D: a seat that goes away once the game has ended is a leave, and any
	// leave closes the game for the whole table (decliners go to the main menu).
	if s.gameEnded {
		s.gameClosed = true
		s.gameEnded = false
		s.rematchAsked = nil
		s.rematchAccept = nil
	}
	s.mu.Unlock()
	return nil
}

// Actor reports who drives a seat: "human", "bot" or "empty".
func (s *Session) Actor(seat int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if seat < 0 || seat >= Seats {
		return ""
	}
	return actorName(s.actors[seat])
}

// BotSeats lists the seats currently driven by bots.
func (s *Session) BotSeats() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.botSeatsLocked()
}

func (s *Session) botSeatsLocked() []int {
	out := []int{}
	for seat, kind := range s.actors {
		if kind == actorBot {
			out = append(out, seat)
		}
	}
	return out
}

func actorName(kind actorKind) string {
	switch kind {
	case actorHuman:
		return protocol.ConnHuman
	case actorBot:
		return protocol.ConnBot
	default:
		return "empty"
	}
}

// Begin fills the empty seats with bots and opens the first hand (lobby ->
// auction).  Bots answer once the session is driven.  The beneficiado of that hand is
// the one the §7 rotation law names (see BeginAt for an explicit beneficiado).
func (s *Session) Begin() error { return s.BeginAt(beneficiadoFor(s.hand + 1)) }

// BeginRandom opens a live game with a random starting seat, unless deals are predetermined.
func (s *Session) BeginRandom() error {
	s.mu.Lock()
	if s.hasFixtureDealsLocked() {
		// Fixture deals use the usual deterministic opening seat for replay.
		s.mu.Unlock()
		return s.Begin()
	}
	seat := s.rng.Intn(Seats)
	s.mu.Unlock()
	return s.BeginAt(seat)
}

// BeginAt is Begin with an explicit beneficiado for the first hand.  It is the seam a
// batch harness needs: a fresh session always starts at hand 0, so a harness
// that wants the beneficiado to keep rotating ACROSS games - instead of restarting at
// seat 0 for every game - must say which seat deals the first hand.  Passing
// beneficiadoFor(s.hand+1) reproduces Begin() exactly.
//
// The rotation law stays intact: the explicit beneficiado becomes this session's beneficiado
// BASE, so hand h is dealt by (base + h) % Seats.  With the default base 0 that
// is §7's hand % Seats, and Begin()/PlayNextHand() are unchanged in behaviour.
func (s *Session) BeginAt(beneficiado int) error {
	if s.game == protocol.GameSueca {
		return s.beginSuecaAt(beneficiado)
	}
	if s.game == protocol.GameBridge {
		return s.beginBridgeAt(beneficiado)
	}
	// Legacy auto-start rooms may not have allocated their seat vector yet.
	if err := s.room.EnsureSeats(Seats); err != nil {
		return err
	}
	s.mu.Lock()
	phase := s.phase
	if phase != PhaseLobby {
		s.mu.Unlock()
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if s.gameClosed {
		// Law D: a closed game is closed for good; only a fresh session plays again.
		s.mu.Unlock()
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if beneficiado >= 0 && beneficiado < Seats {
		s.beneficiadoBase = beneficiado
	}
	// Reserve explicit choices before filling implicit seats, regardless of order.
	for seat := 0; seat < Seats; seat++ {
		if !s.claimed[seat] && s.botTiers[seat] != "" {
			s.room.ResolveKingBotTier(seat, s.botTiers[seat])
		}
	}
	// Freeze the same concrete tiers for play, ratings, corpus and roster.
	for seat := 0; seat < Seats; seat++ {
		if !s.claimed[seat] {
			s.botTiers[seat] = s.room.ResolveKingBotTier(seat, s.botTiers[seat])
		}
	}
	s.onMatchStartLocked()
	s.onMatchRecordStartLocked()
	next := s.nextBeneficiadoLocked()
	s.mu.Unlock()
	if err := s.FillBots(); err != nil {
		return err
	}
	return s.startHandAt(next)
}

// PlayNextHand opens the next hand from hand_end (the phase loop), with the
// beneficiado the §7 rotation law names for it.
func (s *Session) PlayNextHand() error {
	if s.game == protocol.GameSueca {
		return s.playNextSuecaHand()
	}
	if s.game == protocol.GameBridge {
		return s.playNextBridgeHand()
	}
	s.mu.Lock()
	phase := s.phase
	s.mu.Unlock()
	if phase != PhaseHandEnd {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if err := s.FillBots(); err != nil {
		return err
	}
	return s.startHandAt(s.nextBeneficiado())
}

// beneficiadoFor is the §7 rotation law: the beneficiado of hand h is seat h % Seats.
func beneficiadoFor(hand int) int { return hand % Seats }

// nextBeneficiado is the beneficiado the rotation law gives the hand that has not started
// yet, relative to this session's beneficiado base (0 unless BeginAt named another).
func (s *Session) nextBeneficiado() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextBeneficiadoLocked()
}

// nextBeneficiadoLocked is nextBeneficiado; caller holds s.mu.
func (s *Session) nextBeneficiadoLocked() int {
	return beneficiadoFor(s.beneficiadoBase + s.hand + 1)
}

// Beneficiado is the seat that dealt the current hand (hand % Seats, §7); -1 before
// the first hand.  A harness reads it to state, in its own report, which seats
// actually held the hand.
func (s *Session) Beneficiado() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.beneficiado
}

// contractForRound returns the fixed contract of a hand by its 0-based index
// inside the game — the six negative rounds first, in the ratified order
// (design/king-hud-v0.md):
// Round 1: No Tricks      (-260)
// Round 2: No Hearts      (-260)
// Round 3: No Queens      (-200)
// Round 4: No Kings/Jacks (-240)
// Round 5: No King of Hearts (-160)
// Round 6: Last Two Tricks (-180)
// Rounds 7-10 (indexes 6-9) are the mãos de leilão: no fixed contract, the auction
// decides them ("" is returned).
func contractForRound(hand int) king.Contract {
	switch hand % 10 {
	case 0:
		return king.NoTricks
	case 1:
		return king.NoHearts
	case 2:
		return king.NoQueens
	case 3:
		return king.NoKingsJacks
	case 4:
		return king.NoKingOfHearts
	case 5:
		return king.LastTwoTricks
	default:
		return "" // mão de leilão round: auction later
	}
}

// startHandAt deals one hand with an explicit beneficiado: the deal step opens the
// first trick on the beneficiado's left (the Lei da saída default for an un-sold hand;
// the auction re-points the leader when it sells).  For rounds 1-6 (negative
// hands), no auction: contract is fixed, play begins immediately after cards
// dealt.  Rounds 7-10 auction to select mão de leilão.  Inside one game the beneficiado
// keeps rotating as hand % 4 because every caller passes beneficiadoFor(hand+1)
// (Begin/PlayNextHand); a harness passes its own value for the first hand.
func (s *Session) startHandAt(beneficiado int) error {
	s.mu.Lock()
	hand := s.hand + 1
	if beneficiado < 0 || beneficiado >= Seats {
		s.mu.Unlock()
		return fmt.Errorf("live: beneficiado %d fora da mesa (0..%d)", beneficiado, Seats-1)
	}
	table := &king.Table{}
	// Fixed negative rounds (1-6) have predetermined contracts; no auction happens.
	if negContract := contractForRound(hand); negContract != "" {
		// The setup payload names the fixed contract (no 'auction' key).
		if err := table.Setup(s.onStepSetupLocked(dealStepContract(s.rng, beneficiado, hand, negContract), hand)); err != nil {
			s.mu.Unlock()
			return err
		}
		// Negative rounds do NOT enter auction phase; they go straight to playing.
		s.table = table
		s.hand = hand
		s.beneficiado = beneficiado
		s.declarer = -1
		s.phase = PhasePlaying
		s.anchor = anchorForContract(negContract)
	} else {
		// Mão de leilão round (7-10): normal deal, then auction.
		if err := table.Setup(s.onStepSetupLocked(dealStep(s.rng, beneficiado, hand), hand)); err != nil {
			s.mu.Unlock()
			return err
		}
		s.table = table
		s.hand = hand
		s.beneficiado = beneficiado
		s.declarer = -1
		s.phase = PhaseAuction
		s.anchor = anchorForBid(nil)
	}
	s.onDealStartLocked()
	s.firstLeader = table.Leader
	// Establish every bot's hand-local head even if a marked frustrado ends
	// this hand before that seat speaks. This chooses no move or declaration.
	s.clearBotCache()
	for seat, actor := range s.actors {
		if actor != actorBot {
			continue
		}
		tier := s.botTiers[seat]
		if tier == "" {
			tier = "h0"
		}
		if _, err := s.getBot(seat, hand, tier); err != nil {
			s.mu.Unlock()
			return fmt.Errorf("live: initialize bot %s seat %d: %w", tier, seat, err)
		}
	}
	s.newPresentationTurnLocked()
	s.onExternalTurnLocked()
	s.mu.Unlock()

	s.room.SetHand(hand, true)
	s.room.PublishPendingRoster()
	bErr := s.broadcast(protocol.THandStarted, protocol.HandStarted{
		Index:    hand,
		Kind:     protocol.HandNormal,
		Contract: string(s.table.Contract),
	})
	sErr := s.sendStates()
	if bErr != nil {
		return bErr
	}
	return sErr
}

// clearBotCache clears the bot cache so fresh bots are created for the new hand.
func (s *Session) clearBotCache() {
	s.botCache.mu.Lock()
	defer s.botCache.mu.Unlock()
	for seat := 0; seat < Seats; seat++ {
		s.botCache.bySeat[seat] = nil
	}
}

// HandleAction applies one client action (protocol.Action) for seat.  The move
// is validated by the king plugin; a rejected move answers error{code,why} and
// re-sends the actor's unchanged state, an accepted move emits the frozen
// events, refreshes every seat's snapshot and lets the bots answer in turn.
func (s *Session) HandleAction(seat int, raw json.RawMessage) error {
	applied, err := s.ApplyAction(seat, raw)
	if err != nil || !applied {
		return err
	}
	return s.Drive()
}

// Drive lets every bot whose turn it is act, through the same action path,
// until a human seat owes the next move or the hand ends.
func (s *Session) Drive() error {
	steps := 0
	for {
		if err := s.Step(); err != nil {
			return err
		}
		s.mu.Lock()
		seat, waiting := s.turnLocked()
		bot := waiting && s.actors[seat] == actorBot
		s.mu.Unlock()
		if !bot {
			return nil
		}
		steps++
		if steps >= MaxStepsPerHand {
			return fmt.Errorf("live: step budget exceeded (%d steps) in phase %s, seat %d", steps, s.phase, seat)
		}
	}
}

// BotTurn reports whether the table is waiting on a bot's move right now —
// the same stop test Drive itself uses (turnLocked + the seat's actor kind),
// so a paced driver loop in cmd/cardmasterd can ask "is the next move a
// bot's?" BEFORE stepping, and wait between two consecutive bot moves without
// ever delaying a human's move.  It is a predicate only: it takes the session
// lock to read the same fields Drive reads and mutates nothing.
func (s *Session) BotTurn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	seat, waiting := s.turnLocked()
	return waiting && s.actors[seat] == actorBot
}

// LastTrickAt is the instant the most recent trick CLOSED on this table, or
// the zero time when none has closed yet — the other half of the D3 pace
// (Gitea #78: the next trick's lead landed while the client was still
// choreographing the trick that had just been won, so cards vanished mid-air).
//
// It is a read-only stamp, exactly like BotTurn: the wait belongs to the driver
// in cmd/cardmasterd, never to live.go, which holds the session lock through a
// bot move.  The driver compares it against its -trick-settle budget and defers
// the next bot lead until the trick the client just received has had its
// settling time.  Like every clock in this package it is the process clock;
// nothing here schedules anything.
func (s *Session) LastTrickAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastTrickAt
}

// Step makes exactly one bot act (no-op when a human owes the move), then
// refreshes the snapshots.
func (s *Session) Step() error {
	s.mu.Lock()
	seat, waiting := s.turnLocked()
	if !waiting || s.actors[seat] != actorBot {
		s.mu.Unlock()
		return nil
	}
	var m move
	if answer := s.bridgeClaimBotAnswerLocked(); answer != "" {
		m = move{ClaimAnswer: answer}
	} else {
		m = s.botMoveLocked(seat)
	}
	if m.failure != nil {
		s.mu.Unlock()
		return m.failure
	}
	err := s.applyLocked(seat, m)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.sendStates()
}

// reject sends error{code,why} to the actor and re-sends its state snapshot
// unchanged (§6: "illegal → error ... and state is re-sent").
func (s *Session) reject(seat int, code, why string) error {
	if seat < 0 || seat >= Seats {
		return NewError(code, WhySeatOffTable)
	}
	msg := protocol.Error{Code: code, Why: why}
	if err := s.room.SendToSeat(seat, msg); err != nil {
		return err
	}
	s.record(protocol.TError, seat, msg)
	return s.sendState(seat)
}

// applyBridgeClaimLocked routes one claim, claim_answer or claim_cancel move
// (#413) to the Bridge claim handlers.  Caller holds s.mu.
func (s *Session) applyBridgeClaimLocked(seat int, m move) error {
	g := s.bridge
	if g == nil {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if s.phase == PhaseAuction {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	if s.phase != PhasePlaying || g.round == nil || g.round.Finished() {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	switch {
	case m.Claim != nil:
		return s.proposeBridgeClaimLocked(seat, m.Claim.Tricks)
	case m.ClaimAnswer != "":
		return s.answerBridgeClaimLocked(seat, m.ClaimAnswer)
	default:
		return s.cancelBridgeClaimLocked(seat)
	}
}

// applyLocked validates and applies one move.  Caller holds s.mu.
func (s *Session) applyLocked(seat int, m move) (err error) {
	defer func() {
		if err == nil {
			s.onExternalTurnLocked()
			s.newPresentationTurnLocked()
		}
	}()
	if seat < 0 || seat >= Seats {
		return NewError(protocol.ErrCodeIllegal, WhySeatOffTable)
	}
	if err := s.actionCommitBlockedLocked(); err != nil {
		return err
	}
	voices := 0
	for _, present := range []bool{m.Bid != "", m.Pass, m.Play != "", m.Decision != "", m.SetTrump != nil, m.Declare != nil, m.TrumpChoice != "", m.Claim != nil, m.ClaimAnswer != "", m.ClaimCancel} {
		if present {
			voices++
		}
	}
	if voices != 1 {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	if m.Claim != nil || m.ClaimAnswer != "" || m.ClaimCancel {
		if s.game != protocol.GameBridge {
			return NewError(protocol.ErrCodeIllegal, WhyBadMove)
		}
		return s.applyBridgeClaimLocked(seat, m)
	}
	if s.game == protocol.GameSueca {
		if m.TrumpChoice != "" {
			return s.applySuecaChoiceLocked(seat, m.TrumpChoice)
		}
		if m.Play == "" || m.Bid != "" || m.Pass || m.Decision != "" || m.SetTrump != nil || m.Declare != nil {
			return NewError(protocol.ErrCodeIllegal, WhyBadMove)
		}
		return s.applySuecaPlayLocked(seat, m.Play)
	}
	if m.TrumpChoice != "" {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	if s.game == protocol.GameBridge {
		return s.applyBridgeLocked(seat, m)
	}
	switch {
	case m.Declare != nil:
		return s.applyOwnerDeclarationLocked(seat, *m.Declare)
	case m.SetTrump != nil:
		return s.applyTrumpLocked(seat, *m.SetTrump)
	case m.Decision != "":
		return s.applyAuctionDecisionLocked(seat, m.Decision)
	case m.Bid != "":
		return s.applyBidLocked(seat, m.Bid)
	case m.Pass:
		return s.applyPassLocked(seat)
	default:
		return s.applyPlayLocked(seat, m.Play)
	}
}

// applyBidLocked validates and applies a ladder bid; once the auction has
// closed it is the beneficiado's way of accepting the best bid.
func (s *Session) applyBidLocked(seat int, code string) error {
	if s.phase != PhaseAuction || s.table == nil {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	bid, err := king.ParseBid(code)
	if err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalBid)
	}
	if s.declarer >= 0 {
		// The auction has fallen silent: a bid by the beneficiado accepts it, and only
		// at the winning rung — the ladder itself is closed.
		if seat != s.declarer {
			return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
		}
		if s.table.Auction.Best == nil || *s.table.Auction.Best != bid ||
			s.table.Auction.Leader == nil || !s.table.Auction.IsActive(*s.table.Auction.Leader) {
			return NewError(protocol.ErrCodeIllegal, WhyIllegalBid)
		}
		s.auctionActionLocked(seat, bid.String(), false)
		return s.settleLocked(true)
	}
	if err := s.speakTurnLocked(seat); err != nil {
		return err
	}
	if err := s.table.AssertLegalBid(bidStep(seat, bid.String())); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalBid)
	}
	if err := s.table.Bid(bidStep(seat, bid.String())); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalBid)
	}
	s.auctionActionLocked(seat, bid.String(), false)
	s.anchor = anchorForBid(s.table.Auction.Best)
	if err := s.broadcast(protocol.TBidPlaced,
		protocol.BidPlaced{Seat: seat, Bid: bid.String()}); err != nil {
		return err
	}
	if s.table.Auction.Closed() {
		return s.closeAuctionLocked()
	}
	return nil
}

// applyPassLocked validates and applies a pass: in King a pass locks the seat
// out of the auction for good, and a pass by the beneficiado after the close is the
// refusal (frustra).
func (s *Session) applyPassLocked(seat int) error {
	if s.phase != PhaseAuction || s.table == nil {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if s.declarer >= 0 {
		if seat != s.declarer {
			return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
		}
		if !s.table.Auction.CanRetake() {
			// A legacy pass cannot bypass the standing bidder's right to raise.
			return errIllegal(WhyIllegalBid)
		}
		s.auctionActionLocked(seat, "", true)
		return s.settleLocked(false)
	}
	if err := s.speakTurnLocked(seat); err != nil {
		return err
	}
	if err := s.table.BidPass(passStep(seat)); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalBid)
	}
	s.auctionActionLocked(seat, "", true)
	if err := s.broadcast(protocol.TBidPassed, protocol.BidPassed{Seat: seat}); err != nil {
		return err
	}
	if s.table.Auction.Settled() {
		return s.settleChoiceLocked("nulos")
	}
	if s.table.Auction.Closed() {
		return s.closeAuctionLocked()
	}
	return nil
}

// speakTurnLocked checks the seat owes the next word in the auction: a seat
// locked out is illegal, a wrong speaker is not_your_turn.
func (s *Session) speakTurnLocked(seat int) error {
	auction := s.table.Auction
	if !auction.IsActive(seat) {
		return NewError(protocol.ErrCodeIllegal, WhyNotInAuction)
	}
	if auction.Current() != seat {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	return nil
}

// closeAuctionLocked gives the beneficiado a voice at EVERY standing price.
func (s *Session) closeAuctionLocked() error {
	// A bid-less close still needs the beneficiary's explicit choice; never
	// silently turn it into nulos (or declare a positive contract for them).
	s.declarer = s.beneficiado
	s.anchor = anchorForBid(s.table.Auction.Best)
	return nil
}

// settleLocked settles the auction per the oracle — an accepted sale makes the
// winner of the bid both owner and buyer, a refusal gives the hand to the beneficiado
// with no buyer — then emits auction_closed and moves to playing.
func (s *Session) settleLocked(accept bool) error {
	if accept {
		return s.settleChoiceLocked("accept")
	}
	if !s.table.Auction.RefusalLegal() {
		// Never fall back silently to a legal move if a refusal is forbidden.
		return errIllegal(WhyIllegalBid)
	}
	if s.table.Auction.Best != nil {
		// Ruling 2026-11-24 (#86 G2): the owner refuses, then DECLARES.
		return s.openOwnerDeclarationLocked()
	}
	return s.settleChoiceLocked("nulos")
}

// lawALeader is the trick-1 opening seat after an auction close (Lei da saída).
// Clockwise, the left of X is (X+1) % Seats. Positive no-trump declarations
// explicitly name self or left (Paulo, 2026-11-23); suited contracts and nulos
// open on the declarer's left. A marked frustrado plays no hand at all.
func lawALeader(result king.AuctionResult, contract king.Contract) int {
	return result.OpeningLeader(contract)
}

// applyPlayLocked validates and applies a card play, emitting trick_played and,
// when the trick is complete, trick_won; the 13th trick closes the hand.
func (s *Session) applyPlayLocked(seat int, token string) error {
	if s.phase != PhasePlaying || s.table == nil {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if s.table.TurnSeat() != seat {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	card, err := king.ParseCard(token)
	if err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	step := playStep(seat, card.String())
	if err := s.table.AssertLegal(step); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalPlay)
	}
	before := len(s.table.Tricks)
	if err := s.table.Play(step); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalPlay)
	}
	if err := s.broadcast(protocol.TTrickPlayed,
		protocol.TrickPlayed{Seat: seat, Card: card.String()}); err != nil {
		return err
	}
	if len(s.table.Tricks) > before {
		trick := s.table.Tricks[len(s.table.Tricks)-1]
		s.lastTrickAt = time.Now()
		winning := trick.Plays[king.TrickWinner(trick.Plays, s.table.Trump)].String()
		if err := s.broadcast(protocol.TTrickWon,
			protocol.TrickWon{Seat: trick.Winner, Card: &winning}); err != nil {
			return err
		}
		if len(s.table.Tricks) == 13 || s.table.PenaltiesExhausted() {
			return s.endHandLocked()
		}
	}
	return nil
}

// endHandLocked settles a live hand, emits hand_history_append, hand_ended
// and the scoresheet grid, and moves the table to hand_end. Oracle replay
// still requires thirteen tricks; live card penalties can finish sooner.
func (s *Session) endHandLocked() error {
	scores := s.table.Scores()
	if err := s.table.SettleLive(); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalPlay)
	}
	result := s.table.AuctionResult
	row := scoresRow{
		Hand:      s.hand,
		Contract:  string(s.table.Contract),
		TricksWon: trickVector(s.table),
		Scores:    scores,
	}
	if result == nil {
		// A fixed-contract hand (the six negative rounds) has no auction to
		// report: no owner, no buyer, no bid.  Anything else with no result
		// is a genuine protocol break.
		if !king.IsNegativeContract(s.table.Contract) {
			return errIllegal(WhyIllegalPlay)
		}
		row.Owner = -1
	} else {
		row.Owner = result.Owner
		row.Buyer = result.Buyer
		if result.Bid != nil {
			row.Bid = result.Bid.String()
		}
	}
	if s.table.Trump != nil {
		row.Trump = string(*s.table.Trump)
	}
	for _, score := range scores {
		row.Total += score
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	s.onHandSummaryLocked(row)
	historyRow := json.RawMessage(raw)
	s.history = append(s.history, historyRow)
	for seat, score := range scores {
		s.totalBySeat[seat] += score
	}
	if err := s.broadcast(protocol.THandHistoryAppend,
		protocol.HandHistoryAppend{Row: historyRow}); err != nil {
		return err
	}
	totals := map[int]int{}
	for seat, total := range s.totalBySeat {
		totals[seat] = total
	}
	rows := make([]json.RawMessage, len(s.history))
	copy(rows, s.history)
	if err := s.broadcast(protocol.THandEnded, protocol.HandEnded{
		Totals: totals, HistoryRows: rows,
	}); err != nil {
		return err
	}
	if err := s.broadcast(protocol.TScoresheet, protocol.Scoresheet{Rows: rows}); err != nil {
		return err
	}
	s.phase = PhaseHandEnd
	s.room.SetHand(s.hand, false)

	// Law D (PLAN.md, protocol v0.1): the hand that just closed is one hand of a
	// game of protocol.HandsPerGame hands.  hand_over rides next to hand_ended and
	// names the seat that deals the NEXT hand; the tenth hand closes the game.
	return s.gameFlowLocked()
}

// gameFlowLocked emits the v0.1 game-end half of Law D.  Caller holds s.mu and
// has just closed one hand.
//
// hand_over goes out after EVERY settled hand: hand_no is 1-based, scores are the
// running totals in seat order, and next_dono is the seat the rotation law names
// for hand_no+1 — decisions D6/D7 in the protocol notes — so it is -1 on the
// tenth hand, when there is no next hand inside this game.
//
// The tenth hand then closes the game: game_over (winners = the seats whose final
// score is STRICTLY positive, which may be nobody; the score table and the thanks
// always travel) and rematch_prompt to the human seats.  Bots are answered accept
// server-side, exactly as §3 says they never send rematch_answer.  With no human
// seat at the table there is nobody to ask and nothing to route to a menu, so the
// session simply stays ended: an all-bot table never restarts itself (D8), which
// is also what keeps a batch run finite.
func (s *Session) gameFlowLocked() error {
	handNo := s.hand + 1
	totals := append([]int(nil), s.totalBySeat...)
	nextBeneficiado := -1
	if handNo < protocol.HandsPerGame {
		nextBeneficiado = beneficiadoFor(s.beneficiadoBase + handNo)
	}
	over := protocol.HandOver{HandNo: handNo, Scores: totals, NextBeneficiado: nextBeneficiado}
	s.lastHandOver = &over
	if err := s.broadcast(protocol.THandOver, over); err != nil {
		return err
	}
	if handNo < protocol.HandsPerGame {
		return nil
	}

	s.phase = PhaseMatchEnd
	s.onHandScoreLocked(totals)
	s.onMatchEndLocked(totals)
	s.gameEnded = true
	s.rematchAsked = s.humanSeatsLocked()
	if s.isExternallyManagedLocked() {
		s.rematchAsked = nil
	}
	s.rematchAccept = map[int]bool{}
	for _, seat := range s.botSeatsLocked() {
		s.rematchAccept[seat] = true // bots always accept, and they never speak
	}

	result := gameOutcome(totals)
	s.lastGameOver = &result
	if err := s.broadcast(protocol.TGameOver, result); err != nil {
		return err
	}
	return s.broadcast(protocol.TRematchPrompt, protocol.RematchPrompt{Seats: s.rematchAsked})
}

// gameOutcome is the game_over payload Law D prescribes for a set of final
// totals: the table always travels (Scores), EVERY seat with a strictly positive
// total is congratulated — which may be nobody — and the thanks flag is always
// set, because the thank-you goes out either way.
func gameOutcome(totals []int) protocol.GameOver {
	winners := []int{}
	for seat, total := range totals {
		if total > 0 {
			winners = append(winners, seat)
		}
	}
	return protocol.GameOver{
		Scores:   append([]int(nil), totals...),
		Winners:  winners,
		Congrats: true,
		Thanks:   true,
	}
}

// humanSeatsLocked lists the human-held seats in seat order.  Caller holds s.mu.
func (s *Session) humanSeatsLocked() []int {
	out := []int{}
	for seat, kind := range s.actors {
		if kind == actorHuman && s.isHumanActorLocked(seat) {
			out = append(out, seat)
		}
	}
	return out
}

// GameEnded reports whether the session's game has reached its tenth hand and is
// waiting on the rematch poll.
func (s *Session) GameEnded() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gameEnded && !s.gameClosed
}

// GameClosed reports whether the game was closed for good (a decline or a leave
// after game end, Law D).
func (s *Session) GameClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gameClosed
}

// RematchPending lists the human seats still owed the rematch poll.
func (s *Session) RematchPending() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []int{}
	for _, seat := range s.rematchAsked {
		if !s.rematchAccept[seat] {
			out = append(out, seat)
		}
	}
	return out
}

// ReplayEndgame re-anchors a socket whose seat (or registered account) resumed
// into a session whose game passed its last seam while the seat was offline
// (#72). The resume answer — seat_assigned + state + room — carries no
// endgame data: Broadcast's liveTargets skipped the seat when the burst went
// out and the §4 snapshot has no endgame fields, so the returning player
// would otherwise face a felt frozen on "Playing…" with Law D's surfaces
// unreachable forever.
//
// The replay is phase-gated: hand_over only re-lands while the table is still
// sitting at a hand end (hand_end/match_end), so a mid-hand resume never gets
// a stale strip, and the game_over/rematch pair only while the game is ended
// but open (not declined, not restarted). The poll also RE-ASKS this seat:
// at burst time a rescued seat counted as a bot and was pre-answered accept,
// and that answer does not speak for the human who returns — so an unasked
// seat joins the pending vote and its bot accept is revoked, which keeps
// HandleRematch's "never-asked seat is illegal" rule intact.
func (s *Session) ReplayEndgame(seat int) error {
	if seat < 0 || seat >= Seats {
		return NewError(protocol.ErrCodeIllegal, WhySeatOffTable)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gameClosed {
		return nil
	}
	if s.lastHandOver != nil && (s.phase == PhaseHandEnd || s.phase == PhaseMatchEnd) {
		if err := s.room.SendToSeat(seat, *s.lastHandOver); err != nil {
			return err
		}
	}
	if !s.gameEnded {
		return nil
	}
	if s.lastGameOver != nil {
		if err := s.room.SendToSeat(seat, *s.lastGameOver); err != nil {
			return err
		}
	}
	asked := false
	for _, other := range s.rematchAsked {
		if other == seat {
			asked = true
			break
		}
	}
	if !asked {
		s.rematchAsked = append(s.rematchAsked, seat)
		delete(s.rematchAccept, seat) // the bot-time pre-answer is void
	}
	return s.room.SendToSeat(seat, protocol.RematchPrompt{
		Seats: append([]int(nil), s.rematchAsked...),
	})
}

// HandleRematch applies one rematch_answer (§3, v0.1): accept true keeps this
// seat in the game, and when every asked seat has accepted the same seats start
// a new game with the scores reset to zero; accept false sends that seat to the
// game main menu, which closes the game for everyone (Law D).  Bots never send
// it — they are answered accept when the poll goes out — so an answer from a
// seat that is not human, or from a seat that was never asked, is illegal.
func (s *Session) HandleRematch(seat int, accept bool) error {
	if seat < 0 || seat >= Seats {
		return NewError(protocol.ErrCodeIllegal, WhySeatOffTable)
	}
	s.mu.Lock()
	if !s.gameEnded || s.gameClosed || s.isSpecialTableLocked() {
		s.mu.Unlock()
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	asked := false
	for _, other := range s.rematchAsked {
		if other == seat {
			asked = true
			break
		}
	}
	if !asked || s.rematchAccept[seat] {
		s.mu.Unlock()
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if !accept {
		s.gameClosed = true
		s.rematchAsked = nil
		s.mu.Unlock()
		return nil
	}
	s.rematchAccept[seat] = true
	pending := 0
	for _, other := range s.rematchAsked {
		if !s.rematchAccept[other] {
			pending++
		}
	}
	start := pending == 0
	beneficiadoBase := s.beneficiadoBase
	s.mu.Unlock()
	if !start {
		return nil
	}
	return s.startNewGame(beneficiadoBase)
}

// startNewGame re-opens the table for a rematch: the same seats, the running
// scores zeroed, the scoresheet history cleared and the hand counter back before
// the first hand, advancing the opening beneficiado by one seat (Law D).
func (s *Session) startNewGame(beneficiadoBase int) error {
	s.mu.Lock()
	s.totalBySeat = make([]int, Seats)
	s.history = nil
	s.hand = -1
	s.table = nil
	s.sueca = nil
	s.bridge = nil
	s.beneficiado = -1
	s.declarer = -1
	s.phase = PhaseLobby
	s.gameEnded = false
	s.rematchAsked = nil
	s.rematchAccept = nil
	s.lastHandOver = nil
	s.lastGameOver = nil
	s.mu.Unlock()
	return s.BeginAt((beneficiadoBase + 1) % Seats)
}

// CloseGame ends the game for good without a rematch (Law D: any player leaving
// after the game ended closes it).  It is idempotent, and it says nothing on the
// wire: v0.1 carries no game_closed message, the room going away is the event.
func (s *Session) CloseGame() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.gameEnded {
		return
	}
	s.gameClosed = true
	s.gameEnded = false
	s.rematchAsked = nil
	s.rematchAccept = nil
}

// SendScoresheet pushes the full scoresheet grid (protocol.ReqScoresheet).
func (s *Session) SendScoresheet() error {
	s.mu.Lock()
	rows := make([]json.RawMessage, len(s.history))
	copy(rows, s.history)
	s.mu.Unlock()
	return s.broadcast(protocol.TScoresheet, protocol.Scoresheet{Rows: rows})
}

// SendStates re-sends every per-seat snapshot: the recovery path after a
// resume (§1).
func (s *Session) SendStates() error { return s.sendStates() }

// sendStates re-sends every per-seat snapshot (the §4 privacy fan-out).
func (s *Session) sendStates() error {
	s.fanMu.Lock()
	defer s.fanMu.Unlock()
	var firstErr error
	for seat := 0; seat < Seats; seat++ {
		if err := s.sendStateFan(seat, true); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	observerErr := s.sendObserverStateFan(false)
	if firstErr != nil {
		return firstErr
	}
	return observerErr
}

// sendObserverStateFan publishes under fanMu. fullOnly suppresses legacy
// declaration snapshots on paths, such as SetNick, that did not send them.
func (s *Session) sendObserverStateFan(fullOnly bool) error {
	s.omu.Lock()
	targets := append([]*observerDelivery(nil), s.watchers...)
	s.omu.Unlock()
	if len(targets) > 0 {
		s.mu.Lock()
		var state protocol.State
		var ok bool
		if !fullOnly || s.observerFullState {
			state, ok = s.observerStateLocked(false)
		}
		s.mu.Unlock()
		if !ok {
			return nil
		}
		raw, err := protocol.Encode(state)
		if err != nil {
			return err
		}
		for _, target := range targets {
			if bytes.Equal(target.lastState, raw) {
				continue
			}
			seated := false
			for i := 0; i < s.room.SeatCount(); i++ {
				if s.room.DeliveryIdentity(i) == target.conn {
					seated = true
					break
				}
			}
			if !seated && s.writeObserver(target, raw) {
				target.lastState = raw
			}
		}
	}
	return nil
}

// sendState delivers one seat's snapshot unconditionally.  It is the path a
// rejected move takes (§6: "error … and state is re-sent"), where the law
// says re-send even when the bytes repeat the last snapshot; every other
// sender goes through sendStates/pushSnapshots, which skip the repeat.
func (s *Session) sendState(seat int) error {
	s.fanMu.Lock()
	defer s.fanMu.Unlock()
	return s.sendStateFan(seat, false)
}

// sendStateFan builds and delivers one snapshot; the caller holds fanMu, so
// the build-to-write stretch is atomic against every other fan-out of this
// session (the §Session fanMu comment).  With dedup set, a snapshot whose
// exact wire bytes equal what this seat's CURRENT socket already received is
// dropped: it carries nothing the seat does not already hold, and delivering
// it re-offers a turn the seat may already be answering.  The delivery
// handle must match too — resume and join arrive blind, and a write that was
// dropped while the seat had no live socket must not mute the next one.
func (s *Session) sendStateFan(seat int, dedup bool) error {
	s.mu.Lock()
	state := s.stateForLocked(seat)
	s.mu.Unlock()
	data, err := protocol.Encode(state)
	if err != nil {
		return err
	}
	id := s.room.DeliveryIdentity(seat)
	if dedup && id == s.fanID[seat] && bytes.Equal(s.fanLast[seat], data) {
		return nil
	}
	if err := s.room.SendEncodedToSeat(seat, data); err != nil {
		return err
	}
	s.fanLast[seat] = data
	s.fanID[seat] = id
	s.record(protocol.TState, seat, state)
	return nil
}

// broadcast delivers a shared event to every live seat AND to every observer of
// the room, then records it.
//
// Nothing is filtered for observers on purpose: every §4 broadcast King emits
// (hand_started, bid_placed, trick_played, hand_over, game_over, …) is public
// table state. Per-seat `state` snapshots are addressed BY SEAT; the separate
// observer snapshot is constructed without private data.
func (s *Session) broadcast(eventType string, msg any) error {
	err := s.room.Broadcast(msg)
	// A failed seated socket must not suppress observer delivery or the event
	// record. Broadcast already attempts every seated target independently.
	s.fanoutObservers(msg)
	s.record(eventType, -1, msg)
	return err
}

// fanoutObservers writes one broadcast to every watching socket. Failed/slow
// subscriptions are removed and their sockets closed (see observer_delivery.go);
// every healthy watcher still receives the event.
func (s *Session) fanoutObservers(msg any) {
	raw, err := protocol.Encode(msg)
	if err != nil {
		return
	}
	s.omu.Lock()
	targets := append([]*observerDelivery(nil), s.watchers...)
	s.omu.Unlock()
	for _, target := range targets {
		conn := target.conn
		// The hub already delivered this broadcast to live seated sockets.
		// A socket may also be registered as an observer through this API.
		seated := false
		for i := 0; i < s.room.SeatCount(); i++ {
			if s.room.DeliveryIdentity(i) == conn {
				seated = true
				break
			}
		}
		if !seated {
			s.writeObserver(target, raw)
		}
	}
}

// StateFor is the snapshot one seat is entitled to: its own hand only, the
// public auction/trick blocks and the codes legal for that seat.
func (s *Session) StateFor(seat int) protocol.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateForLocked(seat)
}

// PublicState returns the current table snapshot without any private seat data.
func (s *Session) PublicState() protocol.State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stateForLocked(-1)
}

// stateForLocked builds the §4 state of one seat.  Caller holds s.mu.
func (s *Session) stateForLocked(seat int) protocol.State {
	if s.game == protocol.GameSueca {
		return s.suecaStateForLocked(seat)
	}
	if s.game == protocol.GameBridge {
		return s.bridgeStateForLocked(seat)
	}
	state := protocol.State{
		You:        seat,
		Phase:      s.phase,
		RuleAnchor: s.anchor,
		// v0.2: the display names ride every snapshot, so a client that
		// reconnects with `resume` re-meets everyone's name without waiting
		// for a roster event (D4 amended 2026-11-16).
		Names: s.namesLocked(),
	}
	if s.table == nil {
		return state
	}
	if s.phase == "declaration" {
		// Keep the frozen public phase vocabulary; the explicit seat identifies
		// an unclocked declaration wait to players and spectators alike.
		state.Phase = PhaseAuction
		seat := s.declarer
		state.DeclarationSeat = &seat
	}
	if expected, ok := s.turnLocked(); ok && expected >= 0 && expected < Seats {
		// #286: the public "whose move" marker, for auction and remote seats.
		state.ExpectedSeat = &expected
		if s.presentationEnabled {
			state.TurnRevision = s.presentationRevision
			state.TurnBot = s.actors[expected] == actorBot
		}
	}
	if s.phase == PhasePlaying {
		// Recorded by the engine at hand start/declaration, including fixed
		// negatives and nulos. Table.Leader may already lead a later trick.
		leader := s.firstLeader
		state.FirstLeader = &leader
	} else if result := s.table.AuctionResult; result != nil {
		state.FirstLeader = result.FirstLeader
	}
	if s.table.Auction != nil {
		state.Auction = &protocol.AuctionInfo{
			Beneficiado:         s.beneficiado,
			CurrentBid:          bidJSON(s.table.Auction.Best),
			ActiveBidders:       s.table.Auction.Active(),
			EightOrNulosPending: s.table.Auction.EightOrNulosPending,
			Phase:               s.phase,
		}
		if s.table.Auction.Leader != nil {
			leader := *s.table.Auction.Leader
			state.Auction.CurrentBidder = &leader
		}
		state.Auction.History = s.publicAuctionHistoryLocked()
	}
	// The hand's identity rides the snapshot: fixed negative hands have no
	// auction event to teach it from, and resume must re-learn it.
	state.Contract = string(s.table.Contract)
	state.BeneficiadoChoice = s.table.BeneficiadoChoice
	if s.table.Trump != nil {
		state.Trump = string(*s.table.Trump)
	}
	if s.hand >= 0 {
		h := s.hand
		state.HandIndex = &h
	}
	if s.phase == PhasePlaying {
		// 1-based number of the trick in play: finished tricks + 1, capped
		// at the 13 tricks a hand carries (rules-king-v1 §2).
		tn := len(s.table.Tricks) + 1
		if tn > 13 {
			tn = 13
		}
		state.TrickNumber = &tn
		// #440: reconnect history is derived exclusively from public plays.
		// In particular, never inspect Hands to fill the missing targets.
		addPenalty := func(card king.Card) {
			if (s.table.Contract == king.NoHearts && card.Suit == king.Hearts) ||
				(s.table.Contract == king.NoQueens && card.Rank == king.Queen) ||
				(s.table.Contract == king.NoKingsJacks && (card.Rank == king.Jack || card.Rank == king.King)) {
				state.PlayedPenalties = append(state.PlayedPenalties, card.String())
			}
		}
		for _, trick := range s.table.Tricks {
			for _, card := range trick.Plays {
				addPenalty(card)
			}
		}
		for _, card := range s.table.Plays {
			addPenalty(card)
		}
	}
	// #107 (Paulo 2026-11-22: "when a round starts totals are not present, they
	// need to be"): the board travels from the FIRST frame of the round, not
	// from the first settled trick.  Scores() is all zeros before a trick is
	// scored and totalBySeat already holds the running game totals, so the
	// opening frame shows a real board — the round column at 0, the totals
	// where they stand.  Production witness the same evening: a probe playing
	// full games over ws://192.168.170.245:8765/ws recorded no `scores` key at
	// all on the first `playing` frame of every hand.  A bought round opens
	// with the auction, so the auction carries the board too.
	// #181: settled snapshots also replace the client's entire state, including
	// scores. Keep the board authoritative through the hand pause and resync.
	// endHandLocked has already committed these points to totalBySeat.
	settled := s.phase == PhaseHandEnd || s.phase == PhaseMatchEnd
	if s.phase == PhaseAuction || s.phase == "declaration" || s.phase == PhasePlaying || settled {
		state.Scores = make(map[int]protocol.SeatScores, Seats)
		for seat, points := range s.table.Scores() {
			total := s.totalBySeat[seat]
			if !settled {
				total += points
			}
			state.Scores[seat] = protocol.SeatScores{Hand: points, Total: total}
		}
	}
	state.TricksWon = tricksWon(s.table)
	if seat >= 0 && seat < Seats && (s.phase == PhaseAuction || s.phase == "declaration" || s.phase == PhasePlaying) {
		// Privacy: the hand of this seat and nobody else's (§4).
		state.Hand = cardTokens(s.table.Hands[seat])
	}
	if s.phase == PhasePlaying && len(s.table.Plays) > 0 {
		state.Trick = &protocol.TrickInfo{
			Lead:   s.table.Leader,
			Plays:  trickPlays(s.table),
			Winner: -1,
		}
	}
	state.Legal = legalCodes(s.table, s.phase, s.declarer, seat)
	return state
}

// record appends one event to the log and wakes the observer.
func (s *Session) record(eventType string, seat int, payload any) {
	s.emu.Lock()
	s.seq++
	event := Event{Seq: s.seq, Type: eventType, Seat: seat, Payload: payload}
	s.events = append(s.events, event)
	observer := s.observer
	s.emu.Unlock()
	if observer != nil {
		observer(event)
	}
}

// recordRescued records a seat_rescued event from the hub listener and updates
// the session's actor state to reflect that the seat is now driven by a bot.
// It also triggers a drive if the rescued seat is the one whose turn it is.
func (s *Session) recordRescued(seat int, reason string) {
	s.emu.Lock()
	s.seq++
	event := Event{Seq: s.seq, Type: protocol.TSeatRescued, Seat: seat, Payload: protocol.SeatRescued{Seat: seat, Reason: reason}}
	s.events = append(s.events, event)
	observer := s.observer
	s.emu.Unlock()
	if observer != nil {
		observer(event)
	}

	// Update the actor and replay occupation before the replacement can act.
	s.mu.Lock()
	s.actors[seat] = actorBot
	if s.game == protocol.GameKing {
		s.botTiers[seat] = s.room.ResolveKingBotTier(seat, s.botTiers[seat])
	}
	if s.game == protocol.GameSueca {
		for _, row := range s.room.Info().Seats {
			if row.I == seat && row.Difficulty != "" {
				s.botTiers[seat] = row.Difficulty
			}
		}
	}
	s.onSeatOccupationLocked(seat, true)
	// Check if we need to drive the hand
	needsDrive := false
	if s.phase == PhaseAuction || s.phase == "declaration" || s.phase == PhasePlaying || s.phase == PhaseTrumpChoice {
		if turnSeat, waiting := s.turnLocked(); waiting && turnSeat == seat {
			needsDrive = true
		}
	}
	s.mu.Unlock()

	// API takeovers are driven by the coordinator after it fences the seat;
	// driving here would hide the replacement move from its turn version.
	managed := s.externallyManaged()
	if needsDrive && (!s.pacedRescue || managed) && !s.PresentationEnabled() && !(managed && s.isExternalSeatLocked(seat)) {
		_ = s.Drive()
	}
}

// legalCodes renders the codes legal for one seat right now (§6 state.legal).
func legalCodes(table *king.Table, phase string, declarer, seat int) json.RawMessage {
	if seat < 0 || seat >= Seats {
		return nil
	}
	codes := struct {
		Bid      []string `json:"bid"`
		Pass     bool     `json:"pass"`
		Play     []string `json:"play"`
		Decision []string `json:"auction_decision,omitempty"`
		SetTrump []any    `json:"set_trump,omitempty"`
		Declare  []any    `json:"declare,omitempty"`
	}{Bid: []string{}, Play: []string{}}
	if table != nil {
		switch {
		case phase == "declaration" && seat == declarer:
			if ownerDeclaring(table) {
				codes.Declare = ownerDeclarationMenu(table.Auction)
			} else {
				codes.SetTrump = declarationMenu()
			}
		case phase == PhaseAuction && declarer >= 0:
			// The beneficiado answers: a bid at the winning rung accepts, a pass keeps
			// the hand.
			codes.Pass = seat == declarer && table.Auction.CanRetake()
			if seat == declarer {
				if table.Auction.Best != nil && table.Auction.Leader != nil && table.Auction.IsActive(*table.Auction.Leader) {
					codes.Bid = []string{table.Auction.Best.String()}
				}
				codes.Decision = beneficiadoVoices(table.Auction)
			}
		case phase == PhaseAuction:
			if table.Auction.IsActive(seat) && table.Auction.Current() == seat {
				codes.Pass = true
				codes.Bid = legalBids(table.Auction, seat)
			}
		case phase == PhasePlaying && table.TurnSeat() == seat:
			codes.Play = cardTokens(legalOrHand(table, seat))
		}
	}
	raw, err := json.Marshal(codes)
	if err != nil {
		return json.RawMessage(`{"bid":[],"pass":false,"play":[]}`)
	}
	return json.RawMessage(raw)
}

// legalOrHand is the candidate list of a seat, falling back to its whole hand
// when the plugin reports no move at all.
func legalOrHand(table *king.Table, seat int) []king.Card {
	if legal, err := table.LegalMoves(seat); err == nil {
		return legal
	}
	return table.Hands[seat]
}

// legalBids lists the ladder codes seat may bid right now.
func legalBids(auction *king.Auction, seat int) []string {
	out := []string{}
	if auction == nil || !auction.IsActive(seat) || auction.Current() != seat {
		return out
	}
	for _, bid := range king.Ladder {
		if auction.BidAccepted(seat, bid) {
			out = append(out, bid.String())
		}
	}
	return out
}

// tricksWon is the per-seat trick count map of the hand in play.
func tricksWon(table *king.Table) map[int]int {
	out := map[int]int{}
	if table == nil {
		return out
	}
	for _, trick := range table.Tricks {
		out[trick.Winner]++
	}
	return out
}

// trickVector is the per-seat trick count vector of the finished hand.
func trickVector(table *king.Table) []int {
	out := make([]int, Seats)
	for seat, n := range tricksWon(table) {
		out[seat] = n
	}
	return out
}

// trickPlays renders the cards played so far in the current trick.
func trickPlays(table *king.Table) []protocol.SeatCard {
	out := make([]protocol.SeatCard, 0, len(table.Plays))
	for i, card := range table.Plays {
		out = append(out, protocol.SeatCard{
			Seat: (table.Leader + i) % Seats,
			Card: card.String(),
		})
	}
	return out
}

// cardTokens renders cards as their canonical fixture tokens.
func cardTokens(cards []king.Card) []string {
	out := make([]string, 0, len(cards))
	for _, card := range cards {
		out = append(out, card.String())
	}
	return out
}

// bidJSON renders a possibly-nil bid as the wire value of current_bid: the
// ladder code, or null before the first bid.
func bidJSON(bid *king.Bid) json.RawMessage {
	if bid == nil {
		return json.RawMessage("null")
	}
	raw, err := json.Marshal(bid.String())
	if err != nil {
		return json.RawMessage("null")
	}
	return json.RawMessage(raw)
}

// parseMove decodes the King move shape of protocol.Action.move (§6).
func parseMove(raw json.RawMessage) (move, error) {
	var m move
	if len(raw) == 0 {
		return m, fmt.Errorf("live: empty move")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != 1 {
		return m, fmt.Errorf("live: move needs exactly one key")
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	voices := 0
	for _, present := range []bool{m.Bid != "", m.Pass, m.Play != "", m.Decision != "", m.SetTrump != nil, m.Declare != nil, m.TrumpChoice != "", m.Claim != nil, m.ClaimAnswer != "", m.ClaimCancel} {
		if present {
			voices++
		}
	}
	if voices != 1 {
		return m, fmt.Errorf("live: move needs exactly one bid, pass, play, auction_decision, set_trump, declare, trump_choice, claim, claim_answer or claim_cancel")
	}
	return m, nil
}

// anchorForBid is the rule anchor of an auction in progress (§4 rule_anchor).
func anchorForBid(bid *king.Bid) string {
	switch {
	case bid == nil:
		return "rule.auction.open"
	case CanBeFrustrated(bid):
		return "rule.auction.frustrable"
	default:
		return "rule.auction.binding"
	}
}

// anchorForContract is the rule anchor of a hand being played.
func anchorForContract(contract king.Contract) string {
	switch contract {
	case king.FestaUp:
		return "rule.festa.up"
	case king.FestaDown:
		return "rule.festa.down"
	case king.FestaNoTrump:
		return "rule.festa.no_trump"
	case "":
		return "rule.auction"
	default:
		return "rule.negative." + string(contract)
	}
}

// ---- plugin steps -----------------------------------------------------------

// dealStep is the King `setup` step of a live deal: 13 cards per seat, the beneficiado
// (hand % 4) dealing, no contract yet (auction amendment).  The leader it
// carries is the Lei da saída default for a hand nobody buys - the left of the
// beneficiado - which closeAuctionLocked re-points if the auction sells.
func dealStep(rng *rand.Rand, beneficiado, hand int) plugin.Step {
	return plugin.Step{
		Kind: plugin.KindSetup,
		Fields: map[string]json.RawMessage{"payload": mustJSON(map[string]any{
			"hands":   deal(rng, hand),
			"auction": map[string]int{"dono": beneficiado},
			"leader":  (beneficiado + 1) % Seats,
		})},
	}
}

// dealStepContract is the setup step of a fixed-contract deal: the same cut of
// the deck as dealStep, but the payload names the contract instead of opening
// an auction (King's setup.payload takes exactly one of the two).  The leader
// of an un-sold hand is the seat to the beneficiado's left, as in the auction deal.
func dealStepContract(rng *rand.Rand, beneficiado, hand int, contract king.Contract) plugin.Step {
	return plugin.Step{
		Kind: plugin.KindSetup,
		Fields: map[string]json.RawMessage{"payload": mustJSON(map[string]any{
			"hands":    deal(rng, hand),
			"contract": string(contract),
			"leader":   (beneficiado + 1) % Seats,
		})},
	}
}

// deckTokens is the 52-card deck in fixture token form.
func deckTokens() []string {
	ranks := []string{"2", "3", "4", "5", "6", "7", "8", "9", "10", "J", "Q", "K", "A"}
	suits := []string{"C", "D", "H", "S"}
	tokens := make([]string, 0, 52)
	for _, suit := range suits {
		for _, rank := range ranks {
			tokens = append(tokens, rank+suit)
		}
	}
	return tokens
}

// deal shuffles the deck and cuts it into four 13-card hands.  The hand index is
// folded into the shuffle so consecutive hands differ while a session stays
// reproducible from its RNG source.
func deal(rng *rand.Rand, hand int) [][]string {
	tokens := deckTokens()
	for i := 0; i <= hand; i++ {
		rng.Shuffle(len(tokens), func(a, b int) { tokens[a], tokens[b] = tokens[b], tokens[a] })
	}
	hands := make([][]string, Seats)
	for seat := 0; seat < Seats; seat++ {
		hands[seat] = tokens[seat*13 : (seat+1)*13]
	}
	return hands
}

// bidStep is the King `bid` step of one seat's ladder code.
func bidStep(seat int, code string) plugin.Step {
	return plugin.Step{Kind: plugin.KindBid, Fields: map[string]json.RawMessage{
		"seat":    mustJSON(seat),
		"payload": mustJSON(map[string]string{"bid": code}),
	}}
}

// passStep is the King `bid_pass` step of one seat.
func passStep(seat int) plugin.Step {
	return plugin.Step{Kind: plugin.KindBidPass, Fields: map[string]json.RawMessage{
		"seat": mustJSON(seat),
	}}
}

// playStep is the King `play` (and `assert_legal`) step of one card.
func playStep(seat int, token string) plugin.Step {
	return plugin.Step{Kind: plugin.KindPlay, Fields: map[string]json.RawMessage{
		"seat":    mustJSON(seat),
		"payload": mustJSON(map[string]string{"card": token}),
	}}
}

// trumpStep is the King `set_trump` step of the buyer's declaration.
func trumpStep(seat int, suit string) plugin.Step {
	return plugin.Step{Kind: plugin.KindSetTrump, Fields: map[string]json.RawMessage{
		"seat":    mustJSON(seat),
		"payload": mustJSON(map[string]*string{"trump": &suit}),
	}}
}

// scoresStep is the King `expect_scores` step carrying the plugin's own score
// vector: the live layer scores through the very path the corpus uses.
func scoresStep(scores []int) plugin.Step {
	return plugin.Step{Kind: plugin.KindExpectScores, Fields: map[string]json.RawMessage{
		"expected": mustJSON(scores),
	}}
}

// auctionExpectStep is the King `expect_auction_closed` step carrying the
// oracle's own settle() result, so the close is validated by the plugin.
// A bid-less close carries the beneficiado's explicit choice (gate #51).
func auctionExpectStep(result king.AuctionResult, beneficiadoChoice string) plugin.Step {
	expected := map[string]any{"owner": result.Owner, "buyer": result.Buyer}
	if result.Bid != nil {
		expected["bid"] = result.Bid.String()
	} else {
		expected["bid"] = nil
	}
	if beneficiadoChoice != "" {
		expected["dono_choice"] = beneficiadoChoice
	}
	return plugin.Step{Kind: plugin.KindExpectAuctionClosed, Fields: map[string]json.RawMessage{
		"expected": mustJSON(expected),
	}}
}

// mustJSON marshals a value this package builds itself.
func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("live: cannot marshal %v: %v", v, err))
	}
	return raw
}

// EnablePresentationGate opts a King session into the server-owned turn gate.
// Simulation sessions keep the synchronous Drive API unless explicitly opted in.
func (s *Session) EnablePresentationGate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presentationEnabled = true
	s.newPresentationTurnLocked()
}

// PresentationEnabled reports whether this session uses the paced driver.
func (s *Session) PresentationEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.presentationEnabled
}

// newPresentationTurnLocked invalidates old confirmations, including on a
// human turn, so a delayed ACK can never release a different bot turn.
func (s *Session) newPresentationTurnLocked() {
	if !s.presentationEnabled {
		return
	}
	s.presentationRevision++
	s.presentationDone = make(chan struct{})
	s.presentationAcked = false
}

// PresentationWait returns the current bot turn and its completion signal.
func (s *Session) PresentationWait() (uint64, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seat, waiting := s.turnLocked()
	if !s.presentationEnabled || !waiting || s.actors[seat] != actorBot {
		return 0, nil
	}
	return s.presentationRevision, s.presentationDone
}

// AcknowledgePresentation accepts only the current bot turn, once.
func (s *Session) AcknowledgePresentation(turn uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	seat, waiting := s.turnLocked()
	if !s.presentationEnabled || !waiting || s.actors[seat] != actorBot || turn == 0 || turn != s.presentationRevision || s.presentationDone == nil || s.presentationAcked {
		return false
	}
	s.presentationAcked = true
	close(s.presentationDone)
	return true
}

// sessionListener forwards public seat lifecycle broadcasts to observers and
// records rescues in the session's event log.
type sessionListener struct {
	s *Session
}

// OnRoomEvent bridges hub broadcasts to the observer registry owned by live.
// Forwarding here, rather than adding observer targets to hub.Broadcast, keeps
// the hub seat-only and works without the cardmasterd listener. Do not use
// Session.broadcast: the hub has already delivered these frames to seats.
// seat_assigned is directed (and carries a private token), not a broadcast.
func (l *sessionListener) OnRoomEvent(roomCode, eventType string, payload any) {
	switch eventType {
	case protocol.TSeatState:
		if state, ok := payload.(protocol.SeatState); ok && (state.State == hub.SeatDisconnected || state.State == hub.SeatBot || state.State == hub.SeatGone) {
			l.s.MarkDisconnect()
			l.s.markSpecialTableInterruption(state.Seat)
		}
		l.s.fanoutObservers(payload)
	case protocol.TSeatRescued:
		l.s.fanoutObservers(payload)
		if rescued, ok := payload.(protocol.SeatRescued); ok {
			l.s.markSpecialTableInterruption(rescued.Seat)
			l.s.recordRescued(rescued.Seat, rescued.Reason)
		}
	}
}
