package sueca

import (
	"fmt"
	"math/rand"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestBotGPTDeterministicForSameSeedAndState(t *testing.T) {
	p := NewBotProvider()
	a, err := p.NewBot(BotTierBotGPT, 77)
	if err != nil {
		t.Fatalf("new bot a: %v", err)
	}
	b, err := p.NewBot(BotTierBotGPT, 77)
	if err != nil {
		t.Fatalf("new bot b: %v", err)
	}
	view := map[string]any{
		"phase": "playing",
		"you":   1,
		"trump": "S",
		"hand":  []any{"2C", "7C", "KC", "AD", "QS", "3D", "4D", "5D", "6H", "AH"},
	}
	legal := map[string]any{"play": []any{"2C", "7C", "KC"}}
	moveA, err := a.Decide(view, legal)
	if err != nil {
		t.Fatalf("bot a decide: %v", err)
	}
	moveB, err := b.Decide(view, legal)
	if err != nil {
		t.Fatalf("bot b decide: %v", err)
	}
	if moveA["play"] != moveB["play"] {
		t.Fatalf("determinism broken: %v vs %v", moveA, moveB)
	}
}

func TestBotGPTMalformedViewReturnsError(t *testing.T) {
	p := NewBotProvider()
	b, err := p.NewBot(BotTierBotGPT, 1)
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	_, err = b.Decide(
		map[string]any{"phase": "playing", "you": 0, "trump": "X", "hand": []any{"2C"}},
		map[string]any{"play": []any{"2C"}},
	)
	if err == nil {
		t.Fatalf("expected malformed view error")
	}
}

func TestBotGPTMalformedHistoryReturnsError(t *testing.T) {
	p := NewBotProvider()
	b, err := p.NewBot(BotTierBotGPT, 1)
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	_, err = b.Decide(
		map[string]any{
			"phase":   "playing",
			"you":     0,
			"trump":   "S",
			"hand":    []any{"2C", "7C", "KC", "AD", "QS", "3D", "4D", "5D", "6H", "AH"},
			"history": "bad",
		},
		map[string]any{"play": []any{"2C", "7C", "KC"}},
	)
	if err == nil || !strings.Contains(err.Error(), "bot_gpts:") {
		t.Fatalf("expected bot_gpts malformed history error, got %v", err)
	}
}

func TestBotGPTHistoryChangesDecisionAfterSeveralTricks(t *testing.T) {
	provider := NewBotProvider()
	const decisionSeed = int64(91)
	for seed := int64(1); seed <= 1200; seed++ {
		table, err := NewTable(int(seed % Seats))
		if err != nil {
			t.Fatalf("new table seed=%d: %v", seed, err)
		}
		rng := rand.New(rand.NewSource(seed))
		if err := table.StartHand(ShuffledDeck(rng)); err != nil {
			t.Fatalf("start hand seed=%d: %v", seed, err)
		}
		for len(table.Tricks) < 4 && table.HandResult() == nil {
			seat := table.Turn
			legal, err := table.LegalMoves(seat)
			if err != nil {
				t.Fatalf("legal seed=%d: %v", seed, err)
			}
			card := legal[rng.Intn(len(legal))]
			if err := table.Play(seat, card); err != nil {
				t.Fatalf("play seed=%d: %v", seed, err)
			}
		}
		if table.HandResult() != nil {
			continue
		}
		seat := table.Turn
		legalCards, err := table.LegalMoves(seat)
		if err != nil || len(legalCards) < 2 {
			continue
		}
		view, legal := botViewAndLegalForTest(table, seat)
		fullA, err := provider.NewBot(BotTierBotGPT, decisionSeed)
		if err != nil {
			t.Fatalf("new bot fullA: %v", err)
		}
		fullB, err := provider.NewBot(BotTierBotGPT, decisionSeed)
		if err != nil {
			t.Fatalf("new bot fullB: %v", err)
		}
		moveA, err := fullA.Decide(view, legal)
		if err != nil {
			continue
		}
		moveB, err := fullB.Decide(view, legal)
		if err != nil {
			continue
		}
		cardA, okA := moveA["play"].(string)
		cardB, okB := moveB["play"].(string)
		if !okA || !okB {
			t.Fatalf("seed=%d move types: %v / %v", seed, moveA, moveB)
		}
		if cardA != cardB {
			t.Fatalf("seed=%d determinism mismatch: %q vs %q", seed, cardA, cardB)
		}
		if !slices.Contains(cardsToStrings(legalCards), cardA) {
			t.Fatalf("seed=%d illegal move %q not in %v", seed, cardA, cardsToStrings(legalCards))
		}
		noHistory := map[string]any{
			"phase": view["phase"],
			"you":   view["you"],
			"trump": view["trump"],
			"hand":  view["hand"],
		}
		if trick, ok := view["trick"]; ok {
			noHistory["trick"] = trick
		}
		noHistBot, err := provider.NewBot(BotTierBotGPT, decisionSeed)
		if err != nil {
			t.Fatalf("new bot noHist: %v", err)
		}
		moveNoHistory, err := noHistBot.Decide(noHistory, legal)
		if err != nil {
			continue
		}
		cardNoHistory, ok := moveNoHistory["play"].(string)
		if !ok {
			t.Fatalf("seed=%d no-history move type: %v", seed, moveNoHistory)
		}
		if cardNoHistory != cardA {
			t.Logf("history-sensitive decision seed=%d seat=%d full=%s no_history=%s", seed, seat, cardA, cardNoHistory)
			return
		}
		mutated, ok := mutateViewHistory(view)
		if !ok {
			continue
		}
		mutBot, err := provider.NewBot(BotTierBotGPT, decisionSeed)
		if err != nil {
			t.Fatalf("new bot mutated: %v", err)
		}
		moveMut, err := mutBot.Decide(mutated, legal)
		if err != nil {
			continue
		}
		cardMut, ok := moveMut["play"].(string)
		if !ok {
			t.Fatalf("seed=%d mutated move type: %v", seed, moveMut)
		}
		if cardMut != cardA {
			t.Logf("history-sensitive decision seed=%d seat=%d full=%s mutated=%s", seed, seat, cardA, cardMut)
			return
		}
	}
	t.Fatalf("did not find a deterministic position where history changed the decision")
}

func mutateViewHistory(view map[string]any) (map[string]any, bool) {
	history, ok := view["history"].([]any)
	if !ok || len(history) == 0 {
		return nil, false
	}
	used := map[string]bool{}
	collectUsedCards := func(block any) {
		entry, ok := block.(map[string]any)
		if !ok {
			return
		}
		plays, _ := entry["plays"].([]any)
		for _, raw := range plays {
			play, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			card, _ := play["card"].(string)
			if card != "" {
				used[card] = true
			}
		}
	}
	for _, raw := range history {
		collectUsedCards(raw)
	}
	if trick, ok := view["trick"].(map[string]any); ok {
		collectUsedCards(trick)
	}
	hand, _ := view["hand"].([]any)
	for _, raw := range hand {
		if card, ok := raw.(string); ok && card != "" {
			used[card] = true
		}
	}
	var replacement string
	for _, suit := range []Suit{Clubs, Diamonds, Hearts, Spades} {
		for _, rank := range rankOrder {
			token := Card{Rank: rank, Suit: suit}.String()
			if !used[token] {
				replacement = token
				break
			}
		}
		if replacement != "" {
			break
		}
	}
	if replacement == "" {
		return nil, false
	}
	out := map[string]any{
		"phase": view["phase"],
		"you":   view["you"],
		"trump": view["trump"],
		"hand":  view["hand"],
	}
	if trick, ok := view["trick"]; ok {
		out["trick"] = trick
	}
	clone := make([]any, len(history))
	copy(clone, history)
	entry, ok := clone[0].(map[string]any)
	if !ok {
		return nil, false
	}
	plays, ok := entry["plays"].([]any)
	if !ok || len(plays) != Seats {
		return nil, false
	}
	playMap, ok := plays[len(plays)-1].(map[string]any)
	if !ok {
		return nil, false
	}
	playMap["card"] = replacement
	out["history"] = clone
	return out, true
}

func TestBotGPTSelfPlayStrength(t *testing.T) {
	if os.Getenv("CARDMASTER_SLOW_BOT_TESTS") != "1" {
		t.Skip("set CARDMASTER_SLOW_BOT_TESTS=1")
	}
	const hands = 120
	type pairing struct {
		opp  string
		seed int64
	}
	pairs := []pairing{
		{opp: BotTierLegalFirst, seed: 211},
		{opp: BotTierCaptureMax, seed: 997},
	}
	for _, pair := range pairs {
		stats, err := runSuecaSelfPlay(BotTierBotGPT, pair.opp, hands, pair.seed)
		if err != nil {
			t.Fatalf("self-play %s vs %s: %v", BotTierBotGPT, pair.opp, err)
		}
		t.Logf("self-play %s vs %s: hands=%d win=%d draw=%d loss=%d mean_net_points=%.3f",
			BotTierBotGPT, pair.opp, stats.hands, stats.wins, stats.draws, stats.losses, stats.meanNet())
	}
}

func botViewAndLegalForTest(table *Table, seat int) (map[string]any, map[string]any) {
	// Same builder production uses (sueca.BotView): a bot measured here is
	// measured on exactly what the live server sends it (Gitea #104).
	view, err := BotView(table, seat, "playing")
	if err != nil {
		panic(fmt.Sprintf("bot view seat %d: %v", seat, err))
	}
	legalCards, _ := table.LegalMoves(seat)
	legal := map[string]any{"play": cardsToAny(legalCards)}
	return view, legal
}

func cardsToStrings(cards []Card) []string {
	out := make([]string, 0, len(cards))
	for _, c := range cards {
		out = append(out, c.String())
	}
	return out
}

func cardsToAny(cards []Card) []any {
	out := make([]any, 0, len(cards))
	for _, c := range cards {
		out = append(out, c.String())
	}
	return out
}

type selfPlayStats struct {
	hands  int
	wins   int
	draws  int
	losses int
	netSum int
}

func (s selfPlayStats) meanNet() float64 {
	if s.hands == 0 {
		return 0
	}
	return float64(s.netSum) / float64(s.hands)
}

func runSuecaSelfPlay(botTier, oppTier string, hands int, seed int64) (selfPlayStats, error) {
	if hands < 1 {
		return selfPlayStats{}, fmt.Errorf("hands must be >=1")
	}
	provider := NewBotProvider()
	base := []string{botTier, oppTier, botTier, oppTier}
	stats := selfPlayStats{hands: hands}
	for hand := 0; hand < hands; hand++ {
		tiers := seatRotation(base, hand)
		table, err := NewTable(hand % Seats)
		if err != nil {
			return selfPlayStats{}, err
		}
		dealRNG := rand.New(rand.NewSource(mixSeed(seed, int64(hand+1))))
		if err := table.StartHand(ShuffledDeck(dealRNG)); err != nil {
			return selfPlayStats{}, err
		}
		players := make([]any, Seats)
		for seat := 0; seat < Seats; seat++ {
			bot, err := provider.NewBot(tiers[seat], mixSeed(seed, int64((hand+1)*1000+seat)))
			if err != nil {
				return selfPlayStats{}, err
			}
			players[seat] = bot
		}
		for table.HandResult() == nil {
			seat := table.Turn
			view, legal := botViewAndLegalForTest(table, seat)
			move, err := players[seat].(interface {
				Decide(view any, legal any) (map[string]any, error)
			}).Decide(view, legal)
			if err != nil {
				return selfPlayStats{}, err
			}
			token, _ := move["play"].(string)
			card, err := ParseCard(token)
			if err != nil {
				return selfPlayStats{}, err
			}
			legalCards, err := table.LegalMoves(seat)
			if err != nil {
				return selfPlayStats{}, err
			}
			if !slices.Contains(legalCards, card) {
				return selfPlayStats{}, fmt.Errorf("illegal play %s tier=%s seat=%d", token, tiers[seat], seat)
			}
			if err := table.Play(seat, card); err != nil {
				return selfPlayStats{}, err
			}
		}
		res := table.HandResult()
		if res == nil {
			return selfPlayStats{}, fmt.Errorf("missing hand result")
		}
		botTeam := -1
		for seat, tier := range tiers {
			if tier == botTier {
				if botTeam < 0 {
					botTeam = teamOf(seat)
				} else if botTeam != teamOf(seat) {
					return selfPlayStats{}, fmt.Errorf("tiers split across teams")
				}
			}
		}
		if botTeam < 0 {
			return selfPlayStats{}, fmt.Errorf("bot tier missing")
		}
		oppTeam := 1 - botTeam
		net := res.TeamPoints[botTeam] - res.TeamPoints[oppTeam]
		stats.netSum += net
		switch {
		case net > 0:
			stats.wins++
		case net < 0:
			stats.losses++
		default:
			stats.draws++
		}
	}
	return stats, nil
}

func seatRotation(tiers []string, gameIndex int) []string {
	n := len(tiers)
	if n == 0 {
		return nil
	}
	out := make([]string, n)
	off := gameIndex % n
	for seat := 0; seat < n; seat++ {
		out[seat] = tiers[(seat+off)%n]
	}
	return out
}
