package sueca

import (
	"fmt"
	"math/rand"
)

const botGPTDefaultSamples = 128

type botGPTState struct {
	you      int
	trump    Suit
	hand     []Card
	lead     int
	history  []Trick
	table    []Play
	left     [Seats]int
	voids    [Seats][4]bool
	deadSlot int
	seen     map[Card]bool
	// dealer and turnedCard are the public Gitea #149 fact: until the dealer's
	// turned card is played it sits face up and the dealer must still hold it.
	dealer     int
	turnedCard Card
	hasTurned  bool
}

type botGPTStat struct {
	sum   float64
	count int
}

func (b *bot) decidePlayBotGPT(view map[string]any, legal []Card) (map[string]any, error) {
	state, err := parseBotGPTState(view)
	if err != nil {
		return nil, err
	}
	stats := make([]botGPTStat, len(legal))
	for sample := 0; sample < botGPTDefaultSamples; sample++ {
		dealSeed := mixSeed(b.seed, int64(sample+1)*2654435761)
		hands, ok := sampleBotGPTHands(state, rand.New(rand.NewSource(dealSeed)))
		if !ok {
			continue
		}
		for i, candidate := range legal {
			rng := rand.New(rand.NewSource(mixSeed(dealSeed, int64(i+1)*114007148193231984)))
			score, ok := rolloutBotGPT(state, hands, candidate, rng)
			if !ok {
				continue
			}
			stats[i].sum += score
			stats[i].count++
		}
	}
	best := -1
	bestValue := -1e18
	for i := range legal {
		if stats[i].count == 0 {
			continue
		}
		value := stats[i].sum / float64(stats[i].count)
		if best < 0 || value > bestValue {
			best = i
			bestValue = value
		}
	}
	if best < 0 {
		return nil, fmt.Errorf("bot_gpts: no feasible hidden-card allocation")
	}
	return map[string]any{"play": legal[best].String()}, nil
}

func parseBotGPTState(view map[string]any) (botGPTState, error) {
	state := botGPTState{seen: map[Card]bool{}}
	phase, _ := view["phase"].(string)
	if phase != "" && phase != "playing" {
		return state, fmt.Errorf("bot_gpts: unsupported phase %q", phase)
	}
	state.you = asInt(view["you"])
	if state.you < 0 || state.you >= Seats {
		return state, fmt.Errorf("bot_gpts: invalid seat")
	}
	trumpRaw, ok := view["trump"].(string)
	if !ok || !isValidSuit(Suit(trumpRaw)) {
		return state, fmt.Errorf("bot_gpts: invalid trump")
	}
	state.trump = Suit(trumpRaw)
	if tc, ok := view["trump_card"].(string); ok && tc != "" {
		card, err := ParseCard(tc)
		if err != nil || card.Suit != state.trump {
			return state, fmt.Errorf("bot_gpts: invalid trump_card %q", tc)
		}
		dealer := asInt(view["dealer"])
		if _, has := view["dealer"]; !has || dealer < 0 || dealer >= Seats {
			return state, fmt.Errorf("bot_gpts: trump_card without a valid dealer")
		}
		state.turnedCard, state.hasTurned, state.dealer = card, true, dealer
	}
	handRaw, ok := view["hand"].([]any)
	if !ok || len(handRaw) == 0 || len(handRaw) > CardsPerSeat {
		return state, fmt.Errorf("bot_gpts: invalid hand")
	}
	for _, raw := range handRaw {
		token, ok := raw.(string)
		if !ok {
			return state, fmt.Errorf("bot_gpts: hand token type %T", raw)
		}
		card, err := ParseCard(token)
		if err != nil {
			return state, fmt.Errorf("bot_gpts: parse hand card %q: %w", token, err)
		}
		if state.seen[card] {
			return state, fmt.Errorf("bot_gpts: repeated visible card %s", card.String())
		}
		state.seen[card] = true
		state.hand = append(state.hand, card)
	}
	played := [Seats]int{}
	historyKnown := false
	if rawHistory, hasHistory := view["history"]; hasHistory {
		historyKnown = true
		if rawHistory != nil {
			list, ok := rawHistory.([]any)
			if !ok {
				return state, fmt.Errorf("bot_gpts: history type %T", rawHistory)
			}
			for i, raw := range list {
				trick, err := parseHistoryTrick(raw, state.trump)
				if err != nil {
					return state, fmt.Errorf("bot_gpts: history trick %d: %w", i, err)
				}
				for j, play := range trick.Plays {
					if state.seen[play.Card] {
						return state, fmt.Errorf("bot_gpts: duplicate visible card %s", play.Card.String())
					}
					state.seen[play.Card] = true
					played[play.Seat]++
					if j > 0 && play.Card.Suit != trick.Plays[0].Card.Suit {
						state.voids[play.Seat][suitIndex(trick.Plays[0].Card.Suit)] = true
					}
				}
				state.history = append(state.history, trick)
			}
		}
	}
	state.lead = state.you
	if trick, ok := view["trick"].(map[string]any); ok && trick != nil {
		state.lead = asInt(trick["lead"])
		if state.lead < 0 || state.lead >= Seats {
			return state, fmt.Errorf("bot_gpts: invalid trick lead")
		}
		rawPlays, ok := trick["plays"].([]any)
		if !ok || len(rawPlays) > Seats-1 {
			return state, fmt.Errorf("bot_gpts: invalid trick plays")
		}
		wantSeat := state.lead
		for i, raw := range rawPlays {
			playMap, ok := raw.(map[string]any)
			if !ok {
				return state, fmt.Errorf("bot_gpts: trick play type %T", raw)
			}
			seat := asInt(playMap["seat"])
			if seat != wantSeat {
				return state, fmt.Errorf("bot_gpts: trick seat order mismatch")
			}
			token, ok := playMap["card"].(string)
			if !ok {
				return state, fmt.Errorf("bot_gpts: trick card token type")
			}
			card, err := ParseCard(token)
			if err != nil {
				return state, fmt.Errorf("bot_gpts: parse trick card %q: %w", token, err)
			}
			if state.seen[card] {
				return state, fmt.Errorf("bot_gpts: duplicate visible card %s", card.String())
			}
			state.seen[card] = true
			state.table = append(state.table, Play{Seat: seat, Card: card})
			played[seat]++
			if i > 0 && card.Suit != state.table[0].Card.Suit {
				state.voids[seat][suitIndex(state.table[0].Card.Suit)] = true
			}
			wantSeat = rightOf(wantSeat)
		}
		expect := state.lead
		for i := 0; i < len(state.table); i++ {
			expect = rightOf(expect)
		}
		if expect != state.you {
			return state, fmt.Errorf("bot_gpts: seat/turn mismatch")
		}
	}
	if historyKnown {
		for seat := 0; seat < Seats; seat++ {
			state.left[seat] = CardsPerSeat - played[seat]
			if state.left[seat] < 0 {
				return state, fmt.Errorf("bot_gpts: infeasible hand sizes")
			}
		}
		if state.left[state.you] != len(state.hand) {
			return state, fmt.Errorf("bot_gpts: history/hand mismatch")
		}
	} else {
		n := len(state.hand)
		for seat := 0; seat < Seats; seat++ {
			state.left[seat] = n
		}
		for _, play := range state.table {
			state.left[play.Seat]--
			if state.left[play.Seat] < 0 {
				return state, fmt.Errorf("bot_gpts: infeasible hand sizes")
			}
		}
		state.left[state.you] = n
	}
	if state.hasTurned {
		inHand := false
		for _, card := range state.hand {
			inHand = inHand || card == state.turnedCard
		}
		if (state.seen[state.turnedCard] && !inHand) || (inHand && state.you != state.dealer) ||
			(state.you == state.dealer && !inHand) || state.left[state.dealer] == 0 ||
			state.voids[state.dealer][suitIndex(state.trump)] {
			return state, fmt.Errorf("bot_gpts: trump_card conflicts with public ownership or void evidence")
		}
	}
	oppCards := 0
	for seat := 0; seat < Seats; seat++ {
		if seat == state.you {
			continue
		}
		oppCards += state.left[seat]
	}
	state.deadSlot = DeckSize - len(state.seen) - oppCards
	if state.deadSlot < 0 {
		return state, fmt.Errorf("bot_gpts: infeasible visible state")
	}
	return state, nil
}

func parseHistoryTrick(raw any, trump Suit) (Trick, error) {
	entry, ok := raw.(map[string]any)
	if !ok {
		return Trick{}, fmt.Errorf("entry type %T", raw)
	}
	lead := asInt(entry["lead"])
	if lead < 0 || lead >= Seats {
		return Trick{}, fmt.Errorf("invalid lead")
	}
	winner := asInt(entry["winner"])
	if winner < 0 || winner >= Seats {
		return Trick{}, fmt.Errorf("invalid winner")
	}
	rawPlays, ok := entry["plays"].([]any)
	if !ok || len(rawPlays) != Seats {
		return Trick{}, fmt.Errorf("invalid plays")
	}
	plays := make([]Play, 0, len(rawPlays))
	cards := make([]Play, 0, len(rawPlays))
	wantSeat := lead
	for i, rawPlay := range rawPlays {
		playMap, ok := rawPlay.(map[string]any)
		if !ok {
			return Trick{}, fmt.Errorf("play %d type %T", i, rawPlay)
		}
		seat := asInt(playMap["seat"])
		if seat != wantSeat {
			return Trick{}, fmt.Errorf("play %d seat order mismatch", i)
		}
		token, ok := playMap["card"].(string)
		if !ok {
			return Trick{}, fmt.Errorf("play %d card token type", i)
		}
		card, err := ParseCard(token)
		if err != nil {
			return Trick{}, fmt.Errorf("play %d card %q: %w", i, token, err)
		}
		play := Play{Seat: seat, Card: card}
		plays = append(plays, play)
		cards = append(cards, play)
		wantSeat = rightOf(wantSeat)
	}
	win := TrickWinner(cards, trump)
	if win != winner {
		return Trick{}, fmt.Errorf("winner mismatch")
	}
	return Trick{Lead: lead, Winner: winner, Plays: plays}, nil
}

// sampleBotGPTHands draws the three hidden hands uniformly among every deal
// consistent with the public evidence (hand sizes, show-out voids and the
// dealer's face-up turned card). It counts completions with a DP over the
// unknown cards (ways[i][a][b][c] = deals of cards i.. given the seats' free
// slots), then samples card by card in proportion to those counts, so there is
// no ordering bias and no retry.
func sampleBotGPTHands(state botGPTState, rng *rand.Rand) ([Seats][]Card, bool) {
	var hands [Seats][]Card
	hands[state.you] = append([]Card(nil), state.hand...)
	unknown := make([]Card, 0, DeckSize)
	for _, suit := range suitOrder {
		for _, rank := range rankOrder {
			card := Card{Rank: rank, Suit: suit}
			if !state.seen[card] {
				unknown = append(unknown, card)
			}
		}
	}
	var opp [3]int
	k := 0
	for seat := 0; seat < Seats; seat++ {
		if seat != state.you {
			opp[k] = seat
			k++
		}
	}
	caps := [3]int{state.left[opp[0]], state.left[opp[1]], state.left[opp[2]]}
	n := len(unknown)
	if caps[0]+caps[1]+caps[2]+state.deadSlot != n {
		return hands, false
	}
	// allowed[i][j]: card i may go to opponent j (j == 3: the dead slots).
	allowed := make([][4]bool, n)
	for i, card := range unknown {
		for j := 0; j < 3; j++ {
			allowed[i][j] = !state.voids[opp[j]][suitIndex(card.Suit)]
		}
		allowed[i][3] = state.deadSlot > 0
		if state.hasTurned && card == state.turnedCard {
			// The dealer holds the face-up card until it is played.
			for j := 0; j < 4; j++ {
				allowed[i][j] = allowed[i][j] && j < 3 && opp[j] == state.dealer
			}
		}
	}
	d1, d2, d3 := caps[0]+1, caps[1]+1, caps[2]+1
	size := d1 * d2 * d3
	idx := func(a, b, c int) int { return (a*d2+b)*d3 + c }
	ways := make([][]float64, n+1)
	for i := range ways {
		ways[i] = make([]float64, size)
	}
	ways[n][idx(0, 0, 0)] = 1
	for i := n - 1; i >= 0; i-- {
		rest := n - i // cards i..n-1 still to place
		for a := 0; a < d1; a++ {
			for b := 0; b < d2; b++ {
				for c := 0; c < d3; c++ {
					dead := rest - a - b - c
					if dead < 0 {
						continue
					}
					w := 0.0
					if allowed[i][0] && a > 0 {
						w += ways[i+1][idx(a-1, b, c)]
					}
					if allowed[i][1] && b > 0 {
						w += ways[i+1][idx(a, b-1, c)]
					}
					if allowed[i][2] && c > 0 {
						w += ways[i+1][idx(a, b, c-1)]
					}
					if allowed[i][3] && dead > 0 {
						w += ways[i+1][idx(a, b, c)]
					}
					ways[i][idx(a, b, c)] = w
				}
			}
		}
	}
	a, b, c := caps[0], caps[1], caps[2]
	if ways[0][idx(a, b, c)] == 0 {
		return hands, false
	}
	for i, card := range unknown {
		var w [4]float64
		total := 0.0
		dead := (n - i) - a - b - c
		if allowed[i][0] && a > 0 {
			w[0] = ways[i+1][idx(a-1, b, c)]
		}
		if allowed[i][1] && b > 0 {
			w[1] = ways[i+1][idx(a, b-1, c)]
		}
		if allowed[i][2] && c > 0 {
			w[2] = ways[i+1][idx(a, b, c-1)]
		}
		if allowed[i][3] && dead > 0 {
			w[3] = ways[i+1][idx(a, b, c)]
		}
		for _, x := range w {
			total += x
		}
		if total == 0 {
			return hands, false
		}
		pick := rng.Float64() * total
		choice := 3
		for j := 0; j < 4; j++ {
			if w[j] == 0 {
				continue
			}
			choice = j
			if pick < w[j] {
				break
			}
			pick -= w[j]
		}
		switch choice {
		case 0:
			a--
		case 1:
			b--
		case 2:
			c--
		}
		if choice < 3 {
			hands[opp[choice]] = append(hands[opp[choice]], card)
		}
	}
	for seat := 0; seat < Seats; seat++ {
		if len(hands[seat]) != state.left[seat] {
			return hands, false
		}
	}
	return hands, true
}

func rolloutBotGPT(state botGPTState, hands [Seats][]Card, root Card, rng *rand.Rand) (float64, bool) {
	table := &Table{
		Trump:  state.trump,
		Leader: state.lead,
		Turn:   state.you,
		Hands:  hands,
		Tricks: append([]Trick(nil), state.history...),
		Current: append([]Play(nil),
			state.table...,
		),
	}
	if state.hasTurned {
		table.Dealer, table.TrumpCard = state.dealer, state.turnedCard
	}
	if err := table.Play(state.you, root); err != nil {
		return 0, false
	}
	for !allHandsEmpty(table.Hands) || len(table.Current) > 0 {
		seat := table.Turn
		legal, err := table.LegalMoves(seat)
		if err != nil || len(legal) == 0 {
			return 0, false
		}
		card := chooseBotGPTPolicyCard(table, seat, legal, rng)
		if err := table.Play(seat, card); err != nil {
			return 0, false
		}
	}
	you := teamOf(state.you)
	opp := 1 - you
	pts := [2]int{}
	tw := [2]int{}
	for _, trick := range table.Tricks {
		team := teamOf(trick.Winner)
		tw[team]++
		for _, play := range trick.Plays {
			pts[team] += CardPoints(play.Card)
		}
	}
	// Sueca pays risks, not points: 61 wins one, 91 two, all ten tricks four.
	// Rank rollouts by the risk swing, with the point margin as a tiebreak.
	risks := botGPTHandRisks(pts, tw)
	return float64((risks[you]-risks[opp])*100 + (pts[you] - pts[opp])), true
}

// botGPTHandRisks mirrors Table.settleHand's thresholds for a finished hand.
func botGPTHandRisks(pts, tw [2]int) [2]int {
	var risks [2]int
	switch {
	case pts[0] == pts[1]:
	case tw[0] == TricksPerHand:
		risks[0] = 4
	case tw[1] == TricksPerHand:
		risks[1] = 4
	default:
		win := 0
		if pts[1] > pts[0] {
			win = 1
		}
		risks[win] = 1
		if pts[win] >= 91 {
			risks[win] = 2
		}
	}
	return risks
}

// botGPTPolicyCtx contains only public evidence and the actor's own hand.
type botGPTPolicyCtx struct {
	pts        [2]int
	seen       [4]uint16
	voids      [Seats][4]bool
	dealer     int
	turnedCard Card
	hasTurned  bool
}

func rankBit(r Rank) uint16 { return 1 << uint(rankStrength[r]-1) }

func newBotGPTPolicyCtx(table *Table, seat int) botGPTPolicyCtx {
	ctx := botGPTPolicyCtx{dealer: table.Dealer, turnedCard: table.TrumpCard, hasTurned: table.TrumpCard != (Card{})}
	observe := func(plays []Play) {
		for i, play := range plays {
			ctx.seen[suitIndex(play.Card.Suit)] |= rankBit(play.Card.Rank)
			if i > 0 && play.Card.Suit != plays[0].Card.Suit {
				ctx.voids[play.Seat][suitIndex(plays[0].Card.Suit)] = true
			}
			if play.Card == ctx.turnedCard {
				ctx.hasTurned = false
			}
		}
	}
	for _, trick := range table.Tricks {
		team := teamOf(trick.Winner)
		for _, play := range trick.Plays {
			ctx.pts[team] += CardPoints(play.Card)
		}
		observe(trick.Plays)
	}
	observe(table.Current)
	for _, card := range table.Hands[seat] {
		ctx.seen[suitIndex(card.Suit)] |= rankBit(card.Rank)
	}
	return ctx
}

// ruffThreat considers only opponents still to act, using public voids and
// unseen trumps; the exposed trump can only be held by its dealer.
func (c botGPTPolicyCtx) ruffThreat(table *Table, seat int, winning Card) bool {
	led := table.Current[0].Card.Suit
	if led == table.Trump {
		return false
	}
	for next := rightOf(seat); next != table.Current[0].Seat; next = rightOf(next) {
		if teamOf(next) == teamOf(seat) || !c.voids[next][suitIndex(led)] || c.voids[next][suitIndex(table.Trump)] {
			continue
		}
		for _, rank := range rankOrder {
			card := Card{Rank: rank, Suit: table.Trump}
			if winning.Suit == table.Trump && rankStrength[rank] <= rankStrength[winning.Rank] {
				continue
			}
			if c.hasTurned && card == c.turnedCard {
				if next == c.dealer {
					return true
				}
				continue
			}
			if c.seen[suitIndex(table.Trump)]&rankBit(rank) == 0 {
				return true
			}
		}
	}
	return false
}

// outranked reports whether some card of card's suit that this seat has not
// seen would beat it.
func (c botGPTPolicyCtx) outranked(card Card) bool {
	for _, rank := range rankOrder {
		if rankStrength[rank] > rankStrength[card.Rank] && c.seen[suitIndex(card.Suit)]&rankBit(rank) == 0 {
			return true
		}
	}
	return false
}

// unseenTrumps counts trumps this seat has not seen.
func (c botGPTPolicyCtx) unseenOf(suit Suit) int {
	n := 0
	for _, rank := range rankOrder {
		if c.seen[suitIndex(suit)]&rankBit(rank) == 0 {
			n++
		}
	}
	return n
}

func chooseBotGPTPolicyCard(table *Table, seat int, legal []Card, rng *rand.Rand) Card {
	ctx := newBotGPTPolicyCtx(table, seat)
	best := legal[0]
	bestScore := -1e30
	for _, card := range legal {
		score := botGPTPolicyScore(table, ctx, seat, card, rng)
		if score > bestScore {
			best = card
			bestScore = score
		}
	}
	return best
}

func botGPTPolicyScore(table *Table, ctx botGPTPolicyCtx, seat int, card Card, rng *rand.Rand) float64 {
	you := teamOf(seat)
	opp := 1 - you
	pts := ctx.pts
	r := float64(rankStrength[card.Rank] - 1)
	isTrump := card.Suit == table.Trump
	score := 0.0
	if len(table.Current) == 0 {
		ahead := pts[you] - pts[opp]
		if ahead < 0 {
			score += float64(CardPoints(card))*1.5 + r*0.8
		} else {
			score += float64(CardPoints(card))*0.8 + r*0.3
		}
		// Never lead a point card into an unseen higher card of its suit
		// (the 7 into the unseen Ace): it only feeds the trick to them.
		if ctx.outranked(card) {
			score -= float64(CardPoints(card)) * 3
		}
		if isTrump {
			// Trumps are led to draw the rest out, not by default: only a
			// master trump while we hold more than are still out.
			own := 0
			for _, c := range table.Hands[seat] {
				if c.Suit == table.Trump {
					own++
				}
			}
			if !ctx.outranked(card) && own > ctx.unseenOf(table.Trump) {
				score += 4.0
			} else {
				score -= 4.0 + r*0.5
			}
		}
	} else {
		winnerSeat := TrickWinner(table.Current, table.Trump)
		beforeWinner := teamOf(winnerSeat)
		next := append(append([]Play(nil), table.Current...), Play{Seat: seat, Card: card})
		afterWinner := teamOf(TrickWinner(next, table.Trump))
		trickPoints := 0
		for _, p := range next {
			trickPoints += CardPoints(p.Card)
		}
		if beforeWinner == you {
			// Partner holds the trick. Feed points only when it is safe (we
			// are last, or his card cannot be beaten); never smear a trump on
			// him, and duck low instead of overtaking him.
			var winning Card
			remaining := ctx
			for _, p := range table.Current {
				if p.Seat == winnerSeat {
					winning = p.Card
				}
				// The dealer cannot play the exposed card after already acting.
				if ctx.hasTurned && p.Seat == ctx.dealer {
					remaining.seen[suitIndex(ctx.turnedCard.Suit)] |= rankBit(ctx.turnedCard.Rank)
				}
			}
			safe := len(table.Current) == Seats-1 || (!remaining.outranked(winning) && !ctx.ruffThreat(table, seat, winning))
			if afterWinner == you {
				score += 30.0
				switch {
				case isTrump:
					score -= 40.0 + r*2
				case safe:
					score += float64(trickPoints) * 3.0
				default:
					score += float64(trickPoints-CardPoints(card)) * 3.0
				}
				score -= r * 1.5
			} else {
				score -= 35.0
			}
		} else if afterWinner == you {
			score += 30.0 + float64(trickPoints)*3.0 + 40.0
			score -= r * 0.35
			if isTrump && trickPoints-CardPoints(card) == 0 {
				// Do not spend a trump on an empty trick.
				score -= 8.0 + r
			}
		} else {
			score -= 10.0 + float64(trickPoints)*2.0
			score -= float64(CardPoints(card)) * 2.5
			if isTrump {
				// Losing anyway: throw the side card, keep the trump.
				score -= 12.0 + r*0.5
			} else {
				score -= r * 0.2
			}
		}
	}
	score += float64(rng.Intn(1000)) / 1000.0
	return score
}

func allHandsEmpty(hands [Seats][]Card) bool {
	for _, hand := range hands {
		if len(hand) > 0 {
			return false
		}
	}
	return true
}

func mixSeed(a, b int64) int64 {
	x := uint64(a) ^ uint64(b)
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	x *= 0xc4ceb9fe1a85ec53
	x ^= x >> 33
	if x == 0 {
		return 1
	}
	return int64(x)
}
