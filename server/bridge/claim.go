package bridge

import (
	"fmt"
	"math/bits"
)

// claimNodeBudget bounds the public verifier's search; a claim whose proof does
// not fit is simply "not proven" and rejected, never guessed.
const claimNodeBudget = 400_000

// SettleClaim ends the board on a claim (WBF Laws 68-71) once the opponents
// have agreed to it: the claimer's side takes claimedTricks of the tricks still
// to be played and the other side takes the rest. It is valid only after the
// opening lead (dummy exposed), never by dummy, and for 0..remaining tricks
// (0 is a concession). Afterwards Finished reports true and Result scores the
// board through the ordinary Score path.
func (r *Round) SettleClaim(claimer Player, claimedTricks int) error {
	if r.Finished() {
		return fmt.Errorf("bridge: the board is already finished")
	}
	if _, ok := r.DummyReveal(); !ok {
		return fmt.Errorf("bridge: no claim before the opening lead")
	}
	if claimer > West {
		return fmt.Errorf("bridge: invalid claimer %d", claimer)
	}
	if claimer == r.contract.Dummy {
		return fmt.Errorf("bridge: dummy may not claim")
	}
	remaining := 13 - len(r.done)
	if claimedTricks < 0 || claimedTricks > remaining {
		return fmt.Errorf("bridge: claim of %d tricks outside 0..%d", claimedTricks, remaining)
	}
	mine, other := 0, 1
	if !claimer.NS() {
		mine, other = 1, 0
	}
	r.won[mine] += claimedTricks
	r.won[other] += remaining - claimedTricks
	r.claimed = true
	return nil
}

// Claimed reports whether the board ended on an accepted claim.
func (r *Round) Claimed() bool { return r.claimed }

// Remaining is the number of tricks still to be decided, the one in progress
// included.
func (r *Round) Remaining() int { return 13 - len(r.done) }

// claimKey is the comparable memo key of one search position.
type claimKey struct {
	hands  [4]uint64
	pool   uint64
	voids  uint16
	trick  [4]int8
	tn     uint8
	leader uint8
	n      [4]int8
}

type claimVerifier struct {
	trump   Suit
	claimer Player
	known   [4]bool // seat's cards are public (claimer, dummy, declarer side)
	ours    [4]bool // seat plays for the claimer: the claimer picks its cards
	unk     [2]Player
	memo    map[claimKey]int8
	nodes   int
	aborted bool
}

// VerifyPublicClaim reports whether the claim of claimedTricks more tricks by
// claimer's side is provable from PUBLIC information alone: the claimer's own
// hand, the exposed dummy, the completed tricks, the trick in progress and the
// voids those plays disclose. The opponents' unseen cards are never read; the
// check holds only if the claim comes true for EVERY placement of them that is
// consistent with the public play, against every legal defence, with the
// claimer unable to rely on a hidden partner (Law 70D2: a defender's partner
// is played as an adversary). A claim of 0 tricks is a concession and is always
// acceptable. An unproven claim is rejected, never guessed.
func VerifyPublicClaim(r *Round, claimer Player, claimedTricks int) bool {
	if r == nil || r.Finished() || claimer > West || claimer == r.contract.Dummy {
		return false
	}
	if _, ok := r.DummyReveal(); !ok {
		return false
	}
	if claimedTricks < 0 || claimedTricks > r.Remaining() {
		return false
	}
	if claimedTricks == 0 {
		return true
	}
	got, ok := provenTricks(r, claimer)
	return ok && got >= claimedTricks
}

// provenTricks is the number of further tricks the claimer's side can force
// whatever the unseen cards and the defence, from public information only.
// ok is false when the position cannot be analysed (the caller rejects).
func provenTricks(r *Round, claimer Player) (int, bool) {
	dr, _ := r.DummyReveal()
	remaining := r.Remaining()
	v := &claimVerifier{trump: r.contract.Suit, claimer: claimer, memo: map[claimKey]int8{}}
	var st claimKey
	var seen uint64
	known := []Player{claimer, r.contract.Dummy}
	if claimer == r.contract.Declarer {
		v.ours[claimer], v.ours[dr.Dummy] = true, true
	} else {
		v.ours[claimer] = true
	}
	for _, p := range known {
		v.known[p] = true
		for _, c := range r.Hand(p) {
			st.hands[p] |= 1 << c
			seen |= 1 << c
		}
	}
	for _, t := range r.CompletedTricks() {
		led := t.Cards[0].Suit()
		for i, c := range t.Cards {
			seen |= 1 << c
			if c.Suit() != led {
				st.voids |= 1 << (uint(Player((int(t.Leader)+i)%4))*4 + uint(led))
			}
		}
	}
	cur := r.CurrentTrick()
	for i := range st.trick {
		st.trick[i] = -1
	}
	for i, c := range cur.Cards {
		seen |= 1 << c
		st.trick[i] = int8(c)
		if c.Suit() != cur.Cards[0].Suit() {
			st.voids |= 1 << (uint(Player((int(cur.Leader)+i)%4))*4 + uint(cur.Cards[0].Suit()))
		}
	}
	st.tn, st.leader = uint8(len(cur.Cards)), uint8(cur.Leader)
	st.pool = (uint64(1)<<52 - 1) &^ seen
	u := 0
	for p := Player(0); p < 4; p++ {
		if v.known[p] {
			continue
		}
		if u >= 2 {
			return 0, false
		}
		v.unk[u] = p
		u++
		n := remaining
		if (int(p)-int(cur.Leader)+4)%4 < len(cur.Cards) {
			n--
		}
		st.n[p] = int8(n)
	}
	if u != 2 || bits.OnesCount64(st.pool) != int(st.n[v.unk[0]])+int(st.n[v.unk[1]]) {
		return 0, false
	}
	if !v.feasible(st.pool, st.voids, st.n) {
		return 0, false
	}
	got := v.value(st)
	return got, !v.aborted
}

// feasible reports whether the unseen cards can still be dealt to the two
// unseen hands given their sizes and the voids already disclosed.
func (v *claimVerifier) feasible(pool uint64, voids uint16, n [4]int8) bool {
	a, b := v.unk[0], v.unk[1]
	var forcedA, forcedB int8
	for rest := pool; rest != 0; rest &= rest - 1 {
		c := Card(bits.TrailingZeros64(rest))
		s := uint(c.Suit())
		okA := voids&(1<<(uint(a)*4+s)) == 0
		okB := voids&(1<<(uint(b)*4+s)) == 0
		switch {
		case !okA && !okB:
			return false
		case !okB:
			forcedA++
		case !okA:
			forcedB++
		}
	}
	return forcedA <= n[a] && forcedB <= n[b]
}

// value is the most tricks the claimer's side can still force from st: the
// claimer's seats maximise, every other seat (the opponents, and a defender's
// own hidden partner, Law 70D2) minimises.
func (v *claimVerifier) value(st claimKey) int {
	if st.tn == 0 && st.pool == 0 && st.hands == [4]uint64{} {
		return 0
	}
	if r, ok := v.memo[st]; ok {
		return int(r)
	}
	v.nodes++
	if v.nodes > claimNodeBudget {
		v.aborted = true
		return 0
	}
	seat := Player((int(st.leader) + int(st.tn)) % 4)
	maximise := v.ours[seat]
	best := 99
	if maximise {
		best = -1
	}
	v.options(st, seat, v.duplicates(st), func(next claimKey) {
		if v.aborted {
			return
		}
		got := v.settle(next)
		if maximise && got > best || !maximise && got < best {
			best = got
		}
	})
	if best == 99 || best == -1 {
		best = 0
	}
	if !v.aborted {
		v.memo[st] = int8(best)
	}
	return best
}

// settle values a position right after a card was played: a completed trick
// is awarded to its winner before the search goes on.
func (v *claimVerifier) settle(st claimKey) int {
	if st.tn < 4 {
		return v.value(st)
	}
	led := Card(st.trick[0]).Suit()
	best := 0
	for i := 1; i < 4; i++ {
		if beats(Card(st.trick[i]), Card(st.trick[best]), led, v.trump) {
			best = i
		}
	}
	winner := Player((int(st.leader) + best) % 4)
	st.trick = [4]int8{-1, -1, -1, -1}
	st.tn, st.leader = 0, uint8(winner)
	gain := 0
	if v.claimerSide(winner) {
		gain = 1
	}
	return gain + v.value(st)
}

func (v *claimVerifier) claimerSide(p Player) bool { return p.SameSide(v.claimer) }

// duplicates marks cards equivalent to a lower neighbour: runs of consecutive
// unplayed cards of one suit held by the same known hand.
func (v *claimVerifier) duplicates(st claimKey) uint64 {
	var dup, onTable uint64
	for i := 0; i < int(st.tn); i++ {
		onTable |= 1 << uint(st.trick[i])
	}
	for s := 0; s < 4; s++ {
		prev := -1
		for rank := 0; rank < 13; rank++ {
			bit := uint64(1) << uint(s*13+rank)
			owner := -1
			switch {
			case st.pool&bit != 0:
				// Unseen cards are never merged: two adjacent ones may sit
				// in different hidden hands, and the defence may use that.
				owner = 200 + s*13 + rank
			case onTable&bit != 0:
				owner = 100 + rank // a card on the table is never a duplicate
			default:
				for p := 0; p < 4; p++ {
					if st.hands[p]&bit != 0 {
						owner = p
					}
				}
			}
			if owner < 0 {
				continue
			}
			if owner == prev {
				dup |= bit
			}
			prev = owner
		}
	}
	return dup
}

// options enumerates the legal plays of seat from st and hands each resulting
// position to try. Unseen hands are dealt lazily: a card is taken from the
// unseen pool only when that seat plays it, subject to disclosed voids.
func (v *claimVerifier) options(st claimKey, seat Player, dup uint64, try func(claimKey)) {
	led := Suit(255)
	if st.tn > 0 {
		led = Card(st.trick[0]).Suit()
	}
	if v.known[seat] {
		cand := st.hands[seat]
		if led != 255 {
			if follow := cand & suitMask(led); follow != 0 {
				cand = follow
			}
		}
		for rest := cand &^ dup; rest != 0; rest &= rest - 1 {
			c := Card(bits.TrailingZeros64(rest))
			next := st
			next.hands[seat] &^= 1 << c
			next.trick[next.tn] = int8(c)
			next.tn++
			try(next)
		}
		return
	}
	for rest := st.pool &^ dup; rest != 0; rest &= rest - 1 {
		c := Card(bits.TrailingZeros64(rest))
		if st.voids&(1<<(uint(seat)*4+uint(c.Suit()))) != 0 {
			continue // the hand is already known to be void here
		}
		next := st
		next.pool &^= 1 << c
		next.n[seat]--
		if led != 255 && c.Suit() != led {
			next.voids |= 1 << (uint(seat)*4 + uint(led)) // a discard proves a void
		}
		if next.n[seat] < 0 || !v.feasible(next.pool, next.voids, next.n) {
			continue
		}
		next.trick[next.tn] = int8(c)
		next.tn++
		try(next)
	}
}

func suitMask(s Suit) uint64 { return (uint64(1)<<13 - 1) << (uint(s) * 13) }
