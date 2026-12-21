package bridge

import (
	"math/rand"
	"sort"
)

// Board is one Bridge deal: its number, dealer, vulnerability and the
// four 13-card hands (indexed by Player). Hands are sorted ascending by Card.
type Board struct {
	Number int // 1-based board number (boardIndex+1)
	Dealer Player
	Vul    Vul
	Hands  [4][13]Card
}

// vulMap is the standard WBF 16-board vulnerability cycle (board 1..16).
// The dealer cycles N,E,S,W with the board number.
//
// See docs/rules-bridge-v1.md §3: none-vulnerable boards are 1, 8, 11, 14;
// board 15 is N-S vulnerable. The standard map is pinned by tests.
var vulMap = [16]Vul{
	VulNone, VulNS, VulEW, VulAll,
	VulNS, VulEW, VulAll, VulNone,
	VulEW, VulAll, VulNone, VulNS,
	VulAll, VulNone, VulNS, VulEW,
}

// DealerFor returns the dealer of the 0-based board index (N,E,S,W cycle).
func DealerFor(boardIndex int) Player { return Player(mod(boardIndex, 4)) }

// VulFor returns the vulnerability of the 0-based board index (16-board cycle).
func VulFor(boardIndex int) Vul { return vulMap[mod(boardIndex, 16)] }

func mod(a, n int) int { return ((a % n) + n) % n }

// RandomBoard draws a fresh deal seed from the session's random stream.
func RandomBoard(r *rand.Rand, boardIndex int) Board {
	return Deal(r.Int63(), boardIndex)
}

// rng is SplitMix64 (Steele, Lea, Flood): a tiny, fully specified generator,
// so a (seed, boardIndex) pair yields the same deal on every platform and Go
// version (math/rand makes no such promise).
type rng struct{ s uint64 }

func (r *rng) next() uint64 {
	r.s += 0x9E3779B97F4A7C15
	z := r.s
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}

// below returns a uniform integer in [0,n) by rejection sampling (no modulo bias).
func (r *rng) below(n uint64) uint64 {
	limit := ^uint64(0) - (^uint64(0) % n) // largest multiple of n that fits
	for {
		v := r.next()
		if v < limit {
			return v % n
		}
	}
}

// Deal builds board boardIndex (0-based) of the deal stream identified by seed.
//
// RNG: SplitMix64 seeded with uint64(seed) mixed with the board index
// (state = uint64(seed) ^ splitmix(uint64(boardIndex))), then a Fisher-Yates
// shuffle of the 52 cards in encoding order using unbiased bounded draws.
// Cards 0-12 go to North, 13-25 East, 26-38 South, 39-51 West. Dealer and
// vulnerability come from the board index, not the seed.
func Deal(seed int64, boardIndex int) Board {
	mix := rng{s: uint64(int64(boardIndex))}
	r := rng{s: uint64(seed) ^ mix.next()}
	var deck [52]Card
	for i := range deck {
		deck[i] = Card(i)
	}
	for i := 51; i > 0; i-- {
		j := int(r.below(uint64(i + 1)))
		deck[i], deck[j] = deck[j], deck[i]
	}
	b := Board{Number: boardIndex + 1, Dealer: DealerFor(boardIndex), Vul: VulFor(boardIndex)}
	for p := 0; p < 4; p++ {
		copy(b.Hands[p][:], deck[p*13:(p+1)*13])
		h := b.Hands[p][:]
		sort.Slice(h, func(i, j int) bool { return h[i] < h[j] })
	}
	return b
}
