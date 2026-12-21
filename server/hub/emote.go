package hub

import (
	"time"

	"cardmaster-local/server/protocol"
)

// SendEmote broadcasts transient presentation only. The per-seat clock lives
// outside the plugin and Session and survives socket resume. Invalid codes and
// rate-limited sends have no effects, not even an error frame.
func (r *Room) SendEmote(seat *Seat, code string, now time.Time) (bool, error) {
	if !protocol.ValidEmote(code) {
		return false, nil
	}
	r.mu.Lock()
	current := r.resolveLocked(seat)
	if current != seat || current == nil || current.State != SeatConnected ||
		(!current.lastEmote.IsZero() && now.Sub(current.lastEmote) < time.Second) {
		r.mu.Unlock()
		return false, nil
	}
	current.lastEmote = now
	index := current.Index
	r.mu.Unlock()
	return true, r.Broadcast(protocol.Emote{Seat: index, Emote: code})
}
