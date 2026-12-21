package sueca

import (
	"fmt"
	"sort"
)

// BotTierMestre is provisional: its display name and ladder rung are unassigned.
const BotTierMestre = "bot_mestre"

// mestreMemory contains only evidence from the public bot view, never a deal or
// a sampled hidden hand. Unlike BotGPTS this policy does no rollout search.
type mestreMemory struct {
	you     int
	trump   Suit
	hand    []Card
	current []Play
	history []Trick
	spent   map[Card]bool
	void    [Seats][4]bool
}

func mestrePlays(raw any) ([]Play, error) {
	rows, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("bot_mestre: invalid plays")
	}
	plays := make([]Play, 0, len(rows))
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("bot_mestre: invalid play")
		}
		seat := asInt(row["seat"])
		token, _ := row["card"].(string)
		card, err := ParseCard(token)
		if err != nil || seat < 0 || seat >= Seats {
			return nil, fmt.Errorf("bot_mestre: invalid seat/card")
		}
		plays = append(plays, Play{Seat: seat, Card: card})
	}
	return plays, nil
}

func readMestreMemory(view map[string]any) (mestreMemory, error) {
	m := mestreMemory{spent: make(map[Card]bool)}
	phase, _ := view["phase"].(string)
	m.you = asInt(view["you"])
	trump, _ := view["trump"].(string)
	m.trump = Suit(trump)
	if phase != "playing" || m.you < 0 || m.you >= Seats || !isValidSuit(m.trump) {
		return m, fmt.Errorf("bot_mestre: invalid phase/seat/trump")
	}
	hand, ok := view["hand"].([]any)
	if !ok || len(hand) == 0 {
		return m, fmt.Errorf("bot_mestre: missing hand")
	}
	for _, raw := range hand {
		token, _ := raw.(string)
		card, err := ParseCard(token)
		if err != nil {
			return m, fmt.Errorf("bot_mestre: invalid hand card")
		}
		m.hand = append(m.hand, card)
	}
	history, ok := view["history"].([]any)
	if !ok {
		return m, fmt.Errorf("bot_mestre: missing history")
	}
	for _, raw := range history {
		row, ok := raw.(map[string]any)
		if !ok {
			return m, fmt.Errorf("bot_mestre: invalid history trick")
		}
		plays, err := mestrePlays(row["plays"])
		if err != nil || len(plays) != Seats {
			return m, fmt.Errorf("bot_mestre: incomplete history trick")
		}
		m.history = append(m.history, Trick{Lead: asInt(row["lead"]), Winner: asInt(row["winner"]), Plays: plays})
		m.observe(plays)
	}
	if raw, exists := view["trick"]; exists && raw != nil {
		row, ok := raw.(map[string]any)
		if !ok {
			return m, fmt.Errorf("bot_mestre: invalid current trick")
		}
		var err error
		m.current, err = mestrePlays(row["plays"])
		if err != nil || len(m.current) >= Seats {
			return m, fmt.Errorf("bot_mestre: invalid current plays")
		}
		m.observe(m.current)
	}
	return m, nil
}

func (m *mestreMemory) observe(plays []Play) {
	if len(plays) == 0 {
		return
	}
	for _, play := range plays {
		m.spent[play.Card] = true
		// Evidence: a seat's off-suit play in history/current trick proves
		// that seat void in the led suit (Sueca requires following suit).
		if play.Card.Suit != plays[0].Card.Suit {
			m.void[play.Seat][suitIndex(plays[0].Card.Suit)] = true
		}
	}
}

// dead reports that no opponent can follow suit: both showed out of it, or
// every card of the suit is already spent or in our own hand (suit exhaustion),
// so a card led there can only be ruffed, never followed.
func (m mestreMemory) dead(suit Suit) bool {
	if m.void[(m.you+1)%Seats][suitIndex(suit)] && m.void[(m.you+3)%Seats][suitIndex(suit)] {
		return true
	}
	return m.unseen(suit) == 0
}

// unseen counts the cards of suit that are neither spent nor in our hand, i.e.
// the ones the other three seats may still hold.
func (m mestreMemory) unseen(suit Suit) int {
	n := len(rankOrder)
	for _, rank := range rankOrder {
		card := Card{Rank: rank, Suit: suit}
		if m.spent[card] || containsCard(m.hand, card) {
			n--
		}
	}
	return n
}

// trumpLeadWorthwhile says whether cashing a trump master is sound: only when
// we hold more trumps than the opposition can still have, so the lead draws
// them out instead of burning an honour for nothing.
func (m mestreMemory) trumpLeadWorthwhile() bool {
	out := m.unseen(m.trump)
	own := 0
	for _, c := range m.hand {
		if c.Suit == m.trump {
			own++
		}
	}
	return out > 0 && own > out
}

func (m mestreMemory) master(card Card) bool {
	for _, rank := range rankOrder {
		higher := Card{Rank: rank, Suit: card.Suit}
		if rankStrength[rank] <= rankStrength[card.Rank] || m.spent[higher] {
			continue
		}
		owned := false
		for _, own := range m.hand {
			owned = owned || own == higher
		}
		if !owned {
			return false
		}
	}
	return true
}

func decideMestre(view map[string]any, legal []Card) (map[string]any, error) {
	m, err := readMestreMemory(view)
	if err != nil {
		return nil, err
	}
	// Only the supplied legal set is ranked; hand/history never reconstruct it.
	choices := append([]Card(nil), legal...)
	sort.Slice(choices, func(i, j int) bool { return lessCard(choices[i], choices[j]) })
	best, bestScore := choices[0], -1e9
	for _, card := range choices {
		score := m.score(card)
		// Stable rank-then-suit ordering makes ties independent of legal order.
		if score > bestScore {
			best, bestScore = card, score
		}
	}
	return map[string]any{"play": best.String()}, nil
}

func (m mestreMemory) score(card Card) float64 {
	strength := float64(rankStrength[card.Rank])
	points := float64(CardPoints(card))
	// Evidence: partner just trumped a suit that both opponents showed out
	// of in history. With only trumps left, return the lowest rather than
	// overtake partner's current winner or burn a high control on lead.
	if len(m.history) > 0 && (len(m.current) == 0 || TrickWinner(m.current, m.trump) == (m.you+2)%Seats) {
		last := m.history[len(m.history)-1]
		onlyTrumps := true
		for _, own := range m.hand {
			onlyTrumps = onlyTrumps && own.Suit == m.trump
		}
		if onlyTrumps && last.Winner == (m.you+2)%Seats && m.dead(last.Plays[0].Card.Suit) {
			for _, play := range last.Plays {
				if play.Seat == last.Winner && play.Card.Suit == m.trump {
					return -strength
				}
			}
		}
	}
	if len(m.current) == 0 {
		// Evidence: hand/trump. Without a known winner, probe with a small
		// non-trump rather than expose points or draw partner's trumps.
		score := -strength - 2*points
		if card.Suit == m.trump {
			score -= 8
		}
		// Evidence: history show-outs by BOTH opponents. Avoid giving a
		// free ruff in this dead side suit; prefer a still-live suit.
		if card.Suit != m.trump && m.dead(card.Suit) {
			score -= 100
		}
		// Evidence: spent ranks in history plus our hand. Cash the cheapest
		// established master, including a former second-highest card once
		// the feared higher card is spent; retain a higher equivalent winner.
		// Trump masters are cashed only when that draws the remaining trumps.
		if m.master(card) && !m.dead(card.Suit) && (card.Suit != m.trump || m.trumpLeadWorthwhile()) {
			score += 60
		}
		return score
	}
	partner := (m.you + 2) % Seats
	winner := TrickWinner(m.current, m.trump)
	after := append(append([]Play(nil), m.current...), Play{Seat: m.you, Card: card})
	newWinner := TrickWinner(after, m.trump)
	pot := 0
	for _, play := range m.current {
		pot += CardPoints(play.Card)
	}
	// Evidence: current trick's winner and remaining seats; history's voids
	// and spent ranks establish whether partner's winning card is safe.
	safePartner := winner == partner
	winning := Card{}
	for _, play := range m.current {
		if play.Seat == winner {
			winning = play.Card
		}
	}
	if safePartner && len(m.current) < 3 {
		safePartner = m.master(winning)
		// Sueca plays anti-clockwise: the seats still to act after us are
		// rightOf(you), rightOf(rightOf(you)), ... up to the leader. (The old
		// clockwise walk checked the seat that had already played.)
		for seat := rightOf(m.you); seat != m.current[0].Seat; seat = rightOf(seat) {
			if seat%2 != m.you%2 && winning.Suit != m.trump && m.void[seat][suitIndex(m.current[0].Card.Suit)] {
				safePartner = false
			}
		}
	}
	if safePartner {
		// Evidence: partner securely owns the current trick. Feed points,
		// but do not spend a trump just to overtake partner.
		if card.Suit == m.trump {
			// Never smear or overtake with a trump: the points are ours
			// anyway, so keep the cheapest trump and the honours.
			return -strength - 45
		}
		return 4*points - strength
	}
	if winner == partner && card.Suit == m.trump && winning.Suit != m.trump {
		// Partner is winning but not provably safe: ruffing his card is
		// still a waste; duck with the cheapest legal card instead.
		return -strength - 40
	}
	if newWinner == m.you {
		// Evidence: current opposing winner and pot. Overtrump cheaply for
		// valuable points, not with an expensive control for an empty trick.
		score := 25 + 2*float64(pot) - strength - points
		if card.Suit == m.trump {
			score -= 12
			if pot < 5 && points > 0 {
				score -= 35
			}
		}
		return score
	}
	// Evidence: no capture with this legal card. Discard small side cards;
	// keep trumps and point cards rather than donating them to opponents.
	score := -strength - 3*points
	if card.Suit == m.trump {
		score -= 25
	}
	return score
}
