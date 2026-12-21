package bridge

import (
	"math/rand"
	"strings"
	"testing"
)

// claimRound builds a round with `leader` on lead and each seat holding the
// given space-separated cards; every other card is spent in fake completed
// tricks of one suit each (so they disclose no voids). Hand sizes must make
// every suit's spent count a multiple of four.
func claimRound(t *testing.T, trump Suit, declarer, leader Player, hands [4]string) *Round {
	t.Helper()
	var held [52]bool
	var h [4][]Card
	for p, s := range hands {
		for _, tok := range strings.Fields(s) {
			c, err := ParseCard(tok)
			if err != nil {
				t.Fatal(err)
			}
			held[c] = true
			h[p] = append(h[p], c)
		}
	}
	r := &Round{contract: Contract{Level: 3, Suit: trump, Declarer: declarer, Dummy: declarer.Partner()}, hands: h}
	r.cur = Trick{Leader: leader}
	for s := 0; s < 4; s++ {
		var spent []Card
		for k := 0; k < 13; k++ {
			if c := Card(s*13 + k); !held[c] {
				spent = append(spent, c)
			}
		}
		if len(spent)%4 != 0 {
			t.Fatalf("suit %d spent count %d not a multiple of 4", s, len(spent))
		}
		for i := 0; i < len(spent); i += 4 {
			r.done = append(r.done, Trick{Leader: leader, Cards: spent[i : i+4], Winner: leader})
		}
	}
	return r
}

func TestSettleClaimRules(t *testing.T) {
	b := Deal(7, 0)
	con := Contract{Level: 1, Suit: NoTrump, Declarer: South, Dummy: North}
	r := NewRound(b, con)
	if err := r.SettleClaim(South, 13); err == nil {
		t.Fatal("claim before the opening lead must fail")
	}
	if err := r.Play(r.Legal()[0]); err != nil {
		t.Fatal(err)
	}
	if err := r.SettleClaim(North, 1); err == nil {
		t.Fatal("dummy may not claim")
	}
	if err := r.SettleClaim(South, 14); err == nil {
		t.Fatal("claim above remaining must fail")
	}
	if err := r.SettleClaim(South, -1); err == nil {
		t.Fatal("negative claim must fail")
	}
	if err := r.SettleClaim(South, 9); err != nil {
		t.Fatal(err)
	}
	if !r.Finished() || !r.Claimed() || r.Tricks() != 9 || r.TricksWon(East) != 4 {
		t.Fatalf("claim not settled: tricks=%d ew=%d", r.Tricks(), r.TricksWon(East))
	}
	if _, ok := r.Result(); !ok {
		t.Fatal("claimed round must score")
	}
	if err := r.Play(Card(0)); err == nil {
		t.Fatal("no play after a settled claim")
	}
	if err := r.SettleClaim(South, 0); err == nil {
		t.Fatal("no second claim")
	}
	// Defender claim credits the defending side.
	d := NewRound(b, con)
	_ = d.Play(d.Legal()[0])
	if err := d.SettleClaim(West, 12); err != nil {
		t.Fatal(err)
	}
	if d.TricksWon(West) != 12 || d.Tricks() != 0+1*0+d.TricksWon(South) {
		t.Fatalf("defender claim miscounted")
	}
}

func TestVerifyPublicClaimScenarios(t *testing.T) {
	hands := [4]string{
		0: "",
		1: "",
		2: "AS KS AH",
		3: "",
	}
	hands[North] = "QS JS KH"
	hands[West] = "2S 2H 3H"
	hands[East] = "4H 2D 2C"
	nt := claimRound(t, NoTrump, South, South, hands)
	if !VerifyPublicClaim(nt, South, 3) {
		t.Fatal("three top winners in notrump must be accepted")
	}
	if VerifyPublicClaim(nt, East, 3) {
		t.Fatal("a defender cannot claim tricks that are not provable")
	}
	if !VerifyPublicClaim(nt, East, 0) || !VerifyPublicClaim(nt, West, 0) {
		t.Fatal("a concession is always acceptable")
	}
	if VerifyPublicClaim(nt, North, 1) {
		t.Fatal("dummy may not claim")
	}
	if VerifyPublicClaim(nt, South, 4) {
		t.Fatal("claim above remaining")
	}
	suit := claimRound(t, Hearts, South, South, hands)
	if VerifyPublicClaim(suit, South, 3) {
		t.Fatal("an outstanding trump can ruff a winner: claim must be rejected")
	}
	if !VerifyPublicClaim(suit, South, 1) {
		t.Fatal("the master trump is one guaranteed trick")
	}
}

// ddValue is the true double-dummy number of further tricks for claimer's side.
func ddValue(r *Round, claimer Player) int {
	if r.Finished() {
		return 0
	}
	turn := r.Turn()
	maximise := turn.SameSide(claimer)
	if turn == r.contract.Dummy {
		maximise = r.contract.Declarer.SameSide(claimer)
	}
	best := 99
	if maximise {
		best = -1
	}
	for _, c := range r.Legal() {
		n := cloneRound(r)
		before := n.TricksWon(claimer)
		if err := n.Play(c); err != nil {
			panic(err)
		}
		got := n.TricksWon(claimer) - before + ddValue(n, claimer)
		if maximise && got > best || !maximise && got < best {
			best = got
		}
	}
	return best
}

func cloneRound(r *Round) *Round {
	n := *r
	for p := range r.hands {
		n.hands[p] = append([]Card(nil), r.hands[p]...)
	}
	n.done = append([]Trick(nil), r.done...)
	n.cur.Cards = append([]Card(nil), r.cur.Cards...)
	return &n
}

// TestVerifyPublicClaimSound plays random boards to the endgame and checks the
// verifier never accepts more than the real double-dummy value (it may accept
// less), and that the verdict ignores the hidden hands entirely.
func TestVerifyPublicClaimSound(t *testing.T) {
	rng := rand.New(rand.NewSource(413))
	accepted := 0
	for i := 0; i < 60; i++ {
		b := Deal(int64(i), i%16)
		trump := Suit(rng.Intn(5))
		decl := Player(rng.Intn(4))
		r := NewRound(b, Contract{Level: 1, Suit: trump, Declarer: decl, Dummy: decl.Partner()})
		stop := 3 + rng.Intn(2)
		for len(r.hands[0]) > stop || r.cur.Cards != nil && len(r.cur.Cards) > 0 {
			l := r.Legal()
			if err := r.Play(l[rng.Intn(len(l))]); err != nil {
				t.Fatal(err)
			}
		}
		for p := Player(0); p < 4; p++ {
			if p == r.contract.Dummy {
				continue
			}
			dd := ddValue(r, p)
			proven, ok := provenTricks(r, p)
			if !ok {
				continue
			}
			for k := 1; k <= r.Remaining(); k++ {
				if !VerifyPublicClaim(r, p, k) {
					if k <= proven {
						t.Fatalf("verify/proven disagree")
					}
					continue
				}
				accepted++
				if k > dd {
					t.Fatalf("board %d claimer %s accepted %d but double-dummy is %d; trump %v decl %s turn %s hands %v cur %v done %v", i, p, k, dd, trump, decl, r.Turn(), r.hands, r.cur.Cards, r.done)
				}
				// Hidden-hand independence: swap the opponents' unseen cards.
				x := cloneRound(r)
				swapUnseen(x, p, rng)
				if !VerifyPublicClaim(x, p, k) {
					t.Fatalf("verdict depends on hidden hands (board %d)", i)
				}
			}
		}
	}
	if accepted == 0 {
		t.Fatal("verifier never accepted anything: test is vacuous")
	}
}

// swapUnseen reshuffles the cards of the two seats whose hands are not public
// to claimer, keeping hand sizes and (by only swapping same-suit cards) voids.
func swapUnseen(r *Round, claimer Player, rng *rand.Rand) {
	var hidden []Player
	for p := Player(0); p < 4; p++ {
		if p != claimer && p != r.contract.Dummy {
			hidden = append(hidden, p)
		}
	}
	a, b := hidden[0], hidden[1]
	for _, x := range r.hands[a] {
		for j, y := range r.hands[b] {
			if x.Suit() == y.Suit() && rng.Intn(2) == 0 {
				for i, z := range r.hands[a] {
					if z == x {
						r.hands[a][i] = y
					}
				}
				r.hands[b][j] = x
				break
			}
		}
	}
}
