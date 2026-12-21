package bridge

import (
	"math/rand"
	"reflect"
	"testing"

	"cardmaster-local/server/plugin"
)

func TestBBOAdditionalForcingAndSlamReplies(t *testing.T) {
	for _, tc := range []struct{ name, hand, calls, want, id string }{
		{"2NT Stayman denies", "AS KS 8S 4S KH JH 6H KD QD 5D AC 9C 3C", "2NT P 3C P", "3S", "stayman"},
		{"2NT transfer complete", "AS KS 8S 4S KH JH 6H KD QD 5D AC 9C 3C", "2NT P 3D P", "3H", "jacoby-transfer"},
		{"2NT Texas complete", "AS KS 8S 4S KH JH 6H KD QD 5D AC 9C 3C", "2NT P 4H P", "4S", "texas"},
		{"Gerber zero", "KS QS JS 4S KH QH 5H KD QD 4D KC JC 2C", "1NT P 4C P", "4D", "gerber"},
		{"Gerber one", "AS QS JS 4S KH QH 5H KD QD 4D KC JC 2C", "1NT P 4C P", "4H", "gerber"},
		{"Gerber three", "AS QS JS 4S AH QH 5H AD QD 4D KC JC 2C", "1NT P 4C P", "4NT", "gerber"},
		{"RKCB zero", "KS JS 9S 4S QH JH 3H KD 7D 2D QC 6C 3C", "1H P 3H P 4NT P", "5C", "rkcb-0314"},
		{"RKCB three", "AS JS 9S 4S AH KH 3H KD 7D 2D QC 6C 3C", "1H P 3H P 4NT P", "5C", "rkcb-0314"},
		{"RKCB four", "AS JS 9S 4S AH KH 3H AD 7D 2D QC 6C 3C", "1H P 3H P 4NT P", "5D", "rkcb-0314"},
		{"RKCB two no queen", "AS JS 9S 4S AH 8H 3H KD 7D 2D QC 6C 3C", "1H P 3H P 4NT P", "5H", "rkcb-0314"},
		{"DOPI zero", "KS JS 9S 4S QH JH 3H KD 7D 2D QC 6C 3C", "1H P 3H P 4NT 5D", "X", "rkcb-dopi"},
		{"DOPI one", "KS JS 9S 4S QH JH 3H AD 7D 2D QC 6C 3C", "1H P 3H P 4NT 5D", "P", "rkcb-dopi"},
		{"DOPI two", "AS JS 9S 4S AH 8H 3H KD 7D 2D QC 6C 3C", "1H P 3H P 4NT 5D", "5H", "rkcb-dopi"},
		{"Jacoby minimum no shortness", "AS KS 9S 6S 2S QH 4H TD 8D 3D KC 7C 4C", "1S P 2NT P", "4S", "jacoby-2nt"},
		{"Jacoby shortness", "AS KS 9S 6S 2S QH 4H 8H 3H KC 7C 4C 2C", "1S P 2NT P", "3D", "jacoby-2nt"},
		{"GF fourth level minor is not signoff", "AS KS 9S 6S 2S QH 4H TD 8D 3D KC 7C 4C", "1S P 2C P 2S P 4C P", "5C", "two-over-one"},
		{"forcing NT delayed limit", "QS 8S 4S KH 7H 3H AD TD 6D 2D QC 9C 4C", "1S P 1NT P 2C P", "3S", "limit-raise"},
		{"GIB minor transfer", "9S 4S 7H 4H 8D 5D 2D KC QC JC 9C 6C 2C", "1NT P", "2NT", "minor-transfer"},
		{"GIB minor transfer completion", "AS QS 4S KH 8H 2H AD JD 7D 3D KC 9C 4C", "1NT P 2NT P", "3C", "minor-transfer"},
		{"Lebensohl completion", "AS QS 4S KH 8H 2H AD JD 7D 3D KC 9C 4C", "1NT 2S 2NT P", "3C", "lebensohl"},
		{"Lebensohl responder continues", "9S 4S KH JH 8H 5H 2H QD 7D 3D KC 6C 2C", "1NT 2S 2NT P 3C P", "3H", "lebensohl"},
		{"negative double opener cannot pass", "AS 9S 4S 2S KH 8H AD JD 7D 3D KC 9C 4C", "1D 1H X P", "1S", "negative-double"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, tier := range []string{"h0", "h1", "bot_timoneiro", "bot_almirante"} {
				v, l := timoneiroAuctionFixture(t, tc.hand, splitCalls(tc.calls), VulNone)
				bot, _ := NewBotProvider().NewBot(tier, 71)
				if got := almiranteDecision(t, bot, v, l); got != tc.want {
					t.Errorf("%s: got %s, want %s", tier, got, tc.want)
				}
				_, e, err := bot.(ExplainedBot).DecideWithExplanation(v, l)
				if err != nil || e.ConventionID != tc.id {
					t.Errorf("%s: %+v %v", tier, e, err)
				}
			}
		})
	}
}

func splitCalls(calls string) []string {
	out := []string{}
	for _, v := range almiranteTokens(calls) {
		out = append(out, v.(string))
	}
	return out
}

func TestBBOMixedPairsCompleteBoards(t *testing.T) {
	for _, pair := range [][2]string{{"h0", "bot_almirante"}, {"bot_timoneiro", "bot_almirante"}} {
		var bots [4]plugin.BotPlayer
		for seat := range bots {
			tier := pair[seat/2]
			if seat%2 == 1 {
				tier = "h1"
			}
			bots[seat], _ = NewBotProvider().NewBot(tier, 71)
		}
		for index := 0; index < 8; index++ {
			board := Deal(71, index)
			auction := NewAuction(board.Dealer)
			for n := 0; !auction.Closed(); n++ {
				if n >= 312 {
					t.Fatal("auction failed to terminate")
				}
				v, l := timoneiroEngineView(board, auction, nil)
				move, _, err := bots[auction.Turn()].(ExplainedBot).DecideWithExplanation(v, l)
				if err != nil {
					t.Fatalf("%v board %d: %v", pair, index, err)
				}
				call := PassCall
				if code, ok := move["bid"].(string); ok {
					call, err = ParseCall(code)
					if err != nil {
						t.Fatal(err)
					}
				}
				if err := auction.Make(call); err != nil {
					t.Fatal(err)
				}
			}
			contract, ok := auction.Contract()
			if !ok {
				continue
			}
			round := NewRound(board, contract)
			for n := 0; n < 52; n++ {
				v, l := timoneiroEngineView(board, auction, round)
				move, err := bots[round.Controller()].Decide(v, l)
				if err != nil {
					t.Fatalf("%v board %d play %d: %v", pair, index, n, err)
				}
				card, err := ParseCard(move["play"].(string))
				if err != nil {
					t.Fatal(err)
				}
				if err := round.Play(card); err != nil {
					t.Fatal(err)
				}
			}
			if !round.Finished() {
				t.Fatal("unfinished board")
			}
		}
	}
}

func TestBridgeBasicPlayTiers(t *testing.T) {
	for _, tc := range []struct{ name, hand, current, want0, want1 string }{
		{"second hand low", "AH 2H 3C", "KH", "AH", "2H"},
		{"ruff when void", "2S 3S 2C", "AH", "2S", "2S"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v, l := timoneiroPlayFixture(tc.hand, "", 0, 1, "S")
			v["current"] = timoneiroTrick(3, tc.current)
			if tc.name == "second hand low" {
				l["play"] = almiranteTokens("AH 2H")
			}
			for i, tier := range []string{"h0", "h1"} {
				bot, _ := NewBotProvider().NewBot(tier, 71)
				want := []string{tc.want0, tc.want1}[i]
				if got := almiranteDecision(t, bot, v, l); got != want {
					t.Errorf("%s: got %s, want %s", tier, got, want)
				}
			}
		})
	}
}

func TestAlmiranteRolloutsUsePublicConstraints(t *testing.T) {
	board := Deal(71, 0)
	p := almirantePosition{turn: North, decl: North, con: BidCall(3, NoTrump), seed: 71}
	for _, card := range board.Hands[North] {
		p.hands[North][card.Suit()] |= almiranteBit(card.Rank())
	}
	p.visible[North] = true
	p.void[East][Hearts] = true
	p.named[South][Spades] = true
	p.strength[South] = 12
	rng := rand.New(rand.NewSource(71))
	samples := 0
	for i := 0; i < 256; i++ {
		d, ok := p.sampleDeal(rng)
		if !ok {
			continue
		}
		samples++
		seen := almiranteHolding{}
		for seat := North; seat <= West; seat++ {
			count := 0
			for s := Clubs; s <= Spades; s++ {
				if seen[s]&d.hands[seat][s] != 0 {
					t.Fatal("duplicate sampled card")
				}
				seen[s] |= d.hands[seat][s]
				count += d.hands[seat].length(s)
			}
			if count != 13 {
				t.Fatal("wrong capacity")
			}
		}
		if d.hands[East][Hearts] != 0 || d.hands[North] != p.hands[North] {
			t.Fatal("sample violates public information")
		}
	}
	if samples == 0 {
		t.Fatal("no valid constrained samples")
	}
	cards := []Card{board.Hands[North][0], board.Hands[North][1]}
	if a, b := p.rolloutScores(cards), p.rolloutScores(cards); len(a) != 2 || !reflect.DeepEqual(a, b) {
		t.Fatalf("non-deterministic or missing rollouts: %v %v", a, b)
	}
	// Exact last-trick double dummy: North's ace must win against K/3/2.
	d := rolloutDeal{turn: North, trump: NoTrump}
	for seat, code := range []string{"AS", "KS", "3S", "2S"} {
		card, _ := ParseCard(code)
		d.hands[seat][card.Suit()] |= almiranteBit(card.Rank())
	}
	if score := d.doubleDummy(North); score != 1 {
		t.Fatal(score)
	}
}

func TestAlmiranteAuctionInferenceSkipsArtificialSuits(t *testing.T) {
	a, err := almiranteCalls(almiranteTokens("1NT P 2D P 2H P 4H P P P"), North)
	if err != nil {
		t.Fatal(err)
	}
	p := almirantePosition{you: North, turn: East, con: BidCall(4, Hearts)}
	if err := p.observe(a, []any{}, almiranteTestTrick(1, "")); err != nil {
		t.Fatal(err)
	}
	if !p.named[South][Hearts] || p.named[South][Diamonds] || p.named[South][Spades] || p.named[North][Spades] {
		t.Fatalf("artificial suit inference: %v", p.named)
	}
}
