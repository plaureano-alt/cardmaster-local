package king

import "math/bits"

// orlaOutcome is the complete four-seat terminal score vector.
type orlaOutcome [4]int16

type orlaEntry struct {
	key        orlaState
	value      orlaOutcome
	generation uint32
}

// orlaSearch uses a bounded, direct-mapped, full-key-verified exact cache.
type orlaSearch struct {
	seed       int64
	table      [4096]orlaEntry
	generation uint32
	expansions int
	cap        int              // zero selects the standard 32k cap; never exceeds 96k
	allowSix   bool             // caller explicitly opts into a small or forced R=6 tail
	disableTT  bool             // exhaustive reference/checking mode
	utility    *orlaObservation // immutable match context for this solve, if available
}

func orlaHash(s orlaState) uint64 {
	h := uint64(1469598103934665603)
	mix := func(x uint64) { h = (h ^ x) * 1099511628211 }
	for _, hand := range s.hands {
		mix(hand)
	}
	for _, c := range s.trick {
		mix(uint64(c))
	}
	mix(uint64(s.length) | uint64(s.leader)<<8 | uint64(s.completed)<<16 | uint64(s.trump)<<24)
	mix(uint64(s.opener) | uint64(s.declarer)<<8 | uint64(s.buyer)<<16 | uint64(s.owner)<<24 | uint64(uint16(s.price))<<32)
	if s.hasAward {
		mix(1)
	}
	mix(s.penalties)
	mix(s.played)
	for _, voids := range s.voids {
		mix(uint64(voids))
	}
	for _, score := range s.scores {
		mix(uint64(uint16(score)))
	}
	for i := 0; i < len(s.kind); i++ {
		mix(uint64(s.kind[i]))
	}
	return h
}

// solve discards every partial result on exhaustion. Canonical ascending card
// order breaks ties regardless of traversal and cache hits.
func (q *orlaSearch) solve(s orlaState) (orlaOutcome, bool) {
	for _, hand := range s.hands {
		n := bits.OnesCount64(hand)
		if n > 6 || n == 6 && !q.allowSix {
			return orlaOutcome{}, false
		}
	}
	q.generation++
	if q.generation == 0 {
		q.table = [4096]orlaEntry{}
		q.generation = 1
	}
	q.expansions = 0
	limit := q.cap
	if limit <= 0 {
		limit = 32000
	}
	if limit > 96000 {
		limit = 96000
	}
	result, ok := q.visit(s, limit)
	if !ok {
		return orlaOutcome{}, false
	}
	return result, true
}

func (q *orlaSearch) visit(s orlaState, limit int) (orlaOutcome, bool) {
	if s.terminal() {
		return orlaOutcome(s.scores), true
	}
	entry := &q.table[orlaHash(s)%uint64(len(q.table))]
	if !q.disableTT && entry.generation == q.generation && entry.key == s {
		return entry.value, true
	}
	if q.expansions >= limit {
		return orlaOutcome{}, false
	}
	q.expansions++
	moves := s.legal()
	if moves == 0 {
		return orlaOutcome{}, false
	}
	actor := (s.leader + s.length) % 4
	var best orlaOutcome
	found := false
	for moves != 0 {
		card := uint8(bits.TrailingZeros64(moves))
		moves &= moves - 1
		value, ok := q.visit(s.after(card), limit)
		if !ok {
			return orlaOutcome{}, false
		}
		better := value[actor] > best[actor]
		if found && q.utility != nil {
			better = orlaUtility(q.utility, value, int(actor)) > orlaUtility(q.utility, best, int(actor))
		}
		if !found || better {
			best, found = value, true
		}
	}
	if !q.disableTT {
		*entry = orlaEntry{key: s, value: best, generation: q.generation}
	}
	return best, true
}
