package sueca

import "math/bits"

const astrsWindow int32 = 1000001
const (
	astrsExact uint8 = iota + 1
	astrsLower
	astrsUpper
)

type astrsEntry struct {
	key        suecaState
	value      int32
	kind, move uint8
}

// astrsWork is decision-local. A zero limit means no nodes are available.
type astrsWork struct {
	tt           [4096]astrsEntry
	nodes, limit uint64
	policyRows   [40]uint16
	ddComplete   bool
	softWeights  bool
	weights      [256]uint16
}

func astrsHash(s *suecaState) uint64 {
	h := uint64(0x9e3779b97f4a7c15)
	mix := func(x uint64) { h ^= x + 0x9e3779b97f4a7c15 + (h << 6) + (h >> 2) }
	for _, x := range s.hand {
		mix(x)
	}
	mix(s.played)
	mix(uint64(s.table[0]) | uint64(s.table[1])<<8 | uint64(s.table[2])<<16 | uint64(s.table[3])<<24)
	mix(uint64(s.pts[0]) | uint64(s.pts[1])<<8 | uint64(s.won[0])<<16 | uint64(s.won[1])<<24 | uint64(s.turn)<<32 | uint64(s.n)<<40)
	return h
}

// astrsBounds considers a superset of feasible final awards; the open pot is
// unbanked and so is included in the points not yet assigned to either team.
func astrsBounds(s *suecaState) (int32, int32) {
	lo, hi := astrsWindow, -astrsWindow
	add := func(a, b int) {
		v := astrsEquity[int(s.risks[0])+a][int(s.risks[1])+b][1-(s.dealer&1)]
		if v < lo {
			lo = v
		}
		if v > hi {
			hi = v
		}
	}
	if s.pts[0] <= 60 && s.pts[1] <= 60 {
		add(0, 0)
	}
	if s.pts[0] <= 90 && s.pts[1] <= 59 {
		add(1, 0)
	}
	if s.pts[1] <= 29 {
		add(2, 0)
	}
	if s.won[1] == 0 {
		add(4, 0)
	}
	if s.pts[1] <= 90 && s.pts[0] <= 59 {
		add(0, 1)
	}
	if s.pts[0] <= 29 {
		add(0, 2)
	}
	if s.won[0] == 0 {
		add(0, 4)
	}
	return lo, hi
}

// astrsEquivalent is deliberately conservative: even intervening ranks in the
// same hand prevent a merge, and the exposed card is never merged.
func astrsEquivalent(s *suecaState, a, b uint8) bool {
	if a/10 != b/10 || astrsPoints[a%10] != astrsPoints[b%10] || a == s.turned || b == s.turned {
		return false
	}
	if a > b {
		a, b = b, a
	}
	var live uint64
	for _, hand := range s.hand {
		live |= hand
	}
	for i := uint8(0); i < s.n; i++ {
		live |= uint64(1) << s.table[i]
	}
	between := ((uint64(1) << b) - 1) &^ ((uint64(1) << (a + 1)) - 1)
	return live&between == 0
}

// solve returns a team-zero value or incomplete if its deterministic node
// budget is exhausted. TT entries contain only fully searched results/bounds.
func solve(s suecaState, alpha, beta int32, w *astrsWork) (int32, bool) {
	if w.nodes >= w.limit {
		return 0, false
	}
	w.nodes++
	if s.won[0]+s.won[1] == 10 {
		return astrsHandEquity(&s), true
	}
	origA, origB := alpha, beta
	entry := &w.tt[astrsHash(&s)&4095]
	ttMove := uint8(40)
	if entry.kind != 0 && entry.key == s {
		ttMove = entry.move
		switch entry.kind {
		case astrsExact:
			return entry.value, true
		case astrsLower:
			if entry.value > alpha {
				alpha = entry.value
			}
		case astrsUpper:
			if entry.value < beta {
				beta = entry.value
			}
		}
		if alpha >= beta {
			return entry.value, true
		}
	}
	lo, hi := astrsBounds(&s)
	if lo == hi {
		*entry = astrsEntry{key: s, value: lo, kind: astrsExact}
		return lo, true
	}
	if lo >= beta {
		*entry = astrsEntry{key: s, value: lo, kind: astrsLower}
		return lo, true
	}
	if hi <= alpha {
		*entry = astrsEntry{key: s, value: hi, kind: astrsUpper}
		return hi, true
	}
	led := uint8(4)
	if s.n > 0 {
		led = s.table[0] / 10
	}
	moves := legalMask(s.hand[s.turn], led)
	value := -astrsWindow
	if s.turn&1 != 0 {
		value = astrsWindow
	}
	best := uint8(40)
	previous := uint8(40)
	for moves != 0 {
		id := uint8(bits.TrailingZeros64(moves))
		if ttMove < 40 && moves&(uint64(1)<<ttMove) != 0 {
			id = ttMove
		}
		ttMove = 40
		moves &^= uint64(1) << id
		if previous < 40 && astrsEquivalent(&s, previous, id) {
			continue
		}
		previous = id
		child := s
		child.play(id)
		v, complete := solve(child, alpha, beta, w)
		if !complete {
			return 0, false
		}
		if (s.turn&1 == 0 && v > value) || (s.turn&1 != 0 && v < value) {
			value, best = v, id
		}
		if s.turn&1 == 0 {
			if value > alpha {
				alpha = value
			}
		} else if value < beta {
			beta = value
		}
		if alpha >= beta {
			break
		}
	}
	kind := astrsExact
	if value <= origA {
		kind = astrsUpper
	} else if value >= origB {
		kind = astrsLower
	}
	*entry = astrsEntry{key: s, value: value, kind: kind, move: best}
	return value, true
}
