package bridge

import "fmt"

// astrbBot is stateless: only the published decision seed randomizes a search.
type astrbBot struct{}

func (*astrbBot) convProfile() string { return ProfileBBO2Over1SAYC }

// astrbRNG implements SplitMix64, independent of Go's global random source.
type astrbRNG uint64

func (r *astrbRNG) next() uint64 {
	*r += 0x9e3779b97f4a7c15
	x := uint64(*r)
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}
func (r *astrbRNG) n(n int) int { return int(r.next() % uint64(n)) }

func (b *astrbBot) Decide(raw, legal any) (map[string]any, error) {
	m, _, err := b.DecideWithExplanation(raw, legal)
	return m, err
}

// DecideWithExplanation describes the actual selected call, not a second
// convention-only decision which might disagree with a competitive search.
func (b *astrbBot) DecideWithExplanation(raw, legal any) (map[string]any, CallExplanation, error) {
	v, ok := raw.(map[string]any)
	l, lok := legal.(map[string]any)
	if !ok || !lok {
		return nil, CallExplanation{}, fmt.Errorf("bot_astrb: missing public view/menu")
	}
	seed, sok := v["seed"].(int64)
	you, yok := almiranteSeat(v["you"])
	dealer, dok := almiranteSeat(v["dealer"])
	if !sok || !yok || !dok {
		return nil, CallExplanation{}, fmt.Errorf("bot_astrb: missing seed/seat/dealer")
	}
	a, err := almiranteCalls(v["calls"], dealer)
	if err != nil {
		return nil, CallExplanation{}, err
	}
	h, err := almiranteHand(v["hand"])
	if err != nil {
		return nil, CallExplanation{}, err
	}
	if v["phase"] == "auction" {
		c, err := astrbAuction(v, l, seed)
		if err != nil {
			return nil, CallExplanation{}, err
		}
		e := DescribeCall(v, c)
		if public, ok := ExplainPublicCall(dealer, astrbCalls(a), you, c, b.convProfile()); ok {
			e = public
		}
		if c == PassCall {
			return map[string]any{"pass": true}, e, nil
		}
		return map[string]any{"bid": c.String()}, e, nil
	}
	if v["phase"] != "play" {
		return nil, CallExplanation{}, fmt.Errorf("bot_astrb: unknown phase")
	}
	turn, tok := almiranteSeat(v["turn"])
	decl, cok := almiranteSeat(v["declarer"])
	dummy, uok := almiranteSeat(v["dummy"])
	code, _ := v["contract"].(string)
	con, err := ParseCall(code)
	if err != nil || con.Kind != CallBid || !tok || !cok || !uok || dummy != decl.Partner() ||
		(turn == dummy && you != decl || turn != dummy && you != turn) {
		return nil, CallExplanation{}, fmt.Errorf("bot_astrb: invalid controller/contract")
	}
	p := astrbPosition{public: almirantePosition{you: you, turn: turn, decl: decl, dummy: dummy, con: con, seed: seed}}
	p.public.hands[you], p.public.visible[you] = h, true
	if err := p.public.observe(a, v["table"], v["current"]); err != nil {
		return nil, CallExplanation{}, err
	}
	// Do not even index dummy_hand until after the public opening lead.
	if !p.public.openingLead() {
		if exposed := v["dummy_hand"]; exposed != nil {
			p.public.hands[dummy], err = almiranteHand(exposed)
			if err != nil {
				return nil, CallExplanation{}, err
			}
			p.public.visible[dummy] = true
		}
	}
	if !p.public.visible[turn] {
		return nil, CallExplanation{}, fmt.Errorf("bot_astrb: unexposed playing hand")
	}
	for seat := range p.public.hands {
		for s := range p.public.spent {
			p.public.hands[seat][s] &^= p.public.spent[s]
		}
	}
	// Reconstruct original-hand honour totals only from completed public plays.
	rows, _ := v["table"].([]any)
	for _, row := range rows {
		tr, _ := row.(map[string]any)
		plays, _ := tr["cards"].([]any)
		for _, item := range plays {
			play, _ := item.(map[string]any)
			seat, ok := almiranteSeat(play["seat"])
			code, _ := play["card"].(string)
			card, err := ParseCard(code)
			if ok && err == nil && card.Rank() >= Jack {
				p.spentHCP[seat] += int(card.Rank() - Ten)
			}
		}
	}
	p.belief = astrbBeliefs(a, dealer)
	p.vul = astrbVulnerability(v)
	p.doubled = astrbDouble(a)
	cards, err := almiranteCards(l["play"])
	if err != nil {
		return nil, CallExplanation{}, err
	}
	card, err := p.choose(cards)
	if err != nil {
		return nil, CallExplanation{}, err
	}
	return map[string]any{"play": card.String()}, CallExplanation{}, nil
}

func astrbCalls(a almiranteAuction) []Call {
	out := make([]Call, len(a))
	for i, c := range a {
		out[i] = c.Call
	}
	return out
}
func astrbDouble(a almiranteAuction) int {
	d := 0
	for _, c := range a {
		switch c.Kind {
		case CallBid:
			d = 0
		case CallDouble:
			d = 1
		case CallRedouble:
			d = 2
		}
	}
	return d
}
func astrbVulnerability(v map[string]any) [2]bool {
	m, _ := v["vul"].(map[string]any)
	ns, _ := m["ns"].(bool)
	ew, _ := m["ew"].(bool)
	return [2]bool{ns, ew}
}
