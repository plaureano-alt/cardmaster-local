package bridge

import "fmt"

// CallExplanation is public partnership information, not a disclosure of a
// bot's cards. MeaningKey is stable for localization; Tags describe the promise.
type CallExplanation struct {
	ConventionID string   `json:"convention_id"`
	MeaningKey   string   `json:"meaning_key"`
	Tags         []string `json:"tags"`
}

// ExplainedBot supplements plugin.BotPlayer without changing its wire move.
// Hosts can retain the explanation alongside a call for review and tooltips.
type ExplainedBot interface {
	DecideWithExplanation(view, legal any) (map[string]any, CallExplanation, error)
}

type conventionChoice struct {
	code        string
	explanation CallExplanation
}

func meaning(code, id, key string, tags ...string) conventionChoice {
	return conventionChoice{code, CallExplanation{id, key, tags}}
}

// conventionAuction keeps doubles in the transcript: a partner's takeout
// double is a forcing action even though it is not a contract bid.
type conventionAuction struct {
	h             almiranteHolding
	a             almiranteAuction
	you           Player
	offered       map[string]bool
	mine, partner []Call
	first, last   almiranteCall
	vulnerable    bool
}

func (c conventionAuction) cheapest(s Suit, floor int) string {
	for level := floor; level <= 7; level++ {
		code := almiranteBid(level, s)
		if c.offered[code] {
			return code
		}
	}
	return ""
}

func (c conventionAuction) longest(exclude Suit) Suit {
	best := Clubs
	if best == exclude {
		best = Diamonds
	}
	for s := Clubs; s <= Spades; s++ {
		if s != exclude && (c.h.length(s) > c.h.length(best) || c.h.length(s) == c.h.length(best) && almiranteMajor(s)) {
			best = s
		}
	}
	return best
}

func (c conventionAuction) agreed() Suit {
	// A raise, Jacoby 2NT, or a completed major transfer establishes trumps.
	for i, x := range c.a {
		if x.seat.NS() != c.you.NS() || x.Kind != CallBid || !almiranteMajor(x.Suit) {
			continue
		}
		for _, y := range c.a[i+1:] {
			if y.seat != x.seat.Partner() || y.Kind != CallBid {
				continue
			}
			if y.Suit == x.Suit || x.Level == 1 && y.Call == BidCall(2, NoTrump) {
				return x.Suit
			}
		}
	}
	return NoTrump
}

func (c conventionAuction) open() conventionChoice {
	h, p := c.h, c.h.hcp()
	s := c.longest(NoTrump)
	switch {
	case p >= 22 || h.playingTricks() >= 9:
		return meaning("2C", "strong-2c", "strong artificial opening", "forcing", "22+ HCP or 9+ tricks")
	case h.balanced() && p >= 20 && p <= 21:
		return meaning("2NT", "natural", "balanced opening", "20-21 HCP")
	case h.balanced() && p >= 15 && p <= 17:
		return meaning("1NT", "natural", "balanced opening", "15-17 HCP", "may contain a five-card major")
	case p >= 12:
		return meaning(almiranteBid(1, h.openingSuit()), "natural", "one-level opening", "12+ HCP", "five-card majors", "better minor")
	case p >= 5 && p <= 10 && h.length(s) >= 7:
		return meaning(almiranteBid(3, s), "preempt", "seven-card preempt", "5-10 HCP")
	case p >= 5 && p <= 10 && s != Clubs && h.length(s) == 6:
		return meaning(almiranteBid(2, s), "weak-two", "six-card preempt", "5-10 HCP")
	default:
		return meaning("P", "natural", "insufficient opening values")
	}
}

func (c conventionAuction) ntResponse(open Call, interference bool) conventionChoice {
	h, p, base := c.h, c.h.hcp(), open.Level+1
	if interference {
		return meaning("2NT", "lebensohl", "relay to three clubs", "forcing", "competitive notrump response")
	}
	texasFloor := 10
	if open.Level == 2 { texasFloor = 6 }
	for _, s := range []Suit{Hearts, Spades} {
		if h.length(s) >= 6 && p >= texasFloor && p <= 15 {
			return meaning(almiranteBid(4, s-1), "texas", "transfer to game in the next major", "six-card major", "forcing")
		}
	}
	if p+map[int]int{1: 16, 2: 20}[open.Level] >= 33 {
		return meaning("4C", "gerber", "asks for aces over notrump", "forcing")
	}
	// With game values and 5-4 majors, Stayman followed by Smolen keeps
	// the strong hand declarer. Otherwise transfer a five-card major.
	staymanFloor := 8
	if open.Level == 2 {
		staymanFloor = 4
	}
	if p >= staymanFloor && (h.length(Hearts) == 4 || h.length(Spades) == 4) {
		return meaning(almiranteBid(base, Clubs), "stayman", "asks for a four-card major", "forcing", "8+ HCP")
	}
	for _, s := range []Suit{Spades, Hearts} {
		if h.length(s) >= 5 {
			return meaning(almiranteBid(base, s-1), "jacoby-transfer", "transfer to the next major", "five-card major", "forcing")
		}
	}
	if open.Level == 1 && h.length(Clubs) >= 6 {
		return meaning("2NT", "minor-transfer", "transfer to three clubs", "forcing", "six-card clubs")
	}
	if p >= 10 || open.Level == 2 && p >= 4 {
		return meaning("3NT", "natural", "notrump game")
	}
	if p >= 8 {
		return meaning("2C", "stayman", "invitational relay before two notrump", "forcing", "may lack a major")
	}
	return meaning("P", "natural", "notrump signoff")
}

func (c conventionAuction) respond(open Call) conventionChoice {
	h, p := c.h, c.h.hcp()
	if open.Suit == NoTrump && open.Level <= 2 {
		return c.ntResponse(open, false)
	}
	if open == BidCall(2, Clubs) {
		for _, s := range []Suit{Hearts, Spades} {
			if p >= 8 && h.length(s) >= 5 {
				return meaning(almiranteBid(2, s), "strong-2c", "positive suit response", "8+ HCP", "five-card suit", "game force")
			}
		}
		if p >= 8 && h.balanced() {
			return meaning("2NT", "strong-2c", "positive balanced response", "8+ HCP", "game force")
		}
		return meaning("2D", "strong-2c", "artificial waiting response", "forcing", "0-7 HCP or no positive suit")
	}
	if open.Level == 2 {
		if h.length(open.Suit) >= 4 && p <= 10 {
			return meaning(almiranteBid(4, open.Suit), "weak-two", "preemptive raise", "four-card support")
		}
		if p >= 15 {
			return meaning("2NT", "ogust", "asks strength and suit quality", "forcing")
		}
		return meaning("P", "weak-two", "preempt signoff")
	}
	if open.Level >= 3 {
		return meaning("P", "preempt", "preempt signoff")
	}
	if c.last.seat.NS() != c.you.NS() {
		if c.h.length(open.Suit) >= 4 && almiranteMajor(open.Suit) && !c.vulnerable && p >= 6 && p <= 12 && c.last.Level <= 3 {
			return meaning(c.cheapest(open.Suit, c.last.Level), "competitive-raise", "compete with a nine-card major fit")
		}
		return meaning("P", "natural", "no safe competitive response")
	}
	if almiranteMajor(open.Suit) {
		n := h.length(open.Suit)
		if n >= 4 && p >= 13 {
			return meaning("2NT", "jacoby-2nt", "game-forcing major raise", "four-card support", "13+ HCP", "game force")
		}
		// Balanced three-card limit raises start with forcing 1NT, then
		// jump to 3M; direct 3M retains a four-card/distributional fit.
		if n >= 3 && (n >= 4 || !h.balanced()) && p >= 10 && p <= 12 {
			return meaning(almiranteBid(3, open.Suit), "limit-raise", "invitational major raise", "three-card support", "10-12 points")
		}
		if n >= 3 && p >= 6 && p <= 9 {
			return meaning(almiranteBid(2, open.Suit), "simple-raise", "constructive major raise", "three-card support", "6-9 points")
		}
		if open.Suit == Hearts && h.length(Spades) >= 4 && p >= 6 {
			return meaning("1S", "one-over-one", "natural spade response", "four-card spades", "forcing")
		}
		if p >= 13 {
			for _, s := range []Suit{Hearts, Diamonds, Clubs} {
				if s == open.Suit || s == Hearts && open.Suit != Spades {
					continue
				}
				n := 4
				if s == Hearts {
					n = 5
				}
				if h.length(s) >= n {
					return meaning(almiranteBid(2, s), "two-over-one", "natural game-forcing response", "game force")
				}
			}
			return meaning("2C", "two-over-one", "game-forcing club response", "game force", "may be three cards")
		}
		if p >= 6 {
			return meaning("1NT", "forcing-1nt", "forcing notrump response", "6-12 HCP", "forcing one round")
		}
		return meaning("P", "natural", "insufficient response values")
	}
	if p >= 6 {
		for _, s := range []Suit{Hearts, Spades} {
			if h.length(s) >= 4 {
				return meaning(almiranteBid(1, s), "one-over-one", "up-the-line major response", "four-card major", "forcing")
			}
		}
		if p >= 13 {
			return meaning("3NT", "natural", "notrump game")
		}
		if p >= 10 {
			return meaning("2NT", "natural", "invitational notrump response")
		}
		return meaning("1NT", "natural", "limited notrump response")
	}
	return meaning("P", "natural", "insufficient response values")
}

func (c conventionAuction) slamReply(last Call) (conventionChoice, bool) {
	if last == BidCall(4, Clubs) && c.first.Suit == NoTrump {
		aces := 0
		for s := Clubs; s <= Spades; s++ {
			if c.h.has(s, Ace) {
				aces++
			}
		}
		steps := []Suit{Diamonds, Hearts, Spades, NoTrump, Diamonds}
		return meaning(almiranteBid(4, steps[aces]), "gerber", "ace-count reply", "0/4, 1, 2, 3 steps"), true
	}
	if last != BidCall(4, NoTrump) || c.agreed() == NoTrump {
		return conventionChoice{}, false
	}
	s := c.agreed()
	keys := 0
	for suit := Clubs; suit <= Spades; suit++ {
		if c.h.has(suit, Ace) {
			keys++
		}
	}
	if c.h.has(s, King) {
		keys++
	}
	if c.last.seat.NS() != c.you.NS() && c.last.Level >= 5 {
		if keys == 0 {
			return meaning("X", "rkcb-dopi", "zero keycards", "double zero"), true
		}
		if keys == 1 {
			return meaning("P", "rkcb-dopi", "one keycard", "pass one"), true
		}
		// Remaining DOPI steps start at the cheapest available bid.
		step := keys - 2
		for level := c.last.Level; level <= 7; level++ {
			for strain := Clubs; strain <= NoTrump; strain++ {
				code := almiranteBid(level, strain)
				if c.offered[code] {
					if step == 0 {
						return meaning(code, "rkcb-dopi", "keycard step reply"), true
					}
					step--
				}
			}
		}
	}
	code := "5C"
	switch keys {
	case 1, 4:
		code = "5D"
	case 2, 5:
		code = "5H"
		if c.h.has(s, Queen) {
			code = "5S"
		}
	}
	return meaning(code, "rkcb-0314", "keycard-count reply", "0/3, 1/4, 2/5 without queen, 2/5 with queen"), true
}

func (c conventionAuction) ntContested() bool {
	for _, x := range c.a {
		if x.seat.NS() != c.you.NS() && x.Kind == CallBid && x.Level >= 2 {
			return true
		}
	}
	return false
}

func (c conventionAuction) ntContinuation() (conventionChoice, bool) {
	open := c.first.Call
	if open.Suit != NoTrump || open.Level > 2 || c.first.seat.NS() != c.you.NS() {
		return conventionChoice{}, false
	}
	base := open.Level + 1
	if c.first.seat == c.you && len(c.partner) > 0 {
		response := c.partner[len(c.partner)-1]
		if len(c.partner) == 1 {
			switch response {
			case BidCall(base, Clubs):
				s := Diamonds
				if c.h.length(Hearts) >= 4 {
					s = Hearts
				} else if c.h.length(Spades) >= 4 {
					s = Spades
				}
				return meaning(almiranteBid(base, s), "stayman", "major-suit enquiry reply", "diamonds denies a four-card major"), true
			case BidCall(base, Diamonds), BidCall(base, Hearts):
				s, level := response.Suit+1, base
				if open.Level == 1 && c.h.hcp() == 17 && c.h.length(s) >= 4 {
					level++
				}
				return meaning(almiranteBid(level, s), "jacoby-transfer", "complete transfer or superaccept", "four-card support and maximum for superaccept"), true
			case BidCall(4, Diamonds), BidCall(4, Hearts):
				return meaning(almiranteBid(4, response.Suit+1), "texas", "complete game transfer", "forcing"), true
			case BidCall(2, NoTrump):
				if open.Level == 1 {
					if c.ntContested() {
						return meaning("3C", "lebensohl", "complete relay to three clubs", "forcing"), true
					}
					return meaning("3C", "minor-transfer", "complete club transfer", "forcing"), true
				}
			}
		}
		// Smolen: responder jumps in the FOUR-card major after denial.
		if len(c.partner) >= 2 && c.partner[0] == BidCall(base, Clubs) && response.Level == 3 && almiranteMajor(response.Suit) {
			long := Hearts
			if response.Suit == Hearts {
				long = Spades
			}
			if c.h.length(long) >= 3 {
				return meaning(almiranteBid(4, long), "smolen", "place game in responder's five-card major"), true
			}
			return meaning("3NT", "smolen", "no fit for responder's five-card major"), true
		}
	}
	if c.first.seat == c.you.Partner() && len(c.mine) == 1 && len(c.partner) >= 2 {
		response, rebid := c.mine[0], c.partner[1]
		if response == BidCall(2, NoTrump) && rebid == BidCall(3, Clubs) && c.ntContested() {
			return meaning(c.cheapest(c.longest(NoTrump), 3), "lebensohl", "natural continuation after club relay"), true
		}
		if response == BidCall(base, Clubs) {
			if rebid.Suit == Diamonds {
				if c.h.hcp() >= 10 && c.h.length(Spades) == 5 && c.h.length(Hearts) == 4 {
					return meaning("3H", "smolen", "four hearts and five spades", "game force"), true
				}
				if c.h.hcp() >= 10 && c.h.length(Hearts) == 5 && c.h.length(Spades) == 4 {
					return meaning("3S", "smolen", "four spades and five hearts", "game force"), true
				}
			} else if c.h.length(rebid.Suit) >= 4 {
				level := 4
				if c.h.hcp() < 10 && open.Level == 1 {
					level = 3
				}
				return meaning(almiranteBid(level, rebid.Suit), "stayman", "raise the discovered major fit"), true
			}
			if c.h.hcp() <= 9 && open.Level == 1 {
				return meaning("2NT", "stayman", "invitational balanced continuation", "8-9 HCP"), true
			}
			return meaning("3NT", "stayman", "game without a major fit"), true
		}
		if response == BidCall(base, Diamonds) || response == BidCall(base, Hearts) {
			s := response.Suit + 1
			if c.h.hcp() >= 10 {
				return meaning(almiranteBid(4, s), "jacoby-transfer", "game after transfer"), true
			}
			if c.h.hcp() >= 8 {
				return meaning(almiranteBid(3, s), "jacoby-transfer", "invitational transfer continuation"), true
			}
			return meaning("P", "jacoby-transfer", "weak transfer signoff"), true
		}
	}
	if c.first.seat == c.you && len(c.partner) == 2 && c.partner[0] == BidCall(base, Clubs) && c.partner[1] == BidCall(2, NoTrump) {
		if c.h.hcp() >= 16 {
			return meaning("3NT", "stayman", "accept notrump invitation"), true
		}
		return meaning("P", "stayman", "decline notrump invitation"), true
	}
	return conventionChoice{}, false
}

func (c conventionAuction) continuation() conventionChoice {
	h, p, open := c.h, c.h.hcp(), c.first.Call
	last := c.partner[len(c.partner)-1]
	if choice, ok := c.slamReply(last); ok {
		return choice
	}
	if choice, ok := c.ntContinuation(); ok {
		return choice
	}
	if len(c.mine) > 0 && c.mine[len(c.mine)-1] == BidCall(4, NoTrump) && c.agreed() != NoTrump && last.Level == 5 {
		keys := 0
		for s := Clubs; s <= Spades; s++ {
			if h.has(s, Ace) {
				keys++
			}
		}
		if h.has(c.agreed(), King) {
			keys++
		}
		reply := 0
		switch last.Suit {
		case Clubs:
			if keys <= 2 {
				reply = 3
			}
		case Diamonds:
			reply = 1
			if keys <= 1 {
				reply = 4
			}
		case Hearts, Spades:
			reply = 2
		}
		level := 5
		if keys+reply >= 4 {
			level = 6
		}
		return meaning(almiranteBid(level, c.agreed()), "rkcb-0314", "place contract after keycard reply")
	}
	if len(c.mine) > 0 && c.mine[len(c.mine)-1] == BidCall(4, Clubs) && open.Suit == NoTrump {
		aces := 0
		for s := Clubs; s <= Spades; s++ {
			if h.has(s, Ace) {
				aces++
			}
		}
		reply := int(last.Suit) - int(Diamonds)
		if reply == 0 && aces == 0 {
			reply = 4
		}
		level := 4
		if aces+reply >= 4 {
			level = 6
		}
		return meaning(almiranteBid(level, NoTrump), "gerber", "place notrump contract after ace reply")
	}
	if last.Level >= 5 || last.Level >= 4 && almiranteMajor(last.Suit) || last.Level >= 3 && last.Suit == NoTrump {
		return meaning("P", "natural", "game reached")
	}
	if c.first.seat == c.you && open == BidCall(2, Clubs) && len(c.mine) >= 2 {
		return c.placeGame()
	}
	if c.gameForce() && c.agreed()!=NoTrump && len(c.mine)>=2 && last.Level==3 && last.Suit!=c.agreed() && p>=18 { return meaning("4NT", "rkcb-0314", "keycard ask after control cue", "forcing") }
	if c.first.seat == c.you {
		if open == BidCall(2, Clubs) && len(c.mine) == 1 {
			if last == BidCall(2, NoTrump) && h.balanced() {
				if p >= 25 {
					return meaning("6NT", "strong-2c", "slam opposite positive balanced response")
				}
				return meaning("3NT", "strong-2c", "game opposite positive balanced response")
			}
			if h.balanced() {
				return meaning("2NT", "strong-2c", "balanced strong rebid", "22-24 HCP", "forcing over waiting")
			}
			return meaning(c.cheapest(c.longest(NoTrump), 2), "strong-2c", "natural strong rebid", "forcing")
		}
		if open.Level == 2 && open.Suit != NoTrump && last == BidCall(2, NoTrump) {
			// Ogust: minimum/poor, minimum/good, maximum/poor, maximum/good.
			step := 0
			if p >= 8 {
				step = 2
			}
			if h.topRun(open.Suit) >= 2 {
				step++
			}
			return meaning(almiranteBid(3, Suit(step)), "ogust", "strength and suit-quality reply", "forcing")
		}
		if almiranteMajor(open.Suit) && len(c.partner) == 1 && last == BidCall(2, NoTrump) {
			for s := Clubs; s <= Spades; s++ {
				if s != open.Suit && h.length(s) <= 1 {
					return meaning(almiranteBid(3, s), "jacoby-2nt", "shortness in bid suit", "game force")
				}
			}
			if p >= 18 {
				return meaning(almiranteBid(3, open.Suit), "jacoby-2nt", "extra values without shortness", "game force")
			}
			if p >= 15 {
				return meaning("3NT", "jacoby-2nt", "medium balanced opener", "game force")
			}
			return meaning(almiranteBid(4, open.Suit), "jacoby-2nt", "minimum without shortness")
		}
		if last.Suit == open.Suit && last.Level <= 3 && almiranteMajor(open.Suit) {
			if p >= 18 || p >= 16 && last.Level == 3 {
				return meaning("4NT", "rkcb-0314", "asks for five keycards", "0314", "forcing")
			}
			if last.Level == 3 && p >= 14 {
				return meaning(almiranteBid(4, open.Suit), "limit-raise", "accept game invitation")
			}
			if last.Level == 2 && p >= 16 {
				return meaning(almiranteBid(3, open.Suit), "simple-raise", "invite game")
			}
			return meaning("P", "natural", "decline raise invitation")
		}
		if len(c.partner) == 1 && last == BidCall(1, NoTrump) && !almiranteMajor(open.Suit) {
			if p >= 18 {
				return meaning("3NT", "natural", "raise limited notrump response to game")
			}
			return meaning("P", "natural", "minimum opposite limited notrump response")
		}
		if len(c.partner) == 1 && last.Level == 1 && last.Suit != NoTrump && h.length(last.Suit) >= 4 {
			level := 2
			if p >= 16 {
				level = 3
			}
			if p >= 19 {
				level = 4
			}
			return meaning(almiranteBid(level, last.Suit), "one-over-one", "raise responder's major", "four-card support")
		}
		if len(c.partner) == 1 && last == BidCall(1, NoTrump) && almiranteMajor(open.Suit) {
			for s := Clubs; s < open.Suit; s++ {
				if h.length(s) >= 4 {
					return meaning(almiranteBid(2, s), "forcing-1nt", "mandatory natural opener rebid", "four-card side suit")
				}
			}
			if h.length(open.Suit) >= 6 {
				return meaning(almiranteBid(2, open.Suit), "forcing-1nt", "rebid six-card major")
			}
			s := Clubs
			if open.Suit == Hearts && h.length(Diamonds) > h.length(Clubs) {
				s = Diamonds
			}
			return meaning(almiranteBid(2, s), "forcing-1nt", "mandatory minor rebid", "may be three cards")
		}
		if c.gameForce() {
			if len(c.mine) == 1 {
				return meaning(c.cheapest(open.Suit, 2), "two-over-one", "patient opener rebid", "game force")
			}
			return c.placeGame()
		}
		if len(c.partner) == 1 && last.Level == 1 && last.Suit != NoTrump {
			if h.balanced() {
				return meaning("1NT", "one-over-one", "balanced minimum rebid", "12-14 HCP")
			}
			for s := Clubs; s <= Spades; s++ {
				if s != open.Suit && h.length(s) >= 4 && c.offered[almiranteBid(1, s)] {
					return meaning(almiranteBid(1, s), "one-over-one", "natural second suit", "forcing")
				}
			}
			return meaning(c.cheapest(open.Suit, 2), "one-over-one", "rebid opening suit")
		}
	} else {
		if len(c.mine)==1 && c.mine[0]==BidCall(2,NoTrump) && almiranteMajor(open.Suit) {
			if p>=18 { return meaning("4NT", "rkcb-0314", "asks keycards after game-forcing raise", "forcing") }
			if p>=16 && last.Level==3 && last.Suit<=Diamonds {
				for suit:=Clubs;suit<=Spades;suit++ {
					if suit==open.Suit || !(h.has(suit,Ace)||h.has(suit,King)) { continue }
					code:=c.cheapest(suit,3);bid,err:=ParseCall(code)
					if err==nil && (bid.Level<4 || bid.Level==4 && bid.Suit<open.Suit) { return meaning(code, "cue-bid", "slam control cue after agreed major", "first- or second-round control", "forcing") }
				}
			}
		}
		if len(c.mine) == 1 && c.mine[0] == BidCall(1, NoTrump) && almiranteMajor(open.Suit) && h.length(open.Suit) == 3 && p >= 10 && p <= 12 {
			return meaning(almiranteBid(3, open.Suit), "limit-raise", "delayed three-card limit raise after forcing notrump")
		}
		if c.gameForce() {
			return c.placeGame()
		}
		if len(c.mine) == 1 && c.mine[0].Level == 1 && c.mine[0].Suit != NoTrump && last.Suit == c.mine[0].Suit && last.Level == 2 && p >= 13 {
			return meaning(almiranteBid(4, last.Suit), "one-over-one", "responder accepts game with extra values")
		}
		if open == BidCall(2, Clubs) && len(c.mine) == 1 {
			if last.Suit == NoTrump {
				return c.ntResponse(last, false)
			}
			if p <= 3 && last.Level == 2 {
				return meaning("3C", "strong-2c", "second negative", "forcing")
			}
			return c.placeGame()
		}
	}
	return meaning("P", "natural", "nonforcing signoff")
}

func (c conventionAuction) gameForce() bool {
	if c.first.Level != 1 || !almiranteMajor(c.first.Suit) {
		return false
	}
	var response Call
	if c.first.seat == c.you && len(c.partner) > 0 {
		response = c.partner[0]
	} else if c.first.seat == c.you.Partner() && len(c.mine) > 0 {
		response = c.mine[0]
	}
	return response.Level == 2 && response.Suit != c.first.Suit && (response.Suit != NoTrump || response == BidCall(2, NoTrump))
}

func (c conventionAuction) placeGame() conventionChoice {
	// Stop forcing once a game contract has actually been reached.
	if c.last.seat.NS() == c.you.NS() && (c.last.Level >= 5 || c.last.Level >= 4 && almiranteMajor(c.last.Suit) || c.last.Level >= 3 && c.last.Suit == NoTrump) {
		return meaning("P", "natural", "game reached")
	}
	s := c.agreed()
	if s == NoTrump {
		for _, p := range c.partner {
			if almiranteMajor(p.Suit) && c.h.length(p.Suit) >= 3 {
				s = p.Suit
				break
			}
		}
	}
	if s != NoTrump {
		return meaning(almiranteBid(4, s), "two-over-one", "place major-suit game", "game force")
	}
	for _, suit := range []Suit{Hearts, Spades} {
		if c.h.length(suit) >= 6 && c.offered[almiranteBid(4, suit)] {
			return meaning(almiranteBid(4, suit), "two-over-one", "place game in long major")
		}
	}
	if c.last.Level == 4 && c.last.Suit <= Diamonds && c.h.length(c.last.Suit) >= 3 {
		return meaning(almiranteBid(5, c.last.Suit), "two-over-one", "complete minor-suit game force")
	}
	// Do not claim 3NT with an unguarded suit: show a real long suit.
	stopped := true
	for suit := Clubs; suit <= Spades; suit++ {
		if !c.h.stopper(suit) {
			stopped = false
		}
	}
	if !stopped {
		for _, p := range c.mine {
			if p.Suit != NoTrump && c.h.length(p.Suit) >= 5 && c.last.Level < 3 {
				return meaning(c.cheapest(p.Suit, 3), "two-over-one", "show length while game-forced", "game force")
			}
		}
	}
	return meaning("3NT", "two-over-one", "place notrump game", "game force")
}

func (c conventionAuction) takeoutReply(opp Call) conventionChoice {
	p := c.h.hcp()
	if p >= 12 {
		return meaning(c.cheapest(opp.Suit, opp.Level+1), "takeout-double", "forcing cuebid advance", "12+ HCP", "forcing")
	}
	if c.h.balanced() && c.h.stopper(opp.Suit) {
		level := 1
		if p >= 9 {
			level = 2
		}
		if p >= 6 && c.offered[almiranteBid(level, NoTrump)] {
			return meaning(almiranteBid(level, NoTrump), "takeout-double", "notrump advance with stopper")
		}
	}
	s := c.longest(opp.Suit)
	code := c.cheapest(s, 1)
	if p >= 9 && code != "" {
		level := int(code[0]-'0') + 1
		code = almiranteBid(level, s)
	}
	return meaning(code, "takeout-double", "mandatory suit advance", "0-8 cheapest; 9-11 jump")
}

func (c conventionAuction) compete() conventionChoice {
	h, p, opp := c.h, c.h.hcp(), c.last.Call
	if opp.Suit == NoTrump {
		certain := 0
		for s := Clubs; s <= Spades; s++ {
			certain += h.topRun(s)
			if opp.Level >= 3 && h.length(s) >= 5 && h.topRun(s) >= 3 {
				return meaning("X", "penalty-double", "lead-directing penalty double with a strong long suit")
			}
		}
		if opp.Level >= 3 && certain >= 14-(opp.Level+6) {
			return meaning("X", "penalty-double", "enough cashing tricks to defeat contract")
		}
		if opp.Level == 1 && p >= 16 {
			return meaning("X", "penalty-double", "penalty double of notrump", "16+ HCP")
		}
		return meaning("P", "natural", "no notrump defense")
	}
	if opp.Level == 1 && p >= 5 && p <= 17 {
		if !almiranteMajor(opp.Suit) && h.length(Hearts) >= 5 && h.length(Spades) >= 5 || almiranteMajor(opp.Suit) && h.length(Hearts+Spades-opp.Suit) >= 5 && (h.length(Clubs) >= 5 || h.length(Diamonds) >= 5) {
			return meaning(almiranteBid(2, opp.Suit), "michaels", "five-five two-suited cuebid", "both majors over minor; other major and minor over major")
		}
		lowest := []Suit{}
		for s := Clubs; s <= Spades; s++ {
			if s != opp.Suit {
				lowest = append(lowest, s)
			}
		}
		if h.length(lowest[0]) >= 5 && h.length(lowest[1]) >= 5 {
			return meaning("2NT", "unusual-2nt", "five-five lowest unbid suits")
		}
	}
	if opp.Level == 1 && p >= 15 && p <= 18 && h.balanced() && h.stopper(opp.Suit) {
		return meaning("1NT", "natural-overcall", "balanced notrump overcall", "15-18 HCP", "stopper")
	}
	for _, s := range []Suit{Spades, Hearts, Diamonds, Clubs} {
		if s == opp.Suit || h.length(s) < 5 {
			continue
		}
		code := c.cheapest(s, 1)
		if code == "" {
			continue
		}
		level := int(code[0] - '0')
		good := h.has(s, Ace) || h.has(s, King) || h.has(s, Queen) && h.has(s, Jack)
		if level <= 2 && good && p >= 8 && p <= 17 && (level == 1 || p >= 10) {
			return meaning(code, "natural-overcall", "natural suit overcall", "five-card suit", "8-17 at one; 10-17 at two")
		}
	}
	short := h.length(opp.Suit) <= 2
	for s := Clubs; s <= Spades; s++ {
		if s != opp.Suit && h.length(s) < 3 {
			short = false
		}
	}
	if p >= 12 && short && opp.Level <= 3 {
		return meaning("X", "takeout-double", "support for unbid suits", "forcing partner response")
	}
	if opp.Level >= 3 && h.length(opp.Suit) >= 4 && p >= 16 {
		return meaning("X", "penalty-double", "defensive values and trump strength")
	}
	return meaning("P", "natural", "no competitive action")
}

// A strong 2C-2D-2NT rebid also turns on the notrump system. Strip only
// the artificial prefix; from here the same Stayman/transfers/asks apply.
func (c conventionAuction) afterStrongNT() (conventionAuction,bool) {
	if c.first.Call != BidCall(2,Clubs) { return c,false }
	for i,x:=range c.a {
		if x.seat==c.first.seat && x.Call==BidCall(2,NoTrump) {
			c.a=c.a[i:];c.first,c.last,c.mine,c.partner=c.a.bids(c.you)
			return c,true
		}
	}
	return c,false
}

func (c conventionAuction) choose() conventionChoice {
	if nt,ok:=c.afterStrongNT();ok { return nt.choose() }
	if c.first.Kind != CallBid {
		return c.open()
	}
	// Honor partner's double, not merely partner's last contract bid.
	for i := len(c.a) - 1; i >= 0; i-- {
		x := c.a[i]
		if x.seat == c.you {
			break
		}
		if x.seat == c.you.Partner() && x.Kind == CallDouble && c.first.Suit != NoTrump && c.first.Level <= 3 {
			if c.first.seat.NS() != c.you.NS() {
				return c.takeoutReply(c.first.Call)
			}
			for _, s := range []Suit{Spades, Hearts} {
				if s != c.last.Suit && c.h.length(s) >= 4 {
					return meaning(c.cheapest(s, 1), "negative-double", "mandatory major-suit rebid")
				}
			}
			return meaning(c.cheapest(c.first.Suit, 2), "negative-double", "mandatory opener rebid")
		}
	}
	if len(c.partner) > 0 {
		last := c.partner[len(c.partner)-1]
		if choice, ok := c.slamReply(last); ok {
			return choice
		}
		if c.first.seat.NS() == c.you.NS() {
			if len(c.mine) == 0 {
				if c.first.Suit == NoTrump && c.first.Level <= 2 {
					interference := c.last.seat.NS() != c.you.NS() && c.last.Kind == CallBid
					return c.ntResponse(c.first.Call, interference)
				}
				if c.last.seat.NS() != c.you.NS() && c.last.Level <= 3 && c.last.Suit <= Spades {
					unbid := false
					for _, s := range []Suit{Hearts, Spades} {
						if s != c.first.Suit && s != c.last.Suit && c.h.length(s) >= 4 {
							unbid = true
						}
					}
					floor := 6
					if c.last.Level == 2 {
						floor = 8
					}
					if c.last.Level == 3 {
						floor = 10
					}
					if unbid && c.h.hcp() >= floor {
						return meaning("X", "negative-double", "unbid major support", "forcing", "through three spades")
					}
				}
				return c.respond(c.first.Call)
			}
			return c.continuation()
		}
		// A cheap advance to our takeout double promises no values.
		for _, x := range c.a {
			if x.seat == c.you && x.Kind == CallDouble {
				return meaning("P", "takeout-double", "minimum doubler opposite forced advance")
			}
		}
		// A natural overcall advance is not a response to their opening.
		if len(c.mine) == 0 && last.Suit != NoTrump && c.h.length(last.Suit) >= 3 && c.h.hcp() >= 6 && (!c.vulnerable || c.last.seat.NS() == c.you.NS()) {
			return meaning(c.cheapest(last.Suit, last.Level+1), "natural-overcall", "support partner's overcall")
		}
		return meaning("P", "natural", "competitive signoff")
	}
	if c.first.seat.NS() != c.you.NS() {
		return c.compete()
	}
	return meaning("P", "natural", "nonforcing signoff")
}

func conventionContext(view, legal map[string]any) (conventionAuction, error) {
	var c conventionAuction
	var err error
	c.you, _ = almiranteSeat(view["you"])
	dealer, ok := almiranteSeat(view["dealer"])
	if !ok {
		return c, fmt.Errorf("missing dealer")
	}
	if _, ok := almiranteSeat(view["you"]); !ok {
		return c, fmt.Errorf("missing seat")
	}
	if c.h, err = almiranteHand(view["hand"]); err != nil {
		return c, err
	}
	if c.h.length(Clubs)+c.h.length(Diamonds)+c.h.length(Hearts)+c.h.length(Spades) != 13 {
		return c, fmt.Errorf("auction needs a 13-card hand")
	}
	if c.a, err = almiranteCalls(view["calls"], dealer); err != nil {
		return c, err
	}
	c.first, c.last, c.mine, c.partner = c.a.bids(c.you)
	vul, _ := view["vul"].(map[string]any)
	key := "ew"
	if c.you.NS() {
		key = "ns"
	}
	c.vulnerable, _ = vul[key].(bool)
	c.offered = map[string]bool{"P": legal["pass"] == true}
	bids, err := timoneiroStrings(legal["bid"])
	if err != nil {
		return c, err
	}
	for _, bid := range bids {
		c.offered[bid] = true
	}
	return c, nil
}

// ChooseConventionCall is the single auction entry point for all Bridge tiers.
func ChooseConventionCall(view, legal map[string]any) (Call, CallExplanation, error) {
	c, err := conventionContext(view, legal)
	if err != nil {
		return Call{}, CallExplanation{}, err
	}
	choice := c.choose()
	if !c.offered[choice.code] {
		if c.first.Kind != CallBid {
			return Call{}, CallExplanation{}, fmt.Errorf("opening call %s missing from host offer", choice.code)
		}
		// Interference can remove the uncontested route. Preserve a live
		// force with the cheapest legal natural continuation, never a
		// random higher bid; otherwise the safe competitive action is pass.
		forcing := c.gameForce()
		switch choice.explanation.ConventionID {
		case "forcing-1nt", "strong-2c", "takeout-double", "negative-double", "jacoby-2nt":
			forcing = true
		}
		gameReached := c.last.Level >= 5 || c.last.Level >= 4 && almiranteMajor(c.last.Suit) || c.last.Level >= 3 && c.last.Suit == NoTrump
		if forcing && !gameReached {
			s := c.longest(NoTrump)
			if wanted, err := ParseCall(choice.code); err == nil && wanted.Kind == CallBid {
				s = wanted.Suit
			}
			choice.code = c.cheapest(s, 1)
			choice.explanation.MeaningKey = "natural continuation after interference"
		} else {
			choice = meaning("P", "natural", "competitive signoff; uncontested route unavailable")
		}
		if !c.offered[choice.code] {
			return Call{}, CallExplanation{}, fmt.Errorf("no legal convention continuation")
		}
	}
	if choice.code == "P" {
		return PassCall, choice.explanation, nil
	}
	call, err := ParseCall(choice.code)
	return call, choice.explanation, err
}

func conventionMove(view, legal map[string]any) (map[string]any, CallExplanation, error) {
	call, explanation, err := ChooseConventionCall(view, legal)
	if err != nil {
		return nil, explanation, err
	}
	if call == PassCall {
		return map[string]any{"pass": true}, explanation, nil
	}
	return map[string]any{"bid": call.String()}, explanation, nil
}

// DescribeCall explains a call from public auction context only. The same
// convention parser is used for all tiers; no private hand is needed by hosts.
func DescribeCall(view map[string]any, call Call) CallExplanation {
	// Evaluate the convention with a synthetic offer and the supplied view.
	// Classification is independent of whether this bot would choose the call.
	return describeConventionCall(view, call)
}
