package hub

import (
	"fmt"
	"sync"
	"time"

	"cardmaster-local/server/protocol"
	"cardmaster-local/server/ws"
)

// Room is one game-agnostic table: a code, a game id, a fixed seat vector and
// the delivery helpers the transport layer speaks through.  It holds no cards,
// no phases and no rules — the live-game layer subscribes as a Listener and
// owns all of that.
//
// Every exported method is safe for concurrent use.  Seat fields are guarded by
// the room mutex; socket writes are serialized per seat.  Consequences (socket
// writes, listener callbacks) are computed under the lock and applied after it
// is released, so a Listener never runs while the room is locked and events are
// never delivered out of order with respect to a single transition.
type Room struct {
	roomOnlineFields
	// Code is the "WORD-DD" room code, immutable after Create.
	Code string

	mu            sync.Mutex
	connectionMu  sync.Mutex // serializes socket operations with owner replacement
	hub           *Hub
	game          string
	seats         []*Seat // fixed vector once established; entries are never replaced
	handIndex     int     // current hand, -1 before the first
	handInPlay    bool
	listener      Listener
	sequence      uint64 // immutable hub creation index
	created       int64
	waiting       bool // explicit v0.3 lifecycle, never auto-begins
	started       bool
	host          int // -1 when no connected human holds the role
	name          string
	private       bool
	botSlots      []bool
	botTiers      []string
	rosterPending bool // seats turned bot at hand start, roster not yet published
	botLevels     map[string]int
	lobbyMu       sync.Mutex // serializes transport join/start through the first deal
	rosterMu      sync.Mutex // orders roster capture through seated/observer delivery
}

// Listener is how the hub reaches the layer above it: the hub never imports
// game code, it calls this interface with (roomCode, eventType, payload).
//
// eventType is exactly a protocol §4 "t" string ("room", "seat_state",
// "seat_rescued", …) and payload is the matching protocol message struct
// (protocol.Room, protocol.SeatState, protocol.SeatRescued, …).  Listeners are
// called with no room-state lock held and must not block; long work belongs on
// the listener's own goroutine. A room event runs inside PublishRoom: forward
// its payload without re-entering publication or acquiring the lobby lock.
type Listener interface {
	OnRoomEvent(roomCode, eventType string, payload any)
}

// effect is one deferred consequence of a lifecycle transition: a message plus
// where it goes (target == nil means every live seat).
type effect struct {
	eventType string
	payload   any
	target    *Seat
}

// newRoom builds a room.  The seat vector is sized by the first Join, which is
// where the game plugin's seat count enters the hub.
func newRoom(h *Hub, code, game string, listener Listener) *Room {
	return &Room{
		Code:      code,
		hub:       h,
		game:      game,
		handIndex: -1,
		host:      -1,
		created:   time.Now().Unix(),
		listener:  listener,
	}
}

// Game returns the game id the room was created for.
func (r *Room) Game() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.game
}

// SeatCount returns the number of seats the table has (0 before the first
// Join fixed the size).
func (r *Room) SeatCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.seats)
}

// EnsureSeats allocates an empty seat vector for a server-side auto-start
// without creating a phantom human occupation.
func (r *Room) EnsureSeats(count int) error {
	if count < 1 || count > MaxSeats {
		return Errorf("%w: %d seats requested, allowed 1..%d", ErrBadSeatCount, count, MaxSeats)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.seats) == 0 {
		r.seats = make([]*Seat, count)
		for i := range r.seats {
			r.seats[i] = &Seat{Index: i, State: SeatGone, handIndex: -1}
		}
	} else if len(r.seats) != count {
		return Errorf("%w: room %s is a %d-seat table, not %d", ErrBadSeatCount, r.Code, len(r.seats), count)
	}
	return nil
}

// Grace returns the disconnect grace period in force for this room.
func (r *Room) Grace() time.Duration { return r.hub.graceDuration() }

// HasReturningOwner reports timeout ownership, independent of socket presence.
// A deliberate leave clears it; a match may retain it beyond Grace.
func (r *Room) HasReturningOwner() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.seats {
		if s.occupied() || s.reclaimable {
			return true
		}
	}
	return false
}

// SetListener installs (or clears with nil) the live-game listener of this room.
func (r *Room) SetListener(l Listener) {
	r.mu.Lock()
	r.listener = l
	r.mu.Unlock()
}

// Seat returns the seat at index i.  The pointer stays valid for the room's
// lifetime; read its fields through the Room accessors.
func (r *Room) Seat(i int) (*Seat, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i < 0 || i >= len(r.seats) {
		return nil, Errorf("%w: room %s has no seat %d", ErrBadSeatCount, r.Code, i)
	}
	return r.seats[i], nil
}

// SeatState reports the lifecycle state of seat i (§4).
func (r *Room) SeatState(i int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i < 0 || i >= len(r.seats) {
		return ""
	}
	return r.seats[i].State
}

// SeatHasOwner reports whether seat i belongs to a human, including timeout
// bot cover. A delayed rescue event must not erase a resumed owner's name.
func (r *Room) SeatHasOwner(i int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return i >= 0 && i < len(r.seats) && (r.seats[i].occupied() || r.seats[i].reclaimable)
}

// SeatToken reports the token minted for seat i, "" while the seat is free.
func (r *Room) SeatToken(i int) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i < 0 || i >= len(r.seats) {
		return ""
	}
	return r.seats[i].Token
}

// Seats snapshots (index, state) of every seat, for listeners and tests.
func (r *Room) Seats() []protocol.SeatInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rosterLocked()
}

// rosterLocked builds the §4 roster (human|disconnected|bot|gone); caller holds r.mu.
func (r *Room) rosterLocked() []protocol.SeatInfo {
	out := make([]protocol.SeatInfo, 0, len(r.seats))
	for _, s := range r.seats {
		botSlot := len(r.botSlots) > s.Index && r.botSlots[s.Index] && s.State == SeatGone
		row := protocol.SeatInfo{I: s.Index, Conn: connLabel(s.State), BotSlot: botSlot}
		row.Registered = (s.State == SeatConnected || s.State == SeatDisconnected) && s.Registered
		key := ""
		if s.State == SeatBot || botSlot {
			row.Difficulty = r.botTierLocked(s.Index)
			if botSlot && r.botTiers[s.Index] == "" && DistinctBotsRequired(r.game) {
				// An unselected reservation has no tier yet: start draws a
				// distinct random one (#437), so do not advertise "h0".
				row.Difficulty = ""
			}
			if level, ok := r.botLevels[row.Difficulty]; ok {
				row.Level = level
			}
			if row.Difficulty != "" {
				key = "bot:" + row.Difficulty
			}
		}
		r.populateOnlineRosterLocked(s, &row, key)
		out = append(out, row)
	}
	return out
}

// connLabel maps a seat state to the roster's conn field (§4).
func connLabel(state string) string {
	switch state {
	case SeatConnected:
		return protocol.ConnHuman
	case SeatDisconnected:
		return protocol.ConnDisconnected
	case SeatBot:
		return protocol.ConnBot
	default:
		return protocol.ConnGone
	}
}

// roomEffect is the §4 room message for the current roster.  Caller holds r.mu.
func (r *Room) roomEffect() effect {
	return effect{
		eventType: protocol.TRoom,
		payload:   r.infoLocked(),
	}
}

// stateEffect is the §4 seat_state message for one seat.  Caller holds r.mu.
func stateEffect(seat *Seat) effect {
	return effect{
		eventType: protocol.TSeatState,
		payload:   protocol.SeatState{Seat: seat.Index, State: seat.State},
	}
}

// rescuedEffect is the §4 seat_rescued message.  Caller holds r.mu.
func rescuedEffect(seat *Seat, reason string) effect {
	return effect{
		eventType: protocol.TSeatRescued,
		payload:   protocol.SeatRescued{Seat: seat.Index, Reason: reason},
	}
}

// Join fills the lowest free seat and returns it with its freshly minted token
// (§3).  seatCount is the table size the game plugin declares; it fixes the
// vector on the first join and must match afterwards.  An optional conn attaches
// the seat to a socket — without one the seat starts out "disconnected" (a
// server-side fill or a test).  A full room fails with ErrRoomFull (§5
// room_full).
func (r *Room) Join(seatCount int, conn ...*ws.Conn) (*Seat, string, error) {
	return r.joinIdentity(seatCount, Identity{Anonymous: true}, false, conn...)
}

// JoinIdentity freezes attribution before publishing any seat events. An
// anonymous occupation never retains an account ID, even for a signed-in user.
func (r *Room) JoinIdentity(seatCount int, identity Identity, conn ...*ws.Conn) (*Seat, string, error) {
	return r.joinIdentity(seatCount, identity, true, conn...)
}

func (r *Room) joinIdentity(seatCount int, identity Identity, explicit bool, conn ...*ws.Conn) (*Seat, string, error) {
	return r.joinIdentityAt(seatCount, -1, identity, explicit, conn...)
}

// JoinIdentityAt claims a specific scheduled seat rather than the lowest free
// seat. It preserves the same connection and lobby fences as JoinIdentity.
func (r *Room) JoinIdentityAt(seatCount, index int, identity Identity, conn ...*ws.Conn) (*Seat, string, error) {
	if index < 0 || index >= seatCount {
		return nil, "", Errorf("%w: invalid scheduled seat", ErrBadSeatCount)
	}
	return r.joinIdentityAt(seatCount, index, identity, true, conn...)
}

func (r *Room) joinIdentityAt(seatCount, index int, identity Identity, explicit bool, conn ...*ws.Conn) (*Seat, string, error) {
	r.connectionMu.Lock()
	defer r.connectionMu.Unlock()
	identity, registered := identity.forJoin()
	if seatCount < 1 || seatCount > MaxSeats {
		return nil, "", Errorf("%w: %d seats requested, allowed 1..%d",
			ErrBadSeatCount, seatCount, MaxSeats)
	}
	var socket *ws.Conn
	if len(conn) > 0 {
		socket = conn[0]
	}
	token, err := newToken()
	if err != nil {
		return nil, "", err
	}

	r.mu.Lock()
	if len(r.seats) == 0 {
		r.seats = make([]*Seat, seatCount)
		for i := range r.seats {
			r.seats[i] = &Seat{Index: i, State: SeatGone, handIndex: -1}
		}
	} else if seatCount != len(r.seats) {
		n := len(r.seats)
		r.mu.Unlock()
		return nil, "", Errorf("%w: room %s is a %d-seat table, not %d",
			ErrBadSeatCount, r.Code, n, seatCount)
	}
	if r.waiting && r.started {
		r.mu.Unlock()
		return nil, "", lobbyError(protocol.ErrCodeRoomStarted)
	}
	var free *Seat
	botSlot := false
	for _, s := range r.seats {
		if index >= 0 && s.Index != index {
			continue
		}
		// Grace expiry makes idle seats collectable, not a running match's
		// timeout owner. Keep that token through hand boundaries too, so a
		// cold join cannot win merely by acquiring connectionMu first.
		if s.reclaimable && r.handIndex >= 0 {
			continue
		}
		if !s.occupied() && !time.Now().Before(s.reservedUntil) {
			if r.waiting && r.botSlots[s.Index] {
				botSlot = true
				continue
			}
			free = s
			break
		}
	}
	if free == nil {
		r.mu.Unlock()
		if botSlot {
			return nil, "", lobbyError(protocol.ErrCodeSeatIsBot)
		}
		return nil, "", Errorf("%w: room %s", ErrRoomFull, r.Code)
	}
	free.identity = identity
	free.identitySet = explicit
	free.identityTransitioned = false
	free.Registered = registered
	free.Token = token
	free.reclaimable = false
	free.botHands = nil
	free.reservedUntil = time.Time{}
	free.owner = socket
	free.Conn = socket
	free.handIndex = -1
	free.State = SeatConnected
	if socket == nil {
		free.State = SeatDisconnected
	}
	if r.host < 0 {
		r.host = free.Index
	}
	effects := []effect{
		{
			eventType: protocol.TSeatAssigned,
			payload:   protocol.SeatAssigned{Seat: free.Index, Token: token},
			target:    free,
		},
		stateEffect(free),
		r.roomEffect(),
	}
	r.mu.Unlock()

	r.apply(effects)
	return free, token, nil
}

// Resume reattaches the seat owning token (§3), optionally binding it to a new
// socket. Timeout-rescued seats reclaim their bot's place. Unknown tokens and
// explicitly released seats fail with ErrSeatTaken (§5 seat_taken): the hub never reveals
// whether the seat exists at all.  Resuming stops a pending grace timer, so a
// reattached seat can never be rescued behind its own back.
func (r *Room) Resume(token string, conn ...*ws.Conn) (*Seat, error) {
	return r.ResumeRegistered(token, false, conn...)
}

// ResumeRegistered records registered-account presence before publishing the resumed roster.
// A guest socket never erases an existing seat's registered identity.
func (r *Room) ResumeRegistered(token string, registered bool, conn ...*ws.Conn) (*Seat, error) {
	r.connectionMu.Lock()
	defer r.connectionMu.Unlock()
	var socket *ws.Conn
	if len(conn) > 0 {
		socket = conn[0]
	}

	r.mu.Lock()
	seat := r.byTokenLocked(token)
	if seat == nil {
		r.mu.Unlock()
		return nil, Errorf("%w: no live seat in room %s for that token", ErrSeatTaken, r.Code)
	}
	if seat.identity.isAPI() || (!seat.occupied() && !seat.reclaimable) {
		index, state := seat.Index, seat.State
		r.mu.Unlock()
		return nil, Errorf("%w: seat %d is %s", ErrSeatTaken, index, state)
	}
	seat.stopGrace()
	if r.game == protocol.GameSueca && seat.State == SeatBot && seat.reclaimable && seat.Index < len(r.botTiers) {
		r.botTiers[seat.Index] = ""
	}
	seat.reclaimable = false
	if !seat.identityTransitioned {
		seat.Registered = seat.Registered || registered
	}
	seat.Conn = socket
	seat.owner = socket
	seat.reservedUntil = time.Time{}
	seat.State = SeatConnected
	if socket == nil {
		seat.State = SeatDisconnected
	}
	if r.host < 0 {
		r.host = seat.Index
	}
	assignment := protocol.SeatAssigned{Seat: seat.Index, Token: seat.Token}
	if seat.identityTransitioned {
		assignment = seat.assignment()
	}
	assignment.BotHands = append([]int(nil), seat.botHands...)
	effects := []effect{
		{
			eventType: protocol.TSeatAssigned,
			payload:   assignment,
			target:    seat,
		},
		stateEffect(seat),
		r.roomEffect(),
	}
	r.mu.Unlock()

	r.apply(effects)
	return seat, nil
}

// byTokenLocked finds the seat owning token; the caller must hold r.mu.
func (r *Room) byTokenLocked(token string) *Seat {
	if token == "" {
		return nil
	}
	for _, s := range r.seats {
		if s.Token == token && (s.occupied() || s.reclaimable) {
			return s
		}
	}
	return nil
}

// Detach marks the seat disconnected because its websocket read loop ended, and
// starts the grace countdown; when it expires the seat becomes a bot and the
// room emits seat_state + seat_rescued with reason "timeout" (§2).  Resuming
// first stops the timer, leaving no zombie bot behind.
func (r *Room) Detach(seat *Seat) {
	grace := r.hub.graceDuration()
	r.mu.Lock()
	s := r.resolveLocked(seat)
	if s == nil || s.State != SeatConnected {
		r.mu.Unlock()
		return
	}
	s.interruptions++
	if s.identity.isAPI() {
		r.resolveSuecaBotTierLocked(s.Index)
		r.resolveKingBotTierLocked(s.Index, "")
		s.State, s.Conn, s.reclaimable = SeatBot, nil, false
		r.resolveKingBotTierLocked(s.Index, "")
		s.Token = ""
		s.reservedUntil = time.Time{}
		if r.host == s.Index {
			r.handoverLocked()
		}
		effects := []effect{stateEffect(s), rescuedEffect(s, RescueTimeout), r.roomEffect()}
		r.mu.Unlock()
		r.apply(effects)
		return
	}
	s.State = SeatDisconnected
	s.reservedUntil = time.Now().Add(grace)
	s.Conn = nil
	s.handIndex = r.handIndex
	if r.host == s.Index {
		r.handoverLocked()
	}
	effects := []effect{
		stateEffect(s),
		r.roomEffect(),
	}
	r.mu.Unlock()

	// Armed outside the lock: the callback must never race ahead of the events
	// announcing the disconnect.
	s.armGrace(grace, func() { r.rescue(s, RescueTimeout) })

	r.apply(effects)
}

// UseConnection runs a socket-addressed operation only for the current owner.
// The ownership check and operation serialize with Join/Resume, so an old read
// loop cannot race a new session after passing a check. fn may call room APIs,
// but must not bind another connection.
func (r *Room) UseConnection(seat *Seat, conn *ws.Conn, fn func()) bool {
	r.connectionMu.Lock()
	defer r.connectionMu.Unlock()
	r.mu.Lock()
	s := r.resolveLocked(seat)
	owns := s != nil && s == seat && s.owner == conn
	r.mu.Unlock()
	if owns {
		fn()
	}
	return owns
}

// DetachConnection ignores a read loop belonging to a superseded socket.
func (r *Room) DetachConnection(seat *Seat, conn *ws.Conn) {
	r.UseConnection(seat, conn, func() { r.Detach(seat) })
}

// Leave releases the seat (§3): while a hand is in play it is rescued
// immediately as a bot with reason "left"; otherwise it becomes "gone" — a free
// seat whose token no longer resumes.  A room whose seats are all gone is
// deleted (§2).
func (r *Room) Leave(seat *Seat) error {
	return r.leave(seat, false)
}

// LeaveKeepingRoom releases a seat without deleting an empty room. The caller
// holds LockLobby and takes responsibility for retiring the room later.
func (r *Room) LeaveKeepingRoom(seat *Seat) error {
	return r.leave(seat, true)
}

func (r *Room) leave(seat *Seat, keepRoom bool) error {
	r.mu.Lock()
	s := r.resolveLocked(seat)
	if s == nil {
		r.mu.Unlock()
		return Errorf("%w: seat is not part of room %s", ErrSeatTaken, r.Code)
	}
	if !s.occupied() {
		index, state := s.Index, s.State
		r.mu.Unlock()
		return Errorf("%w: seat %d is already %s", ErrSeatTaken, index, state)
	}
	s.interruptions++
	s.stopGrace()
	s.reclaimable = false
	s.reservedUntil = time.Time{}
	rescued := r.handInPlay
	if rescued {
		r.resolveSuecaBotTierLocked(s.Index)
		r.resolveKingBotTierLocked(s.Index, "")
		s.State = SeatBot
		r.resolveKingBotTierLocked(s.Index, "")
	} else {
		s.State = SeatGone
		s.Token = ""
	}
	s.Conn = nil
	s.handIndex = -1
	if r.host == s.Index {
		r.handoverLocked()
	}
	effects := []effect{
		stateEffect(s),
		r.roomEffect(),
	}
	if rescued {
		effects = append(effects, rescuedEffect(s, RescueLeft))
	}
	allGone := r.allGoneLocked()
	r.mu.Unlock()

	r.apply(effects)
	if allGone && !keepRoom {
		r.hub.Delete(r.Code)
	}
	return nil
}

// LeaveSeat releases a seat by index — the form the live-game layer uses when a
// bot fills in and no *Seat handle is at hand.
func (r *Room) LeaveSeat(index int) error {
	r.mu.Lock()
	if index < 0 || index >= len(r.seats) {
		r.mu.Unlock()
		return Errorf("%w: room %s has no seat %d", ErrBadSeatCount, r.Code, index)
	}
	s := r.seats[index]
	r.mu.Unlock()
	return r.Leave(s)
}

// rescue turns a disconnected seat into a bot (§2) and emits seat_state +
// seat_rescued.  It is the grace timer's callback and a no-op when the seat
// resumed in the meantime, so a grace expiry has effect exactly once.
func (r *Room) rescue(seat *Seat, reason string) {
	r.mu.Lock()
	s := r.resolveLocked(seat)
	if s == nil || s.State != SeatDisconnected {
		r.mu.Unlock()
		return
	}
	r.resolveSuecaBotTierLocked(s.Index)
	r.resolveKingBotTierLocked(s.Index, "")
	s.State = SeatBot
	r.resolveKingBotTierLocked(s.Index, "")
	s.reclaimable = reason == RescueTimeout && !s.identity.isAPI()
	if s.identity.isAPI() {
		s.Token = ""
	}
	if s.reclaimable && r.handInPlay {
		r.noteBotHandLocked(s)
	}
	s.Conn = nil
	s.stopGrace()
	if r.host == s.Index {
		r.handoverLocked()
	}
	effects := []effect{
		stateEffect(s),
		rescuedEffect(s, reason),
		r.roomEffect(),
	}
	r.mu.Unlock()

	r.apply(effects)
}

// resolveLocked maps a *Seat back to the room's own slot; the caller must hold
// r.mu.
func (r *Room) resolveLocked(seat *Seat) *Seat {
	if seat == nil || seat.Index < 0 || seat.Index >= len(r.seats) {
		return nil
	}
	return r.seats[seat.Index]
}

// allGoneLocked reports whether every seat has been released; the caller must
// hold r.mu.
func (r *Room) allGoneLocked() bool {
	if len(r.seats) == 0 {
		return false
	}
	for _, s := range r.seats {
		if s.State != SeatGone {
			return false
		}
	}
	return true
}

// cancelAllTimers stops every grace timer, called when the room is deleted so no
// rescue can fire for a room that no longer exists.
func (r *Room) cancelAllTimers() {
	r.mu.Lock()
	seats := append([]*Seat(nil), r.seats...)
	r.mu.Unlock()
	for _, s := range seats {
		s.stopGrace()
	}
}

// SetHand records the hand the room is playing: index is the hand number and
// inPlay says whether it is in progress.  Leave while inPlay rescues the seat
// immediately instead of freeing it (§3).
func (r *Room) SetHand(index int, inPlay bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handIndex = index
	r.handInPlay = inPlay
	if inPlay {
		r.activateBotsLocked()
		for _, s := range r.seats {
			if s.State == SeatDisconnected {
				s.handIndex = index
			}
			if s.State == SeatBot && s.reclaimable {
				r.noteBotHandLocked(s)
			}
		}
	}
}

// activateBotsLocked makes bot control authoritative once a hand is really in
// play: every released (gone) seat of a started or legacy auto-start table is
// driven by the engine's bot, so the roster says bot rather than vacant (#206).
// Waiting explicit lobbies stay vacant until StartLobby.  The change is only
// marked here; PublishPendingRoster announces it with no session lock held.
// Caller holds r.mu.
func (r *Room) activateBotsLocked() {
	if r.waiting && !r.started {
		return
	}
	for _, s := range r.seats {
		if s.State == SeatGone {
			s.State = SeatBot
			s.Token = ""
			s.reclaimable = false
			s.Conn = nil
			r.rosterPending = true
		}
	}
}

// reconcileRestoredBots applies activateBotsLocked to a just-restored room that
// has no listener yet, so nothing is left pending for publication.
func (r *Room) reconcileRestoredBots() {
	r.mu.Lock()
	r.activateBotsLocked()
	r.rosterPending = false
	r.mu.Unlock()
}

// PublishPendingRoster broadcasts the roster once if a hand start converted
// vacant seats to bots. It must run outside any lock a room listener may take
// (Session.mu in particular); it is a no-op when nothing changed.
func (r *Room) PublishPendingRoster() {
	r.mu.Lock()
	pending := r.rosterPending
	r.rosterPending = false
	var effects []effect
	if pending {
		effects = []effect{r.roomEffect()}
	}
	r.mu.Unlock()
	r.apply(effects)
}

// noteBotHandLocked records control, not abandonment accounting. Caller holds r.mu.
func (r *Room) noteBotHandLocked(s *Seat) {
	if r.handIndex < 0 {
		return
	}
	for _, hand := range s.botHands {
		if hand == r.handIndex {
			return
		}
	}
	s.botHands = append(s.botHands, r.handIndex)
}

// StartHand is SetHand(index, true): a hand is now in play.
func (r *Room) StartHand(index int) { r.SetHand(index, true) }

// EndHand closes the current hand: leaves then free their seats instead of
// rescuing them.
func (r *Room) EndHand() { r.SetHand(r.HandIndex(), false) }

// HandInPlay reports whether a hand is in progress.
func (r *Room) HandInPlay() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.handInPlay
}

// HandIndex returns the current hand index, -1 before the first hand.
func (r *Room) HandIndex() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.handIndex
}

// Send serializes msg with the protocol encoder and writes it to one seat's
// socket, under that seat's write mutex.  A seat with no live socket (bot, gone,
// disconnected) drops the message: the state snapshot sent on resume is the
// recovery path (§1).
func (r *Room) Send(seat *Seat, msg any) error {
	data, err := protocol.Encode(msg)
	if err != nil {
		return err
	}
	r.mu.Lock()
	s, conn := r.resolveLocked(seat), (*ws.Conn)(nil)
	if s != nil {
		conn = s.deliveryConn()
	}
	r.mu.Unlock()
	if s == nil {
		return fmt.Errorf("hub: seat %d is not part of room %s", seatIndex(seat), r.Code)
	}
	return s.writeFrame(conn, data)
}

// DeliveryIdentity returns an opaque handle for the socket currently attached
// to a seat: two calls yield equal handles exactly while the seat keeps the
// same live socket, and a different one the moment resume (or a fresh join)
// attaches another.  nil-typed handles mean "no live socket".  Senders that
// must never repeat a frame to a socket that never received it — the live
// layer's snapshot de-duplication — compare handles instead of trusting the
// bytes alone, because a resumed or joining seat arrives blind.
func (r *Room) DeliveryIdentity(index int) any {
	r.mu.Lock()
	defer r.mu.Unlock()
	if index < 0 || index >= len(r.seats) {
		return nil
	}
	return r.seats[index].deliveryConn()
}

// SendToSeat addresses a seat by index, so the live-game layer can push to a
// seat it only knows by number.
func (r *Room) SendToSeat(index int, msg any) error {
	data, err := protocol.Encode(msg)
	if err != nil {
		return err
	}
	return r.SendEncodedToSeat(index, data)
}

// SendEncodedToSeat delivers an already-encoded frame to one seat.  The live
// layer uses it when it has encoded the frame itself — the only way a sender
// can compare the exact bytes it is about to deliver, which is what the
// snapshot de-duplication in the live package needs.
func (r *Room) SendEncodedToSeat(index int, data []byte) error {
	r.mu.Lock()
	if index < 0 || index >= len(r.seats) {
		r.mu.Unlock()
		return Errorf("%w: room %s has no seat %d", ErrBadSeatCount, r.Code, index)
	}
	s := r.seats[index]
	conn := s.deliveryConn()
	r.mu.Unlock()
	return s.writeFrame(conn, data)
}

// Broadcast encodes msg once and writes it to every seat with a live socket.
func (r *Room) Broadcast(msg any) error {
	data, err := protocol.Encode(msg)
	if err != nil {
		return err
	}
	r.mu.Lock()
	targets := r.liveTargets()
	r.mu.Unlock()

	var firstErr error
	for _, tgt := range targets {
		if err := tgt.seat.writeFrame(tgt.conn, data); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// PublishRoom serializes roster capture AND delivery across hub lifecycle,
// live metadata updates and initial observer replies. Capture inside this
// transaction, never before it: an older snapshot must not follow a newer one.
// The callback runs without r.mu or lobbyMu acquired here; it may read room
// state and write sockets using bounded/cancellable delivery, but must not
// re-enter PublishRoom or acquire lobbyMu. Never wait on unbounded I/O here.
func (r *Room) PublishRoom(send func(protocol.Room) error) error {
	r.rosterMu.Lock()
	defer r.rosterMu.Unlock()
	return send(r.Info())
}

// apply performs the consequences of a transition: sockets first, then the
// listener. It runs with no room-state lock held. Roster listeners run inside
// PublishRoom and must forward its payload rather than start a new publication.
func (r *Room) apply(effects []effect) {
	for _, e := range effects {
		if e.eventType == protocol.TRoom {
			_ = r.PublishRoom(func(info protocol.Room) error {
				// A lifecycle effect may have waited behind a newer metadata or
				// seat update. Re-read the whole roster, not just its privacy bit.
				err := r.Broadcast(info)
				r.notify(protocol.TRoom, info)
				return err
			})
			continue
		}
		if e.target != nil {
			_ = r.Send(e.target, e.payload)
		} else {
			_ = r.Broadcast(e.payload)
		}
		r.notify(e.eventType, e.payload)
	}
}

// liveTargets snapshots (seat, conn) for every seat with a live socket.  The
// caller must hold r.mu; the conns are then written outside the lock.
func (r *Room) liveTargets() []delivery {
	out := make([]delivery, 0, len(r.seats))
	for _, s := range r.seats {
		if conn := s.deliveryConn(); conn != nil {
			out = append(out, delivery{seat: s, conn: conn})
		}
	}
	return out
}

// delivery is a seat plus the socket snapshot taken under the room lock.
type delivery struct {
	seat *Seat
	conn *ws.Conn
}

// notify hands one event to the room listener and then the hub-wide listener.
func (r *Room) notify(eventType string, payload any) {
	r.mu.Lock()
	roomListener := r.listener
	r.mu.Unlock()
	if roomListener != nil {
		roomListener.OnRoomEvent(r.Code, eventType, payload)
	}
	if hubListener := r.hub.Listener(); hubListener != nil && hubListener != roomListener {
		hubListener.OnRoomEvent(r.Code, eventType, payload)
	}
}

// seatIndex is a nil-safe accessor used in error text.
func seatIndex(seat *Seat) int {
	if seat == nil {
		return -1
	}
	return seat.Index
}
