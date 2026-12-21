package king

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"strconv"
	"strings"

	"cardmaster-local/server/plugin"
)

// declareBotGPT lives in the Go adapter: the vendored C reference has no
// declaration action. It values trump length and connected A/K honours;
// balanced hands with many cashing honours prefer no trump. An ace makes it
// self-lead no trump, otherwise it lets the left establish a suit. Deterministic.
func (b *botPlayer) declareBotGPT(v, l map[string]any) (map[string]any, error) {
	hand, menu, err := declarationInputs(v, l)
	if err != nil {
		return nil, err
	}
	return map[string]any{"set_trump": botGPTDeclarationChoice(hand, menu)}, nil
}

// botGPTDeclarationChoice is shared by live declarations and auction rollouts.
func botGPTDeclarationChoice(hand []Card, menu []map[string]any) map[string]any {
	lengths, honours := map[string]int{}, map[string]int{}
	cash, aces, longest := 0, 0, 0
	for _, c := range hand {
		s := string(c.Suit)
		lengths[s]++
		if c.Rank == Ace {
			honours[s] += 4
			cash += 4
			aces++
		}
		if c.Rank == King {
			honours[s] += 2
			cash += 2
		}
		if lengths[s] > longest {
			longest = lengths[s]
		}
	}
	best, score := 0, -1000
	for i, d := range menu {
		value := 0
		if suit, ok := d["trump"].(string); ok {
			value = 4*lengths[suit] + honours[suit]
		} else {
			value = cash
			if longest <= 4 {
				value += 5
			}
			if (aces > 0) == (d["first_leader"] == "self") {
				value++
			}
		}
		if value > score {
			best, score = i, value
		}
	}
	return menu[best]
}

const botGPTDefaultSamples = 96

type botGPTKind int

const (
	botGPTNoTricks botGPTKind = iota
	botGPTNoHearts
	botGPTNoQueens
	botGPTNoKingsJacks
	botGPTNoKingHearts
	botGPTLastTwo
	botGPTUp
	botGPTDown
)

type botGPTState struct {
	you      int
	kind     botGPTKind
	contract Contract
	trump    *Suit
	hand     []Card

	leader int
	table  []Card
	tricks []Trick

	seen      map[string]bool
	voids     [NSeats][4]bool
	forbidden [NSeats]uint64 // LegalMoves witnesses, including forced K♥ plays
	left      [NSeats]int
}

// botGPTDiagnostics counts how often BotGPTK could not build a decision from the
// public record — completed tricks (`history`), the cards already on the table
// (`trick`), and our own hand. Paulo ruled on 2026-11-23 that the tier must fail
// loudly instead of quietly playing a card off the legal list:
// «make it return a hard error instead of picking "legal moves" from the list. I
// want to know if there is ANY occasion where it fails to choose a move based on
// card history played so far in the game, and what hands are on the table».
// The counters are per bot instance (one instance per seat per hand in live play),
// so a self-play run can report how many decisions were reasoning-backed.
type botGPTDiagnostics struct {
	decisions        int // play decisions attempted by this instance
	viewFailures     int // the view could not be rebuilt into a table state
	sampleFailures   int // hidden-hand deals rejected against the public record
	rolloutFailures  int // sampled deals the engine refused to finish
	partialFailures  int // some legal cards never got a single usable rollout
	noCandidateCases int // no legal card could be evaluated at all (hard error)
	lastFailure      string
}

// Diag returns this instance's BotGPTK counters. It is package-internal on
// purpose: the tier is withheld from the picker, so there is no product surface
// to promise yet.
func (b *botPlayer) Diag() botGPTDiagnostics { return b.diag }

// decidePlayBotGPT chooses a card by Monte Carlo over the deals that are
// consistent with the public record. Every failure to reason is now a hard
// error: no card is ever returned from the legal list without evidence behind
// it. (The one exception is deliberate: the *engine* decides legality, so a card
// is only ever returned if `legal` contains it — the choice among legal cards is
// what must be evidence-backed.)
func (b *botPlayer) decidePlayBotGPT(v map[string]any, l map[string]any) (map[string]any, error) {
	b.diag.decisions++
	rawLegal, _ := l["play"].([]any)
	if len(rawLegal) == 0 {
		return nil, errNoLegalPlay
	}
	legal := make([]Card, 0, len(rawLegal))
	for _, raw := range rawLegal {
		token, ok := raw.(string)
		if !ok {
			continue
		}
		card, err := ParseCard(token)
		if err == nil {
			legal = append(legal, card)
		}
	}
	if len(legal) == 0 {
		return nil, errNoLegalPlay
	}
	state, err := parseBotGPTState(v)
	if err != nil {
		b.diag.viewFailures++
		b.diag.lastFailure = fmt.Sprintf("view: %v", err)
		return nil, fmt.Errorf("bot_gptk: cannot rebuild the table from the public view: %w (%s)",
			err, describeBotGPTState(state))
	}

	type stat struct {
		sum   float64
		count int
	}
	stats := make([]stat, len(legal))
	samplesOK, rolloutsOK := 0, 0
	sampleFailures, rolloutFailures := 0, 0
	for sample := 0; sample < botGPTDefaultSamples; sample++ {
		dealSeed := mixSeed(b.seed, int64(sample+1)*2654435761)
		hands, ok := sampleBotGPTHands(state, rand.New(rand.NewSource(dealSeed)))
		if !ok {
			sampleFailures++
			continue
		}
		samplesOK++
		for i, candidate := range legal {
			rng := rand.New(rand.NewSource(mixSeed(dealSeed, int64(i+1)*114007148193231984)))
			score, ok := rolloutBotGPT(state, hands, candidate, rng)
			if !ok {
				rolloutFailures++
				continue
			}
			rolloutsOK++
			stats[i].sum += float64(score)
			stats[i].count++
		}
	}
	b.diag.sampleFailures += sampleFailures
	b.diag.rolloutFailures += rolloutFailures

	scored := 0
	for i := range stats {
		if stats[i].count > 0 {
			scored++
		}
	}
	if scored == 0 {
		b.diag.noCandidateCases++
		why := "no sampled deal was consistent with the public record"
		if samplesOK > 0 {
			why = "every sampled deal died inside the engine"
		}
		msg := fmt.Sprintf(
			"bot_gptk: cannot score any of the %d legal cards from the public record: %s "+
				"(deals usable %d/%d, deal rejections %d, rollout failures %d) %s",
			len(legal), why, samplesOK, botGPTDefaultSamples, sampleFailures, rolloutFailures,
			describeBotGPTState(state))
		b.diag.lastFailure = msg
		return nil, errors.New(msg)
	}
	if scored < len(legal) {
		// Partial evidence: the cards with no rollout behind them are ranked
		// below every scored card, and the count is kept so a self-play run
		// can see how often reasoning was only partial.
		b.diag.partialFailures++
	}

	best := 0
	bestValue := -1e18
	for i := range legal {
		value := noEvidenceValue
		if stats[i].count > 0 {
			value = stats[i].sum / float64(stats[i].count)
		}
		preferEqual := false
		if stats[i].count > 0 && value == bestValue && state.contract == NoKingOfHearts && len(state.table) > 0 && state.table[0].Suit == Hearts && (legal[i] == KingOfHearts || legal[best] == KingOfHearts) {
			// Equal rollout scores: avoid taking the king, or shed it if covered.
			trick := append(append([]Card(nil), state.table...), KingOfHearts)
			covered := TrickWinner(trick, state.trump) != len(state.table)
			preferEqual = (legal[i] == KingOfHearts) == covered
		}
		if value > bestValue || preferEqual {
			best = i
			bestValue = value
		}
	}
	return map[string]any{"play": legal[best].String()}, nil
}

// noEvidenceValue ranks a legal card that never survived a rollout below every
// card that did, while keeping the choice deterministic (lowest index wins).
const noEvidenceValue = -1e12

// describeBotGPTState renders the reconstruction the bot was working from, so a
// failure names the position that caused it instead of being a bare error.
func describeBotGPTState(state botGPTState) string {
	left := make([]int, NSeats)
	for seat := 0; seat < NSeats; seat++ {
		left[seat] = state.left[seat]
	}
	voids := make([]string, 0, 8)
	for seat := 0; seat < NSeats; seat++ {
		for suitIndex, suit := range []Suit{Clubs, Diamonds, Hearts, Spades} {
			if state.voids[seat][suitIndex] {
				voids = append(voids, fmt.Sprintf("s%d/%s", seat, string(suit)))
			}
		}
	}
	table := make([]string, 0, len(state.table))
	for _, c := range state.table {
		table = append(table, c.String())
	}
	trump := "-"
	if state.trump != nil {
		trump = string(*state.trump)
	}
	return fmt.Sprintf("you=%d hand=%d cards_on_table=%v tricks_done=%d seats_left=%v seen=%d voids={%s} contract=%s trump=%s",
		state.you, len(state.hand), table, len(state.tricks), left, len(state.seen),
		strings.Join(voids, ","), state.contract, trump)
}

func parseBotGPTState(v map[string]any) (botGPTState, error) {
	state := botGPTState{
		you:  asInt(v["you"]),
		seen: map[string]bool{},
	}
	if state.you < 0 || state.you >= NSeats {
		return state, fmt.Errorf("invalid seat")
	}
	if trump, ok := v["trump"].(string); ok && trump != "" {
		s := Suit(trump)
		state.trump = &s
	}
	state.contract = inferPolicyContract(v, state.trump)
	state.kind = contractKind(state.contract)

	handRaw, _ := v["hand"].([]any)
	if len(handRaw) == 0 {
		return state, fmt.Errorf("missing hand")
	}
	for _, raw := range handRaw {
		token, ok := raw.(string)
		if !ok {
			return state, fmt.Errorf("hand entry %v is not a card token", raw)
		}
		card, err := ParseCard(token)
		if err != nil {
			return state, fmt.Errorf("hand card %q: %w", token, err)
		}
		if state.seen[card.String()] {
			return state, fmt.Errorf("hand holds %q twice", token)
		}
		state.hand = append(state.hand, card)
		state.seen[card.String()] = true
	}
	if len(state.hand) == 0 {
		return state, fmt.Errorf("empty hand")
	}

	played := [NSeats]int{}
	history, hasHistory := v["history"]
	if !hasHistory {
		return state, fmt.Errorf("view has no history field")
	}
	if history != nil {
		entries, ok := history.([]any)
		if !ok {
			return state, fmt.Errorf("history is %T, expected a list", history)
		}
		for index, raw := range entries {
			lead, plays, err := parseHistoryTrick(raw)
			if err != nil {
				return state, fmt.Errorf("history trick %d: %w", index, err)
			}
			if len(plays) != NSeats {
				return state, fmt.Errorf("history trick %d has %d plays, expected %d", index, len(plays), NSeats)
			}
			for i, card := range plays {
				seat := (lead + i) % NSeats
				played[seat]++
				if state.seen[card.String()] {
					// The public record cannot show the same card twice: our own
					// hand is part of it, so a repeat means the view is broken and
					// any deal we would sample from it is a guess.
					return state, fmt.Errorf("history trick %d replays %q already in the record", index, card.String())
				}
				if err := state.observeLegalPlay(seat, i, plays[0].Suit, card); err != nil {
					return state, err
				}
				state.seen[card.String()] = true
				if i > 0 && card.Suit != plays[0].Suit {
					state.voids[seat][suitIndex(plays[0].Suit)] = true
				}
			}
			win := (lead + TrickWinner(plays, state.trump)) % NSeats
			state.tricks = append(state.tricks, Trick{Winner: win, Plays: append([]Card(nil), plays...)})
		}
	}

	state.leader = state.you
	if rawTrick, present := v["trick"]; present && rawTrick != nil {
		trick, ok := rawTrick.(map[string]any)
		if !ok {
			return state, fmt.Errorf("trick is %T, expected an object", rawTrick)
		}
		state.leader = asInt(trick["lead"])
		if state.leader < 0 || state.leader >= NSeats {
			return state, fmt.Errorf("trick leader seat %d out of range", state.leader)
		}
		rawPlays, _ := trick["plays"].([]any)
		for i, raw := range rawPlays {
			playMap, ok := raw.(map[string]any)
			if !ok {
				return state, fmt.Errorf("trick play %d is %T, expected an object", i, raw)
			}
			token, _ := playMap["card"].(string)
			card, err := ParseCard(token)
			if err != nil {
				return state, fmt.Errorf("trick play %d card %q: %w", i, token, err)
			}
			if state.seen[card.String()] {
				return state, fmt.Errorf("trick replays %q already in the record", token)
			}
			seat := (state.leader + i) % NSeats
			played[seat]++
			state.table = append(state.table, card)
			if err := state.observeLegalPlay(seat, i, state.table[0].Suit, card); err != nil {
				return state, err
			}
			state.seen[card.String()] = true
			if i > 0 && card.Suit != state.table[0].Suit {
				state.voids[seat][suitIndex(state.table[0].Suit)] = true
			}
		}
	}

	for seat := 0; seat < NSeats; seat++ {
		state.left[seat] = 13 - played[seat]
	}
	state.left[state.you] = len(state.hand)
	for _, card := range state.hand {
		if state.forbidden[state.you]&astraBit(card) != 0 {
			return state, fmt.Errorf("own hand contains %s ruled out by LegalMoves", card)
		}
	}
	if state.left[state.you] < 0 {
		return state, fmt.Errorf("invalid hand size")
	}
	for seat := 0; seat < NSeats; seat++ {
		if state.left[seat] < 0 {
			return state, fmt.Errorf("seat %d recorded as holding %d cards", seat, state.left[seat])
		}
	}
	return state, nil
}

// observeLegalPlay excludes every extra card that would have made the public
// play illegal. Reuse the engine-derived probes, not a second copy of the rules.
func (s *botGPTState) observeLegalPlay(seat, index int, led Suit, card Card) error {
	if s.forbidden[seat]&astraBit(card) != 0 {
		return fmt.Errorf("seat %d plays %s after proving it absent", seat, card)
	}
	lead := 4
	if index > 0 {
		lead = suitOrderIndex(led)
	}
	if witnesses := astraWitnesses()[s.contract]; witnesses != nil {
		s.forbidden[seat] |= witnesses[lead][astraIndex(card)]
	}
	if index == 0 && card.Suit == Hearts && heartsLeadBlocked(s.contract) {
		for _, suit := range []Suit{Clubs, Diamonds, Spades} {
			s.voids[seat][suitIndex(suit)] = true
		}
	}
	return nil
}

// parseHistoryTrick reads one completed trick from the public record. It now
// returns an error rather than a bool: the caller must not keep reasoning on a
// half-read trick.
func parseHistoryTrick(raw any) (int, []Card, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return 0, nil, fmt.Errorf("entry is %T, expected an object", raw)
	}
	lead := asInt(m["lead"])
	if lead < 0 || lead >= NSeats {
		return 0, nil, fmt.Errorf("lead seat %d out of range", lead)
	}
	rawPlays, ok := m["plays"].([]any)
	if !ok {
		return 0, nil, fmt.Errorf("plays is %T, expected a list", m["plays"])
	}
	plays := make([]Card, 0, len(rawPlays))
	for i, entry := range rawPlays {
		var token string
		switch p := entry.(type) {
		case string:
			token = p
		case map[string]any:
			token, _ = p["card"].(string)
		default:
			return 0, nil, fmt.Errorf("play %d is %T, expected a card or an object", i, entry)
		}
		card, err := ParseCard(token)
		if err != nil {
			return 0, nil, fmt.Errorf("play %d card %q: %w", i, token, err)
		}
		plays = append(plays, card)
	}
	if len(plays) == 0 {
		return 0, nil, fmt.Errorf("no plays")
	}
	return lead, plays, nil
}

func contractKind(contract Contract) botGPTKind {
	switch contract {
	case NoTricks:
		return botGPTNoTricks
	case NoHearts:
		return botGPTNoHearts
	case NoQueens:
		return botGPTNoQueens
	case NoKingsJacks:
		return botGPTNoKingsJacks
	case NoKingOfHearts:
		return botGPTNoKingHearts
	case LastTwoTricks:
		return botGPTLastTwo
	case FestaDown:
		return botGPTDown
	default:
		return botGPTUp
	}
}

func sampleBotGPTHands(state botGPTState, rng *rand.Rand) ([][]Card, bool) {
	hands := make([][]Card, NSeats)
	hands[state.you] = append([]Card(nil), state.hand...)

	unknown := make([]Card, 0, 52)
	for _, suit := range []Suit{Clubs, Diamonds, Hearts, Spades} {
		for _, rank := range []Rank{Two, Three, Four, Five, Six, Seven, Eight, Nine, Ten, Jack, Queen, King, Ace} {
			card := Card{Rank: rank, Suit: suit}
			if !state.seen[card.String()] {
				unknown = append(unknown, card)
			}
		}
	}
	slots := make([]int, 0, len(unknown))
	for seat := 0; seat < NSeats; seat++ {
		if seat == state.you {
			continue
		}
		for i := 0; i < state.left[seat]; i++ {
			slots = append(slots, seat)
		}
	}
	if len(slots) != len(unknown) {
		return nil, false
	}
	assigned := make([]Card, len(slots))
	filled := make([]bool, len(slots))
	for _, card := range unknown {
		visited := make([]bool, len(slots))
		if !matchBotGPTCard(card, slots, assigned, filled, visited, state.voids, state.forbidden, rng) {
			return nil, false
		}
	}
	for i, seat := range slots {
		if !filled[i] {
			return nil, false
		}
		hands[seat] = append(hands[seat], assigned[i])
	}
	return hands, true
}

func matchBotGPTCard(card Card, slots []int, assigned []Card, filled []bool, visited []bool, voids [NSeats][4]bool, forbidden [NSeats]uint64, rng *rand.Rand) bool {
	order := rng.Perm(len(slots))
	for _, idx := range order {
		if visited[idx] {
			continue
		}
		seat := slots[idx]
		if voids[seat][suitIndex(card.Suit)] || forbidden[seat]&astraBit(card) != 0 {
			continue
		}
		visited[idx] = true
		if !filled[idx] || matchBotGPTCard(assigned[idx], slots, assigned, filled, visited, voids, forbidden, rng) {
			assigned[idx] = card
			filled[idx] = true
			return true
		}
	}
	return false
}

func rolloutBotGPT(state botGPTState, hands [][]Card, root Card, rng *rand.Rand) (int, bool) {
	table := &Table{
		Hands:    cloneHands(hands),
		Contract: state.contract,
		Trump:    state.trump,
		Leader:   state.leader,
		Plays:    append([]Card(nil), state.table...),
		Tricks:   append([]Trick(nil), state.tricks...),
	}
	// Rollouts already have typed cards; skip the wire JSON round trip while
	// retaining the engine's turn, ownership and legality checks.
	if err := table.playCard(state.you, root); err != nil {
		return 0, false
	}
	for len(table.Tricks) < 13 {
		seat := table.TurnSeat()
		legal, err := table.LegalMoves(seat)
		if err != nil || len(legal) == 0 {
			return 0, false
		}
		card := chooseBotGPTPolicyCard(table, seat, legal, state.kind, rng)
		if err := table.playCard(seat, card); err != nil {
			return 0, false
		}
	}
	scores := table.Scores()
	if state.you < 0 || state.you >= len(scores) {
		return 0, false
	}
	return scores[state.you], true
}

func chooseBotGPTPolicyCard(table *Table, seat int, legal []Card, kind botGPTKind, rng *rand.Rand) Card {
	best := legal[0]
	bestScore := -1e30
	for _, card := range legal {
		score := botGPTPolicyScore(table, seat, card, kind, rng)
		if score > bestScore {
			best = card
			bestScore = score
		}
	}
	return best
}

func botGPTPolicyScore(table *Table, seat int, card Card, kind botGPTKind, rng *rand.Rand) float64 {
	_ = seat
	r := float64(rankStrength[card.Rank] - 2)
	plays := append(append([]Card(nil), table.Plays...), card)
	win := len(table.Plays) > 0 && TrickWinner(plays, table.Trump) == len(plays)-1
	score := 0.0
	if kind == botGPTUp {
		if len(table.Plays) > 0 {
			if win {
				score = 30.0 - r
			} else {
				score = -r * 0.15
			}
		} else {
			score = r * 1.5
		}
		if table.Trump != nil && card.Suit == *table.Trump {
			score -= 1.0
		}
	} else {
		danger := botGPTDanger(kind, plays, len(table.Tricks))
		if len(table.Plays) > 0 {
			if win {
				score = -float64(danger) - 8.0 - r*0.2
			} else {
				score = r * 0.8
			}
		} else {
			score = -r * 1.4
		}
		if len(table.Plays) > 0 && !win {
			switch kind {
			case botGPTNoHearts:
				if card.Suit == Hearts {
					score += 25
				}
			case botGPTNoQueens:
				if card.Rank == Queen {
					score += 55
				}
			case botGPTNoKingsJacks:
				if card.Rank == Jack || card.Rank == King {
					score += 35
				}
			case botGPTNoKingHearts:
				if card == KingOfHearts {
					score += 170
				}
			}
		}
	}
	score += float64(rng.Intn(1000)) / 1000.0
	return score
}

func botGPTDanger(kind botGPTKind, trick []Card, trickIndex int) int {
	switch kind {
	case botGPTNoTricks:
		return 20
	case botGPTLastTwo:
		if trickIndex >= 11 {
			return 90
		}
		return 8
	case botGPTNoHearts:
		return 20 * countCards(trick, func(c Card) bool { return c.Suit == Hearts })
	case botGPTNoQueens:
		return 50 * countCards(trick, func(c Card) bool { return c.Rank == Queen })
	case botGPTNoKingsJacks:
		return 30 * countCards(trick, func(c Card) bool { return c.Rank == King || c.Rank == Jack })
	case botGPTNoKingHearts:
		for _, card := range trick {
			if card == KingOfHearts {
				return 160
			}
		}
	}
	return 0
}

func tablePlayCard(table *Table, seat int, card Card) error {
	payload, err := json.Marshal(map[string]string{"card": card.String()})
	if err != nil {
		return err
	}
	step := plugin.Step{
		Kind: plugin.KindPlay,
		Fields: map[string]json.RawMessage{
			"seat":    json.RawMessage(strconv.Itoa(seat)),
			"payload": payload,
		},
	}
	return table.Play(step)
}

func cloneHands(hands [][]Card) [][]Card {
	out := make([][]Card, len(hands))
	for i := range hands {
		out[i] = append([]Card(nil), hands[i]...)
	}
	return out
}

func suitIndex(suit Suit) int {
	switch suit {
	case Clubs:
		return 0
	case Diamonds:
		return 1
	case Hearts:
		return 2
	case Spades:
		return 3
	default:
		return 0
	}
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
