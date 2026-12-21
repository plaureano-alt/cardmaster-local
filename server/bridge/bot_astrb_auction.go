package bridge

import "math/bits"

// astrbAuction keeps artificial/forcing partnership slots on the common
// convention spine. Only nonforcing natural choices enter the points search.
func astrbAuction(v, l map[string]any, seed int64) (Call, error) {
	base, ex, err := ChooseConventionCall(v, l)
	if err != nil {
		return Call{}, err
	}
	ctx, err := conventionContext(v, l)
	if err != nil {
		return Call{}, err
	}
	if ctx.first.Kind != CallBid {
		return base, nil
	}
	for _, tag := range ex.Tags {
		if tag == "forcing" || tag == "game force" || tag == "forcing one round" || tag == "forcing partner response" {
			return base, nil
		}
	}
	switch ex.ConventionID {
	case "strong-2c", "stayman", "jacoby-transfer", "smolen", "two-over-one", "jacoby-2nt", "rkcb-0314", "rkcb-dopi", "gerber", "ogust", "forcing-1nt", "texas", "minor-transfer", "lebensohl", "takeout-double", "negative-double", "cue-bid":
		return base, nil
	}
	competitive := false
	for _, c := range ctx.a {
		if !c.seat.SameSide(ctx.you) && c.Kind != CallPass {
			competitive = true
		}
	}
	// Opening and constructive auctions retain the shared system. Natural
	// invitations may be compared with pass, but never bypass a live force.
	borderline := base.Kind == CallBid && (ex.ConventionID == "limit-raise" || base == BidCall(2, NoTrump))
	if !competitive && !borderline {
		return base, nil
	}
	p := astrbPosition{public: almirantePosition{you: ctx.you, turn: ctx.you, seed: seed}, belief: astrbBeliefs(ctx.a, Player((int(ctx.you)-len(ctx.a)%4+4)%4)), vul: astrbVulnerability(v)}
	p.public.hands[ctx.you], p.public.visible[ctx.you] = ctx.h, true
	p.public.con, p.public.decl = ctx.last.Call, ctx.last.seat
	sampler, err := astrbNewSampler(&p, seed)
	if err != nil {
		return Call{}, err
	}
	choices := []Call{base}
	add := func(c Call) {
		code := c.String()
		if c == PassCall {
			code = "P"
		}
		if !ctx.offered[code] {
			return
		}
		for _, old := range choices {
			if old == c {
				return
			}
		}
		choices = append(choices, c)
	}
	add(PassCall)
	if competitive {
		if ctx.last.Level >= 3 || ctx.last.Suit == NoTrump {
			// Do not call a penalty double in a slot where this system
			// tells our mixed-tier partner to make a takeout advance.
			if DescribeCall(v, DoubleCall).ConventionID == "penalty-double" {
				add(DoubleCall)
			}
			add(RedoubleCall)
		}
		for suit := Clubs; suit <= Spades; suit++ {
			// A new suit needs real length, a raise needs actual support.
			if ctx.h.length(suit) < 5 && !(suit == ctx.last.Suit && ctx.last.seat.SameSide(ctx.you) && ctx.h.length(suit) >= 3) {
				continue
			}
			code := ctx.cheapest(suit, 1)
			if c, e := ParseCall(code); e == nil && c.Level <= 5 {
				add(c)
			}
		}
	}
	if len(choices) == 1 {
		return base, nil
	}
	totals := make([]float64, len(choices))
	weightSum := 0.0
	for sample := 0; sample < 64; sample++ {
		h := sampler.sample()
		evidence := astrbState{hands: h, turn: ctx.last.seat.Next(), leader: ctx.last.seat.Next(), trump: ctx.last.Suit}
		weight := p.likelihood(evidence)
		weightSum += weight
		for i, c := range choices {
			con, owner, doubled := ctx.last.Call, ctx.last.seat, astrbDouble(ctx.a)
			switch c.Kind {
			case CallBid:
				con, owner, doubled = c, ctx.you, 0
			case CallDouble:
				doubled = 1
			case CallRedouble:
				doubled = 2
			}
			if con.Kind != CallBid {
				continue
			}
			state := astrbState{hands: h, turn: owner.Next(), leader: owner.Next(), trump: con.Suit}
			// Auction values use actual sampled card play, not HCP-to-trick
			// conversion at a game/penalty cliff. Early auction rollouts are
			// a policy forecast; exact search remains the play phase's job.
			tricks := 0.0
			for state.count() > 0 {
				tricks += float64(state.play(state.policy(), owner))
			}
			// Partner continuation uses the sampled hand and the same system
			// bounds: fit + game values can complete an invitational action.
			if owner.SameSide(ctx.you) && c.Kind == CallBid && con.Level < 4 {
				combined := astrbHCP(h[owner]) + astrbHCP(h[owner.Partner()])
				game := 3
				floor := 25
				if con.Suit == Hearts || con.Suit == Spades {
					game = 4
					floor = 24
				}
				if con.Suit == Clubs || con.Suit == Diamonds {
					game = 5
					floor = 28
				}
				fit := 8
				if con.Suit != NoTrump {
					fit = bits.OnesCount16(h[owner][con.Suit]) + bits.OnesCount16(h[owner.Partner()][con.Suit])
				}
				if combined >= floor && fit >= 8 && con.Level >= 2 {
					con.Level = game
				}
			}
			// A save is evaluated at the opponents' likely penalty double,
			// not the unrealistically cheap undoubled undertrick tariff.
			if c.Kind == CallBid && competitive && con.Level >= 4 && tricks < float64(6+con.Level) {
				doubled = 1
			}
			points := float64(astrbPoints(con, doubled, p.vul[owner%2], int(tricks)))
			if !owner.SameSide(ctx.you) {
				points = -points
			}
			totals[i] += weight * points
		}
	}
	best := 0
	for i := 1; i < len(choices); i++ {
		// A modest margin protects convention agreements from model noise.
		if totals[i] > totals[best]+weightSum*35 {
			best = i
		}
	}
	return choices[best], nil
}
