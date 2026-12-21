package hub

import "cardmaster-local/server/protocol"

func (r *Room) botTierLocked(seat int) string {
	if seat < len(r.botTiers) && r.botTiers[seat] != "" {
		return r.botTiers[seat]
	}
	if r.game == protocol.GameKing && !r.started {
		return "h1"
	}
	return "h0"
}

// ResolveKingBotTier persists a new implicit seat or rescue before publication.
// Explicit historical tiers remain unchanged.
func (r *Room) ResolveKingBotTier(seat int, tier string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.resolveKingBotTierLocked(seat, tier)
}

func (r *Room) resolveKingBotTierLocked(seat int, tier string) string {
	if seat < 0 || seat >= len(r.seats) || r.game != protocol.GameKing {
		return tier
	}
	if len(r.botTiers) < len(r.seats) {
		tiers := make([]string, len(r.seats))
		copy(tiers, r.botTiers)
		r.botTiers = tiers
	}
	if tier == "" {
		tier = r.botTiers[seat]
	}
	if tier == "" {
		used := map[string]bool{}
		for i, t := range r.botTiers {
			if i != seat && t != "" {
				used[t] = true
			}
		}
		for _, t := range BotTierPool(r.game) {
			if !used[t] {
				tier = t
				break
			}
		}
	}
	r.botTiers[seat] = tier
	return tier
}
