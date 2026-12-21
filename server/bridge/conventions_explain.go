package bridge

func describeConventionCall(view map[string]any, call Call) CallExplanation {
	dealer, _ := almiranteSeat(view["dealer"])
	you, _ := almiranteSeat(view["you"])
	a, err := almiranteCalls(view["calls"], dealer)
	if err != nil {
		return meaning("", "unknown", "invalid auction").explanation
	}
	first, last, mine, partner := a.bids(you)
	if nt,ok:=(conventionAuction{a:a,first:first,you:you}).afterStrongNT();ok {
		a,first,last,mine,partner=nt.a,nt.first,nt.last,nt.mine,nt.partner
	}
	explain := func(id, key string, tags ...string) CallExplanation { return meaning("", id, key, tags...).explanation }
	if len(partner) > 0 {
		p := partner[len(partner)-1]
		if p == BidCall(4, NoTrump) && (conventionAuction{a: a, you: you}).agreed() != NoTrump {
			if last.seat.NS() != you.NS() && last.Level >= 5 {
				return explain("rkcb-dopi", "keycard reply over interference", "double zero; pass one")
			}
			return explain("rkcb-0314", "keycard-count reply", "0314")
		}
		if p == BidCall(4, Clubs) && first.Suit == NoTrump {
			return explain("gerber", "ace-count reply", "0/4, 1, 2, 3 steps")
		}
	}
	if call == PassCall {
		return explain("natural", "pass; no further action")
	}
	for i := len(a) - 1; i >= 0; i-- {
		if a[i].seat == you {
			break
		}
		if a[i].seat == you.Partner() && a[i].Kind == CallDouble {
			return explain("takeout-double", "mandatory advance of partner's double")
		}
	}
	if first.Kind != CallBid {
		switch call {
		case BidCall(2, Clubs):
			return explain("strong-2c", "strong artificial opening", "22+ HCP or 9+ tricks", "forcing")
		case BidCall(1, NoTrump):
			return explain("natural", "balanced opening", "15-17 HCP")
		case BidCall(2, NoTrump):
			return explain("natural", "balanced opening", "20-21 HCP")
		}
		if call.Level == 2 {
			return explain("weak-two", "six-card preempt", "5-10 HCP")
		}
		if call.Level == 3 {
			return explain("preempt", "seven-card preempt", "5-10 HCP")
		}
		return explain("natural", "one-level opening", "12+ HCP", "five-card majors", "better minor")
	}
	if first.seat.NS() == you.NS() {
		if call == BidCall(4, NoTrump) && (conventionAuction{a: a, you: you}).agreed() != NoTrump {
			return explain("rkcb-0314", "asks for five keycards", "0314", "forcing")
		}
		if first.Suit == NoTrump && first.Level <= 2 {
			base := first.Level + 1
			if call == BidCall(4, Clubs) {
				return explain("gerber", "asks for aces over notrump", "forcing")
			}
			if first.seat == you.Partner() && len(mine) == 0 && (call == BidCall(4, Diamonds) || call == BidCall(4, Hearts)) || first.seat == you && len(partner) == 1 && (partner[0] == BidCall(4, Diamonds) || partner[0] == BidCall(4, Hearts)) {
				return explain("texas", "game transfer or completion", "six-card major", "forcing")
			}
			if first.seat == you.Partner() && len(mine) == 0 {
				if last.seat.NS() != you.NS() && call == BidCall(2, NoTrump) {
					return explain("lebensohl", "relay to three clubs", "forcing")
				}
				if call == BidCall(base, Clubs) {
					return explain("stayman", "asks for a four-card major", "forcing")
				}
				if call == BidCall(base, Diamonds) || call == BidCall(base, Hearts) {
					return explain("jacoby-transfer", "transfer to the next major", "forcing")
				}
				if first.Level == 1 && call == BidCall(2, NoTrump) {
					return explain("minor-transfer", "transfer to three clubs", "forcing")
				}
			}
			if len(partner) > 0 && partner[0] == BidCall(base, Clubs) {
				if len(partner) == 1 {
					return explain("stayman", "major-suit enquiry reply")
				}
				return explain("smolen", "place game after Smolen")
			}
			if len(mine) > 0 && mine[0] == BidCall(base, Clubs) {
				if call.Level == 3 && almiranteMajor(call.Suit) && last.Suit == Diamonds {
					return explain("smolen", "four cards in bid major; five in other major", "game force")
				}
				return explain("stayman", "continuation after major enquiry")
			}
			if len(partner) > 0 || len(mine) > 0 {
				return explain("jacoby-transfer", "transfer continuation")
			}
		}
		if first.Call == BidCall(2, Clubs) {
			return explain("strong-2c", "strong opening continuation", "forcing", "two diamonds waiting")
		}
		if call.Kind == CallDouble {
			return explain("negative-double", "unbid major support", "forcing", "through three spades")
		}
		if first.Level == 2 {
			if call == BidCall(2, NoTrump) {
				return explain("ogust", "asks strength and suit quality", "forcing")
			}
			return explain("weak-two", "weak opening continuation")
		}
		if almiranteMajor(first.Suit) {
			if first.seat == you.Partner() && len(mine) == 0 {
				if call == BidCall(2, NoTrump) {
					return explain("jacoby-2nt", "game-forcing major raise", "four-card support", "13+ HCP")
				}
				if call == BidCall(1, NoTrump) {
					return explain("forcing-1nt", "forcing notrump response", "6-12 HCP", "forcing one round")
				}
				if call.Suit == first.Suit {
					if call.Level == 3 {
						return explain("limit-raise", "invitational major raise", "10-12 points")
					}
					return explain("simple-raise", "constructive major raise", "6-9 points")
				}
				if call.Level == 2 {
					return explain("two-over-one", "natural game-forcing response", "game force")
				}
			}
			if len(partner) > 0 && partner[0] == BidCall(2, NoTrump) || len(mine) > 0 && mine[0] == BidCall(2, NoTrump) {
				if first.seat==you.Partner() && call.Suit!=first.Suit && call.Suit!=NoTrump && (call.Level==3 || call.Level==4 && call.Suit<first.Suit) { return explain("cue-bid", "slam control cue after agreed major", "forcing") }
				return explain("jacoby-2nt", "game-forcing major-raise continuation")
			}
			if len(partner) > 0 && partner[0] == BidCall(1, NoTrump) {
				return explain("forcing-1nt", "mandatory opener rebid")
			}
			c := conventionAuction{first: first, mine: mine, partner: partner, you: you}
			if c.gameForce() {
				return explain("two-over-one", "game-forcing continuation", "game force")
			}
		}
		return explain("one-over-one", "natural partnership continuation")
	}
	if call.Kind == CallDouble {
		if first.Suit == NoTrump || first.Level >= 4 {
			return explain("penalty-double", "defensive values")
		}
		return explain("takeout-double", "support for unbid suits", "forcing partner response")
	}
	if call == BidCall(2, NoTrump) {
		return explain("unusual-2nt", "five-five lowest unbid suits")
	}
	if call.Suit == first.Suit {
		return explain("michaels", "five-five two-suited cuebid")
	}
	return explain("natural-overcall", "natural competitive bid")
}

func explainedDecision(bot interface {
	Decide(any, any) (map[string]any, error)
}, raw, legal any) (map[string]any, CallExplanation, error) {
	v, ok := raw.(map[string]any)
	l, lok := legal.(map[string]any)
	if ok && lok && v["phase"] == "auction" {
		return conventionMove(v, l)
	}
	move, err := bot.Decide(raw, legal)
	return move, CallExplanation{}, err
}

func (b *botTimoneiro) DecideWithExplanation(v, l any) (map[string]any, CallExplanation, error) {
	return explainedDecision(b, v, l)
}
func (b *botAlmirante) DecideWithExplanation(v, l any) (map[string]any, CallExplanation, error) {
	return explainedDecision(b, v, l)
}
func (b *bridgeBasicBot) DecideWithExplanation(v, l any) (map[string]any, CallExplanation, error) {
	return explainedDecision(b, v, l)
}

// ProfileBBO2Over1SAYC names the one partnership system the internal Bridge
// bots play and ExplainPublicCall knows how to describe.
const ProfileBBO2Over1SAYC = "bbo-2over1-sayc"

// ExplainPublicCall says what candidate means to a partner who plays
// partnerProfile, given ONLY the public auction: dealer, the calls made so far
// and the seat about to make candidate. It takes no hand, so the answer cannot
// depend on one. An unknown or empty profile, an inconsistent auction (seat is
// not on turn, unparsable call) or a call the system has no entry for yields
// (CallExplanation{}, false): never a guessed meaning.
func ExplainPublicCall(dealer Player, calls []Call, seat Player, candidate Call, partnerProfile string) (out CallExplanation, ok bool) {
	if partnerProfile != ProfileBBO2Over1SAYC || dealer > 3 || seat > 3 {
		return CallExplanation{}, false
	}
	if Player((int(dealer)+len(calls))%4) != seat {
		return CallExplanation{}, false
	}
	defer func() {
		if recover() != nil {
			out, ok = CallExplanation{}, false
		}
	}()
	codes := make([]any, len(calls))
	for i, c := range calls {
		codes[i] = c.String()
	}
	view := map[string]any{"dealer": int(dealer), "you": int(seat), "calls": codes}
	if _, err := almiranteCalls(view["calls"], dealer); err != nil {
		return CallExplanation{}, false
	}
	e := describeConventionCall(view, candidate)
	if e.ConventionID == "" || e.ConventionID == "unknown" || e.MeaningKey == "" {
		return CallExplanation{}, false
	}
	if e.Tags == nil {
		e.Tags = []string{}
	}
	return e, true
}
