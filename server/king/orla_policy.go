package king

import "math/bits"

// orlaActorView contains only the actor's cards and the public trick state.
// In particular, the policy cannot inspect the other hands in a sampled deal.
type orlaActorView struct {
	hand, played             uint64
	voids                    [4]uint8
	trick                    [4]uint8
	length, completed, trump uint8
	kind                     Contract
	actor, opener, declarer  uint8
	buyer, owner             uint8 // buyer 4 means no sale; owner is the beneficiado
	price                    int16
	scores                   [4]int16 // public hand scores including any transfer
	hasAward                 bool
}

// orlaPolicy chooses a legal card using the same actor-local rule at every node.
func orlaPolicy(v orlaActorView, style int) uint8 {
	led := 4
	if v.length != 0 {
		led = int(v.trick[0] / 13)
	}
	moves := trickLegalMask(v.hand, led, v.kind)
	// The public price is sunk: even after an 8+ buyer breaks even, each
	// further positive trick is worth 25. Free and bought nulos alike lose 75
	// per trick; neither has an exact-trick target.
	positive := v.kind == FestaUp || v.kind == FestaNoTrump
	var trickMask uint64
	var winner uint8
	if v.length != 0 {
		winner = v.trick[0]
		for i := uint8(0); i < v.length; i++ {
			c := v.trick[i]
			trickMask |= uint64(1) << c
			if c/13 == v.trump && winner/13 != v.trump || c/13 == winner/13 && c%13 > winner%13 {
				winner = c
			}
		}
		// Never waste a trump beneath an existing trump when a discard is
		// available. Keep higher trumps: they can still win this trick.
		if positive && v.trump < 4 && led != int(v.trump) && winner/13 == v.trump {
			trumps := orlaSuitMask << (13 * v.trump)
			if moves&^trumps != 0 {
				undertrumps := ((uint64(1) << (winner%13 + 1)) - 1) << (13 * v.trump)
				moves &^= undertrumps
			}
		}
	}
	bestCard := uint8(bits.TrailingZeros64(moves))
	bestValue := -1e9
	for moves != 0 {
		card := uint8(bits.TrailingZeros64(moves))
		moves &= moves - 1
		suit, rank := card/13, int(card%13)
		length := bits.OnesCount64(v.hand & (orlaSuitMask << (13 * suit)))
		winning := false
		if v.length != 0 {
			winning = suit == v.trump && winner/13 != v.trump || suit == winner/13 && card%13 > winner%13
		}
		value := -float64(length)*0.12 - float64(rank)*0.025
		penalty := trickPenaltyMask(v.kind)&(uint64(1)<<card) != 0
		if v.kind == LastTwoTricks && v.completed < 10 {
			// Stop shedding winners on trick 11: winning it can force a
			// dangerous lead into the first scoring trick.
			value += float64(rank) * 0.14
		} else if v.length == 0 {
			if positive {
				value += float64(rank)*0.12 + float64(length)*0.08
				// A self-opening NT declarer can start a solid top sequence;
				// the left opener has made no such choice and keeps short
				// winners available to unblock instead.
				if v.kind == FestaNoTrump && v.hasAward && v.completed == 0 && v.actor == v.declarer && v.opener == v.declarer {
					run := 0
					for r := 12; r >= 0 && v.hand&(uint64(1)<<(13*suit+uint8(r))) != 0; r-- {
						run++
					}
					if run > 1 && rank >= 13-run {
						value += 0.2 * float64(run-1)
					}
				}
			} else {
				if penalty {
					value -= 0.8
				}
				// A low card in an exhausted suit is still a master. Only
				// public cards and the actor's holding determine this risk.
				suitMask := orlaSuitMask << (13 * suit)
				higher := suitMask &^ ((uint64(1) << (card + 1)) - 1)
				if higher&^(v.hand|v.played) == 0 {
					value -= 0.9
				}
				// A known void behind a high side lead can unload a live
				// penalty even if the leader follows suit safely.
				if trickPenaltyMask(v.kind)&^(v.hand|v.played) != 0 &&
					(v.kind != NoHearts && v.kind != NoKingOfHearts || suit != 2) && rank >= 10 {
					for offset := uint8(1); offset < 4; offset++ {
						if v.voids[(v.actor+offset)%4]&(1<<suit) != 0 {
							value -= 0.3
						}
					}
				}
			}
		} else if positive {
			if winning {
				value += 1.5 - float64(rank)*0.04
				if suit == v.trump && led != int(v.trump) {
					value -= 0.2
				}
			} else {
				value -= float64(rank) * 0.04
			}
		} else if winning {
			value -= 1.0 + float64(-trickPoints(v.kind, int(v.completed), trickMask|uint64(1)<<card))/30
			if v.length == 3 {
				value += float64(rank) * 0.08
			}
		} else {
			value += float64(rank) * 0.10
			if penalty {
				value += 2
			}
		}
		// Style only changes local risk appetite, never the information available.
		switch style {
		case 0:
			value -= float64(rank) * 0.02
		case 2:
			value += float64(rank) * 0.025
		}
		if value > bestValue {
			bestCard, bestValue = card, value
		}
	}
	return bestCard
}

// actorView projects the current public state and only this actor's hand.
func (s *orlaState) actorView() orlaActorView {
	actor := (s.leader + s.length) % 4
	return orlaActorView{
		hand: s.hands[actor], played: s.played, voids: s.voids, trick: s.trick, length: s.length,
		completed: s.completed, trump: s.trump, kind: s.kind,
		actor: actor, opener: s.opener, declarer: s.declarer,
		buyer: s.buyer, owner: s.owner, price: s.price, scores: s.scores, hasAward: s.hasAward,
	}
}

// orlaRollout completes a determinized hand without allocating.
func orlaRollout(s orlaState, styles [4]uint8) orlaOutcome {
	for !s.terminal() {
		v := s.actorView()
		s = s.after(orlaPolicy(v, int(styles[v.actor])))
	}
	return orlaOutcome(s.scores)
}
