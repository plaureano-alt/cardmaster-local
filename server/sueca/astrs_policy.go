package sueca

import "math/bits"

// astrsActor is a fresh public projection plus only the acting seat's hand.
type astrsActor struct {
	hand, played                                    uint64
	table                                           [4]uint8
	void                                            [4]uint8
	pts, won, risks                                 [2]uint8
	seat, dealer, trump, turned, lead, n, best, pot uint8
}

// astrsThreat reports whether a remaining enemy could legally beat the winner.
// This deliberately treats unknown ownership conservatively.
func astrsThreat(a astrsActor, card, winner uint8) bool {
	led := a.table[0] / 10
	known := a.played | a.hand
	if a.turned < 40 {
		known |= uint64(1) << a.turned
	}
	unknown := ((uint64(1) << 40) - 1) &^ known
	for i := a.n + 1; i < 4; i++ {
		seat := (a.lead + 4 - i) % 4
		if seat&1 == winner&1 {
			continue
		}
		possible := unknown
		if seat == a.dealer && a.turned < 40 {
			possible |= uint64(1) << a.turned
		}
		for possible != 0 {
			id := uint8(bits.TrailingZeros64(possible))
			possible &= possible - 1
			suit := id / 10
			if a.void[seat]&(1<<suit) != 0 {
				continue
			}
			if suit != led {
				if suit != a.trump || a.void[seat]&(1<<led) == 0 {
					continue
				}
				// A known led-suit pin forces a follow.
				if seat == a.dealer && a.turned < 40 && a.turned/10 == led {
					continue
				}
			}
			if scalarCardBeats(suit == a.trump, card/10 == a.trump, suit == card/10, suit == led, card/10 == led, int(id%10), int(card%10)) {
				return true
			}
		}
	}
	return false
}

// chooseASTRSLocal never receives a deal, belief, or another player's hand.
func chooseASTRSLocal(a astrsActor, legal uint64, noise uint64) uint8 {
	best, bestScore := uint8(40), -1<<30
	for legal != 0 {
		id := uint8(bits.TrailingZeros64(legal))
		legal &= legal - 1
		value, suit := int(astrsPoints[id%10]), id/10
		score := -value*5 - int(id%10)
		if suit == a.trump {
			score -= 12 + int(id%10)*2
		}
		if a.n == 0 {
			live := ((uint64(0x3ff) << (10 * suit)) &^ (a.played | a.hand))
			higher := live &^ ((uint64(1) << (id + 1)) - 1)
			if higher != 0 && value > 0 {
				// Do not lead an exposed seven or other point card into a master.
				score -= value * 3
			}
			if higher == 0 {
				score += 45 + value*3
				if suit != a.trump && ((uint64(0x3ff)<<(10*a.trump))&^(a.played|a.hand)) != 0 {
					for seat := uint8(0); seat < 4; seat++ {
						if seat&1 != a.seat&1 && a.void[seat]&(1<<suit) != 0 && a.void[seat]&(1<<a.trump) == 0 {
							score -= 60
						}
					}
				}
			}
			count := bits.OnesCount64(a.hand & (uint64(0x3ff) << (10 * suit)))
			if suit != a.trump {
				score += (5 - count) * 3
			}
			if suit == a.trump {
				// Long control can protect side masters; otherwise keep cuts.
				trumps := bits.OnesCount64(a.hand & (uint64(0x3ff) << (10 * suit)))
				if trumps >= 4 && a.turned >= 40 {
					score += 12
				}
				unseen := bits.OnesCount64(live)
				opponentMayHold := a.void[(a.seat+1)%4]&(1<<suit) == 0 || a.void[(a.seat+3)%4]&(1<<suit) == 0
				partnerSeven := a.turned < 40 && a.dealer&1 == a.seat&1 && a.turned%10 == 8
				if unseen > 0 && trumps > unseen && higher == 0 && opponentMayHold && !partnerSeven &&
					a.hand&(uint64(0x3ff)<<(10*suit))&^((uint64(1)<<(id+1))-1) == 0 {
					// Favor drawing, without automatically sacrificing a side master.
					score += 31
				}
				if a.turned < 40 && a.turned%10 >= 8 {
					if a.dealer&1 == a.seat&1 {
						// Do not pull partner's exposed seven into the ace.
						if a.turned%10 == 8 {
							score -= 25
						} else if id%10 < 8 {
							score += 12
						}
					} else if a.turned%10 == 8 && id%10 == 9 {
						score += 25 // capture the exposed enemy seven
					}
				}
			}
		} else {
			winner, winning := (a.lead+4-a.best)%4, a.table[a.best]
			led := a.table[0] / 10
			overtakes := scalarCardBeats(suit == a.trump, winning/10 == a.trump, suit == winning/10, suit == led, winning/10 == led, int(id%10), int(winning%10))
			if overtakes {
				if winner&1 == a.seat&1 && !astrsThreat(a, winning, winner) {
					// Preserve a partner's safe winner and our own future entry.
					score -= 45 + value*4
				} else if winner&1 != a.seat&1 {
					lower := a.hand & (uint64(0x3ff) << (10 * suit)) & ((uint64(1) << id) - 1)
					if lower != 0 {
						cheap := uint8(bits.Len64(lower) - 1)
						if scalarCardBeats(suit == a.trump, winning/10 == a.trump, suit == winning/10, suit == led, winning/10 == led, int(cheap%10), int(winning%10)) && !astrsThreat(a, cheap, a.seat) {
							// Win with the cheaper safe card and keep this future entry.
							score -= 25
						}
					}
				}
				winner, winning = a.seat, id
			}
			threat := astrsThreat(a, winning, winner)
			if winner&1 == a.seat&1 {
				if !overtakes && !threat && suit != led && suit != a.trump && value > 0 {
					live := (uint64(0x3ff) << (10 * suit)) &^ (a.played | a.hand)
					if live&^((uint64(1)<<(id+1))-1) == 0 {
						// Entries matter less when only one or two tricks remain.
						switch a.won[0] + a.won[1] {
						case 8:
							score -= value
						case 9:
						default:
							score -= value * 3
						}
					}
				}
				if threat {
					score += (int(a.pot) + value) * 2
					if a.risks[1-(a.seat&1)] >= 3 {
						score -= value * 2 // a donation can end the match
					}
				} else {
					score += (int(a.pot) + value) * 8
					// Securing the next risk or match point is more important than entries.
					before, after := int(a.pts[a.seat&1]), int(a.pts[a.seat&1])+int(a.pot)+value
					if before < 30 && after >= 30 {
						score += 20 // deny the opposition's 91-point risk
					}
					if before < 61 && after >= 61 {
						score += 45
					}
					if a.turned < 40 && a.turned%10 == 9 && a.dealer&1 == a.seat&1 && a.dealer != a.seat && id/10 == a.trump && id%10 == 8 && after < 61 {
						score -= 35 // protect our seven from partner's exposed ace
					}
					if before < 91 && after >= 91 {
						score += 55
					}
					team := a.seat & 1
					if a.won[team] == 0 || a.won[1-team] == 0 {
						score += 20 // preserve or break a capote
					}
					if a.risks[team] >= 3 && before < 61 && after >= 61 {
						score += 45 // close the match rather than seek extra points
					}
				}
			} else {
				score -= (int(a.pot) + value) * 4
				if suit == a.trump {
					// A low trump can cut a later trick; don't waste it on a loss.
					score -= 24
				} else if value > 0 {
					live := (uint64(0x3ff) << (10 * suit)) &^ (a.played | a.hand)
					higher := live &^ ((uint64(1) << (id + 1)) - 1)
					lower := a.hand & (uint64(0x3ff) << (10 * suit)) & ((uint64(1) << id) - 1)
					if higher != 0 && lower == 0 {
						// With no lower card to lead first, this point is exposed.
						score += value * 3
					}
				}
			}
		}
		// Stable per-card tie breaking; never indexed by candidate order.
		score = score*64 + int((noise>>uint(id%32))&1)
		if score > bestScore {
			best, bestScore = id, score
		}
	}
	return best
}
