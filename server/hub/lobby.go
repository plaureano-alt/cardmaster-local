// Waiting-table metadata and host authority for protocol v0.3.
package hub

import (
	"fmt"
	"strconv"

	"cardmaster-local/server/gamestage"
	"cardmaster-local/server/protocol"
)

// LobbyError is a locale-neutral protocol failure from a lobby transition.
type LobbyError struct{ Code string }

func (e *LobbyError) Error() string { return fmt.Sprintf("hub: %s", e.Code) }
func lobbyError(code string) error  { return &LobbyError{Code: code} }

// LockLobby serializes a transport join or settings/start transaction. Callers
// must release it after the session has dealt, not just after freezing metadata.
func (r *Room) LockLobby()   { r.lobbyMu.Lock() }
func (r *Room) UnlockLobby() { r.lobbyMu.Unlock() }

// ConfigureLobby establishes the explicit seat plan before the creator joins.
// Without an indexed plan, bot slots occupy the highest guest seats.
// All reservations remain empty until start.
func (r *Room) ConfigureLobby(seats int, name string, private bool, bots int, plan ...protocol.SeatPlan) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.seats) != 0 || seats < 1 || seats > MaxSeats || bots < 0 || bots >= seats {
		return lobbyError(protocol.ErrCodeIllegal)
	}
	r.waiting, r.name, r.private = true, name, private
	r.seats = make([]*Seat, seats)
	r.botSlots = make([]bool, seats)
	r.botTiers = make([]string, seats)
	for i := range r.seats {
		r.seats[i] = &Seat{Index: i, State: SeatGone, handIndex: -1}
		r.botSlots[i] = i >= seats-bots
	}
	for _, slot := range plan {
		if slot.Seat >= 0 && slot.Seat < seats {
			r.botSlots[slot.Seat] = slot.Mode == "bot"
			r.botTiers[slot.Seat] = slot.Difficulty
		}
	}
	// A distinct-bot game never seats one internal tier on two seats (#437).
	if DistinctBotsRequired(r.game) {
		seen := map[string]bool{}
		for _, tier := range r.botTiers {
			if tier == "" {
				continue
			}
			if seen[tier] || !r.validBotDifficultyLocked(tier) {
				r.seats, r.botSlots, r.botTiers, r.waiting, r.name, r.private = nil, nil, nil, false, "", false
				return lobbyError(protocol.ErrCodeIllegal)
			}
			seen[tier] = true
		}
	}
	return nil
}

// ExplicitLobby distinguishes room_create from the legacy auto-start path.
func (r *Room) ExplicitLobby() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.waiting
}

// Info snapshots the complete roster and its optional v0.3 metadata.
func (r *Room) Info() protocol.Room {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.infoLocked()
}

func (r *Room) infoLocked() protocol.Room {
	info := protocol.Room{Code: r.Code, Game: r.game, Stage: gamestage.ForGame(r.game), Seats: r.rosterLocked(), Name: r.name, Private: r.private}
	if r.host >= 0 {
		host := r.host
		info.Host = &host
	}
	return info
}

// handoverLocked picks the lowest connected human, never a bot or an absent
// human inside grace. It leaves the host absent when nobody is connected.
func (r *Room) handoverLocked() {
	r.host = -1
	for _, seat := range r.seats {
		if seat.State == SeatConnected {
			r.host = seat.Index
			return
		}
	}
}

func (r *Room) hostOnlyLocked(seat int) error {
	if seat < 0 || r.host != seat || seat >= len(r.seats) || r.seats[seat].State != SeatConnected {
		return lobbyError(protocol.ErrCodeNotHost)
	}
	if !r.waiting || r.started {
		return lobbyError(protocol.ErrCodePhasePlaying)
	}
	return nil
}

// Rename changes a waiting table title; callers sanitize it before this step.
func (r *Room) Rename(seat int, name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.hostOnlyLocked(seat); err != nil {
		return err
	}
	if name == "" {
		return lobbyError(protocol.ErrCodeBadName)
	}
	r.name = name
	return nil
}

// SetPrivate changes the next public-list snapshot, never the room code.
func (r *Room) SetPrivate(seat int, private bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.hostOnlyLocked(seat); err != nil {
		return err
	}
	r.private = private
	return nil
}

// BotTierPool lists the internal bot tiers a game can seat, in stable order.
// Mirror of cmd/cardmasterd validLobbyBotDifficulty; nil for an unknown game.
//
// King, Sueca and Bridge expose their four active tiers in release order.
// Historical tiers remain executable but are not offered for new seats.
func BotTierPool(game string) []string {
	switch game {
	case protocol.GameSueca:
		return []string{"h1", "bot_mestre", "bot_gpts", "bot_astrs"}
	case protocol.GameKing:
		return []string{"h1", "bot_astra", "bot_gptk", "bot_orla"}
	case protocol.GameBridge:
		return []string{"h1", "bot_timoneiro", "bot_almirante", "bot_astrb"}
	default:
		return nil
	}
}

// DistinctBotsRequired reports whether a game has enough registered tiers
// (>= 3) that one table must never seat the same internal tier twice (#437).
func DistinctBotsRequired(game string) bool { return len(BotTierPool(game)) >= 3 }

func (r *Room) validBotDifficultyLocked(difficulty string) bool {
	if difficulty == "" {
		return true
	}
	for _, tier := range BotTierPool(r.game) {
		if tier == difficulty {
			return true
		}
	}
	return false
}

// tierTakenLocked reports whether another seat already holds an explicit tier.
func (r *Room) tierTakenLocked(seat int, difficulty string) bool {
	if difficulty == "" || !DistinctBotsRequired(r.game) {
		return false
	}
	for i, tier := range r.botTiers {
		if i != seat && tier == difficulty {
			return true
		}
	}
	return false
}

// fillOpenBotTiersLocked gives every seat in want an unassigned tier sampled
// without repetition from the game's pool, excluding tiers already explicit on
// other seats. Pool exhaustion (more open seats than free tiers) falls back to
// the whole pool so a start never fails on it.
func (r *Room) fillOpenBotTiersLocked(want []int) {
	pool := BotTierPool(r.game)
	if len(want) == 0 || len(pool) == 0 {
		return
	}
	taken := map[string]bool{}
	for _, tier := range r.botTiers {
		if tier != "" {
			taken[tier] = true
		}
	}
	free := make([]string, 0, len(pool))
	for _, tier := range pool {
		if !taken[tier] {
			free = append(free, tier)
		}
	}
	for _, seat := range want {
		if len(free) == 0 {
			free = append(free, pool...)
		}
		pick := 0
		if r.hub != nil {
			pick = r.hub.botPick(len(free))
		}
		r.botTiers[seat] = free[pick]
		free = append(free[:pick], free[pick+1:]...)
	}
}

// ResolveSuecaBotTiers freezes bot seats before play and attribution. Trusted
// explicit overrides preserve historical and lab tiers, including repeated h0.
func (r *Room) ResolveSuecaBotTiers(seats []int, overrides []string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.game != protocol.GameSueca {
		return nil
	}
	if len(r.botTiers) < len(r.seats) {
		tiers := make([]string, len(r.seats))
		copy(tiers, r.botTiers)
		r.botTiers = tiers
	}
	if len(overrides) == len(r.seats) {
		for _, seat := range seats {
			if seat >= 0 && seat < len(r.seats) {
				tier := overrides[seat]
				if tier == "" {
					tier = "h0"
				}
				r.botTiers[seat] = tier
			}
		}
	} else {
		for _, seat := range seats {
			r.resolveSuecaBotTierLocked(seat)
		}
	}
	return append([]string(nil), r.botTiers...)
}

func (r *Room) resolveSuecaBotTierLocked(seat int) {
	if r.game != protocol.GameSueca || seat < 0 || seat >= len(r.seats) {
		return
	}
	if len(r.botTiers) < len(r.seats) {
		tiers := make([]string, len(r.seats))
		copy(tiers, r.botTiers)
		r.botTiers = tiers
	}
	if r.botTiers[seat] != "" {
		return
	}
	for _, tier := range BotTierPool(r.game) {
		if !r.tierTakenLocked(seat, tier) {
			r.botTiers[seat] = tier
			return
		}
	}
}

// SetSeatMode changes only an empty seat's human/bot reservation.
func (r *Room) SetSeatMode(host, seat int, mode, difficulty string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.hostOnlyLocked(host); err != nil {
		return err
	}
	if seat < 0 || seat >= len(r.seats) || (mode != "human" && mode != "bot") {
		return lobbyError(protocol.ErrCodeIllegal)
	}
	if r.seats[seat].State != SeatGone {
		return lobbyError(protocol.ErrCodeSeatNotEmpty)
	}
	if mode == "bot" {
		if !r.validBotDifficultyLocked(difficulty) {
			return lobbyError(protocol.ErrCodeIllegal)
		}
		if r.tierTakenLocked(seat, difficulty) {
			return lobbyError(protocol.ErrCodeIllegal)
		}
		r.botSlots[seat] = true
		if difficulty != "" {
			r.botTiers[seat] = difficulty
		}
		return nil
	}
	if difficulty != "" && !r.validBotDifficultyLocked(difficulty) {
		return lobbyError(protocol.ErrCodeIllegal)
	}
	r.botSlots[seat] = false
	r.botTiers[seat] = ""
	return nil
}

// StartLobby freezes the roster atomically against joins. The transport holds
// LockLobby until Begin has dealt, so a losing join cannot claim a bot's cards.
func (r *Room) StartLobby(host int, fillBots bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.hostOnlyLocked(host); err != nil {
		return err
	}
	return r.startLobbyLocked(fillBots)
}

// StartTableWithoutHost starts an explicit waiting table without host authority.
// Callers must hold LockLobby until the session has dealt.
func (r *Room) StartTableWithoutHost(fillBots bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.waiting || r.started {
		return lobbyError(protocol.ErrCodePhasePlaying)
	}
	return r.startLobbyLocked(fillBots)
}

func (r *Room) startLobbyLocked(fillBots bool) error {
	for i, seat := range r.seats {
		if seat.State == SeatGone && !r.botSlots[i] && !fillBots {
			return lobbyError(protocol.ErrCodeSeatsNotFilled)
		}
	}
	// Distinct explicit tiers are re-checked here so a restored or hand-built
	// plan can never start with a repeat (#437).
	if DistinctBotsRequired(r.game) {
		seen := map[string]bool{}
		for _, tier := range r.botTiers {
			if tier != "" && (seen[tier] || !r.validBotDifficultyLocked(tier)) {
				return lobbyError(protocol.ErrCodeIllegal)
			}
			seen[tier] = true
		}
	}
	var open []int
	for i, seat := range r.seats {
		if seat.State == SeatGone && r.botTiers[i] == "" {
			open = append(open, i)
		}
	}
	r.fillOpenBotTiersLocked(open)
	r.started = true
	for i, seat := range r.seats {
		if seat.State == SeatGone {
			seat.State = SeatBot
		}
		r.botSlots[i] = false
	}
	return nil
}

// WaitingSummary returns a public row only for an explicit, unstarted table.
// Its sequence is the opaque cursor; creation time is not used for ordering.
func (r *Room) WaitingSummary() (protocol.RoomSummary, string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	row := protocol.RoomSummary{Code: r.Code, Game: r.game, Stage: gamestage.ForGame(r.game), Name: r.name, Total: len(r.seats), Created: r.created}
	row.Participants = r.rosterLocked()
	for _, seat := range row.Participants {
		if seat.Difficulty != "" {
			found := false
			for _, tier := range row.Difficulties {
				found = found || tier == seat.Difficulty
			}
			if !found {
				row.Difficulties = append(row.Difficulties, seat.Difficulty)
			}
		}
	}
	if len(row.Difficulties) == 1 {
		row.Difficulty = row.Difficulties[0]
	}
	for _, seat := range r.seats {
		if seat.occupied() {
			row.Used++
		}
	}
	return row, strconv.FormatUint(r.sequence, 10), r.waiting && !r.started && !r.private
}
