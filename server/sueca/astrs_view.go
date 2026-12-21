package sueca

import (
	"fmt"
	"math"
)

// astrsObs contains only information available to the acting player.
type astrsObs struct {
	you, dealer, trump uint8
	risks              [2]uint8
	hand, played, menu uint64
	trace              uint64 // ordered public plays, including the current trick
	turned             uint8  // 40 means no exposed card
	left               [4]uint8
	void               [4]uint8
	pts, won           [2]uint8
	lead, turn, n      uint8
	table              [4]uint8
	best, pot          uint8
}

func astrsInt(v any, max int) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, x >= 0 && x <= max
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x < 0 || x > float64(max) || math.Trunc(x) != x {
			return 0, false
		}
		return int(x), true
	default:
		return 0, false
	}
}

func astrsCard(v any) (uint8, bool) {
	s, ok := v.(string)
	if !ok {
		return 0, false
	}
	c, err := ParseCard(s)
	if err != nil || c.String() != s {
		return 0, false
	}
	for i, suit := range suitOrder {
		if c.Suit == suit {
			return uint8(i*10 + rankStrength[c.Rank] - 1), true
		}
	}
	return 0, false
}

func astrsCardAt(id uint8) Card {
	return Card{Suit: suitOrder[id/10], Rank: rankOrder[id%10]}
}

// parseASTRS validates and replays the public prefix, without accepting hidden hands.
func parseASTRS(view, legal any) (astrsObs, error) {
	var o astrsObs
	o.turned = 40
	fail := func(stage, reason string) (astrsObs, error) {
		return astrsObs{}, fmt.Errorf("bot_astrs: %s: %s", stage, reason)
	}
	v, ok := view.(map[string]any)
	if !ok {
		return fail("view", "expected object")
	}
	if v["phase"] != "playing" {
		return fail("view", "not playing")
	}
	you, ok := astrsInt(v["you"], 3)
	if !ok {
		return fail("view", "invalid actor")
	}
	o.you = uint8(you)
	dealer, ok := astrsInt(v["dealer"], 3)
	if !ok {
		return fail("view", "invalid dealer")
	}
	o.dealer = uint8(dealer)
	var risks [2]int
	switch r := v["risks_total"].(type) {
	case [2]int:
		risks = r
	case []any:
		if len(r) != 2 {
			return fail("view", "invalid risks")
		}
		for i := range risks {
			var valid bool
			risks[i], valid = astrsInt(r[i], 3)
			if !valid {
				return fail("view", "invalid risks")
			}
		}
	default:
		return fail("view", "invalid risks")
	}
	for i, r := range risks {
		if r < 0 || r > 3 {
			return fail("view", "invalid risks")
		}
		o.risks[i] = uint8(r)
	}
	trump, ok := v["trump"].(string)
	if !ok {
		return fail("view", "invalid trump")
	}
	found := false
	for i, s := range suitOrder {
		if trump == string(s) {
			o.trump = uint8(i)
			found = true
		}
	}
	if !found {
		return fail("view", "invalid trump")
	}
	hand, ok := v["hand"].([]any)
	if !ok || len(hand) == 0 || len(hand) > 10 {
		return fail("hand", "invalid hand")
	}
	for _, token := range hand {
		id, valid := astrsCard(token)
		bit := uint64(1) << id
		if !valid || o.hand&bit != 0 {
			return fail("hand", "invalid or duplicate card")
		}
		o.hand |= bit
	}
	history, ok := v["history"].([]any)
	if !ok || len(history) >= 10 {
		return fail("history", "invalid history")
	}
	lead := rightOf(dealer)
	var playedBy [4]int
	dealerTrump := false
	// Each trick is checked in order; a later card in a proved void is impossible.
	replay := func(raw any, completed bool) bool {
		t, ok := raw.(map[string]any)
		if !ok {
			return false
		}
		l, ok := astrsInt(t["lead"], 3)
		if !ok || l != lead {
			return false
		}
		plays, ok := t["plays"].([]any)
		if !ok || (completed && len(plays) != 4) || (!completed && (len(plays) < 1 || len(plays) > 3)) {
			return false
		}
		var pp [4]Play
		pot := 0
		for i, rawPlay := range plays {
			p, ok := rawPlay.(map[string]any)
			if !ok {
				return false
			}
			seat, ok := astrsInt(p["seat"], 3)
			if !ok || seat != (lead-i+4)%4 {
				return false
			}
			id, ok := astrsCard(p["card"])
			if !ok {
				return false
			}
			bit := uint64(1) << id
			if (o.played|o.hand)&bit != 0 || o.void[seat]&(1<<(id/10)) != 0 {
				return false
			}
			if i > 0 && id/10 != o.table[0]/10 {
				o.void[seat] |= 1 << (o.table[0] / 10)
			}
			o.played |= bit
			o.trace = uint64(mixSeed(int64(o.trace), int64(1+seat*40+int(id))))
			o.table[i] = id
			playedBy[seat]++
			if playedBy[seat] > 10 {
				return false
			}
			if seat == dealer && id/10 == o.trump {
				dealerTrump = true
			}
			pp[i] = Play{Seat: seat, Card: astrsCardAt(id)}
			pot += CardPoints(pp[i].Card)
		}
		winner := TrickWinner(pp[:len(plays)], suitOrder[o.trump])
		if completed {
			w, ok := astrsInt(t["winner"], 3)
			if !ok || w != winner {
				return false
			}
			o.pts[w&1] += uint8(pot)
			o.won[w&1]++
			lead = w
			o.table = [4]uint8{}
		} else {
			o.lead = uint8(lead)
			o.n = uint8(len(plays))
			o.pot = uint8(pot)
			for i := range plays {
				if pp[i].Seat == winner {
					o.best = uint8(i)
				}
			}
		}
		return true
	}
	for _, trick := range history {
		if !replay(trick, true) {
			return fail("history", "invalid public prefix")
		}
	}
	if current, exists := v["trick"]; exists {
		if !replay(current, false) {
			return fail("trick", "invalid public prefix")
		}
	} else {
		o.lead = uint8(lead)
	}
	if (lead-int(o.n)+4)%4 != you {
		return fail("turn", "actor does not follow prefix")
	}
	o.turn = uint8(you)
	for s := range o.left {
		o.left[s] = uint8(10 - playedBy[s])
	}
	if int(o.left[you]) != len(hand) {
		return fail("hand", "wrong hand size")
	}
	for suit := 0; suit < 4; suit++ {
		if o.void[you]&(1<<suit) != 0 && o.hand&(uint64(0x3ff)<<(10*suit)) != 0 {
			return fail("hand", "contradicts void")
		}
	}
	if raw, exists := v["trump_card"]; exists {
		id, ok := astrsCard(raw)
		if !ok || id/10 != o.trump || o.played&(uint64(1)<<id) != 0 || o.void[dealer]&(1<<o.trump) != 0 {
			return fail("turn", "invalid exposed card")
		}
		inHand := o.hand&(uint64(1)<<id) != 0
		if (dealer == you) != inHand || o.left[dealer] == 0 {
			return fail("turn", "invalid exposed ownership")
		}
		o.turned = id
	} else if !dealerTrump {
		return fail("turn", "missing exposed card")
	}
	lm, ok := legal.(map[string]any)
	if !ok {
		return fail("legal", "expected object")
	}
	menu, ok := lm["play"].([]any)
	if !ok {
		return fail("legal", "invalid menu")
	}
	for _, token := range menu {
		id, valid := astrsCard(token)
		bit := uint64(1) << id
		if !valid || o.menu&bit != 0 {
			return fail("legal", "invalid or duplicate card")
		}
		o.menu |= bit
	}
	want := o.hand
	if o.n > 0 {
		follow := o.hand & (uint64(0x3ff) << (10 * (o.table[0] / 10)))
		if follow != 0 {
			want = follow
		}
	}
	if o.menu != want {
		return fail("legal", "menu does not match hand")
	}
	// A forced move is no excuse to accept a globally impossible deal.
	var belief astrsBelief
	if err := buildASTRSBelief(&o, &belief); err != nil {
		return astrsObs{}, err
	}
	return o, nil
}
