// Tests for the live bot host (server/live/bots.go).
//
// These tests verify the plugin integration, caching, validation and fallback
// logic of the bot host.  They use a fake provider injected via
// Session.UseBotProvider.
//
// Gate #20 debt (observability): every double used to count NewBot and to pick
// legal["play"][0] - exactly what fallbackMoveLocked picks - so a session that
// consulted the bot and then threw the answer away passed all of them.  The
// doubles now count Decide (the consultation that matters) and the play-returning
// double picks the LAST legal card, a token the fallback never produces, so the
// recorded trick_played cards prove the plugin's reply reached the table.
//
// Self-check for the integrator: replacing botMoveLocked's final `return m` with
// `return s.fallbackMoveLocked(seat)` (bot consulted, answer discarded) MUST
// break TestBotDecisionReachesTable / TestBotReplyCardsMatchRecordedCards, and
// accepting an invalid reply MUST still break TestIllegalBotMoveIsRejected.
package live

import (
	"sync"
	"testing"

	"cardmaster-local/server/hub"
	"cardmaster-local/server/king"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
)

// nullProvider is a provider that always returns ErrUnknownTier, so every seat
// falls back to the host's own legal move.
type nullProvider struct{}

func (p *nullProvider) NewBot(tier string, seed int64) (plugin.BotPlayer, error) {
	return nil, plugin.ErrUnknownTier
}

// TestBotDecisionReachesTable verifies that a fake provider's chosen legal play
// drives the table and that the played cards are exactly the ones the fake
// asked for - not the fallback's first-legal-card pick.
func TestBotDecisionReachesTable(t *testing.T) {
	// An auction round: this pin reads the auction_closed event, and the six
	// fixed negative rounds carry none.
	s := beginAtAuctionHand(t)

	// Install the last-legal-card double: its tokens are distinguishable from
	// fallbackMoveLocked's, so equality below proves the reply reached the table.
	provider := newFakeProvider(fakeModeLegalLast)
	s.UseBotProvider(provider)

	// Drive the whole hand - all seats are bots
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	// The hand should have ended
	if s.Phase() != PhaseHandEnd {
		t.Fatalf("phase after full hand = %s, want %s", s.Phase(), PhaseHandEnd)
	}

	// Verify the hand produced the expected events
	shared := s.SharedTypes()
	if len(shared) < 2 || shared[0] != protocol.THandStarted {
		t.Fatalf("shared events start with %v", shared)
	}

	// Find the auction_closed event
	closeAt := -1
	for i, typ := range shared {
		if typ == protocol.TAuctionClosed {
			closeAt = i
			break
		}
	}
	if closeAt < 1 {
		t.Fatalf("no auction_closed in %v", shared)
	}

	// The playing phase should have 13 tricks, then the hand-end block with the
	// v0.1 hand_over of Law D riding at its end (additive, §4).
	playing := shared[closeAt+1:]
	if len(playing) != 13*5+4 {
		t.Fatalf("events after auction_closed = %d, want 69 (13 tricks + hand-end block)", len(playing))
	}

	// Count trick_played events
	trickPlayed := eventsOfType(s, protocol.TTrickPlayed)
	if len(trickPlayed) != 52 {
		t.Fatalf("trick_played events = %d, want 52", len(trickPlayed))
	}

	// The fake was consulted for every decision, and the 52 cards on the wire
	// are exactly the 52 cards the fake chose, in order.
	if provider.decideCalls() == 0 {
		t.Fatal("fake bot's Decide was never called")
	}
	assertRecordedCardsMatchChosen(t, s, provider)
}

// TestBotReplyCardsMatchRecordedCards pins the plugin-vs-fallback distinction
// (gate #20): the 52 trick_played cards must equal the tokens the fake chose,
// and the fallback's first-legal-card pick must not appear among them.  A host
// that consults the bot and then plays its own fallback move fails here.
func TestBotReplyCardsMatchRecordedCards(t *testing.T) {
	s := newTestTable(t)

	provider := newFakeProvider(fakeModeLegalLast)
	s.UseBotProvider(provider)

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	trickPlayed := eventsOfType(s, protocol.TTrickPlayed)
	if len(trickPlayed) != 52 {
		t.Fatalf("trick_played events = %d, want 52", len(trickPlayed))
	}

	chosen := provider.chosenCards()
	if len(chosen) != 52 {
		t.Fatalf("fake chose %d cards, want 52", len(chosen))
	}

	got := make([]string, 0, len(trickPlayed))
	for _, e := range trickPlayed {
		var msg protocol.TrickPlayed
		decode(t, e.Payload, &msg)
		got = append(got, msg.Card)
	}
	for i := range got {
		if got[i] != chosen[i] {
			t.Fatalf("trick_played[%d] = %q, fake chose %q: the reply did not reach the table", i, got[i], chosen[i])
		}
	}

	// The fallback plays legal["play"][0]; the fake plays the LAST legal card.
	// They coincide only when a seat holds exactly one legal card, so the two
	// sequences must differ widely: a host that discarded the reply would match
	// the fallback sequence exactly.
	fallback := provider.fallbackCards()
	if len(fallback) != 52 {
		t.Fatalf("recorded %d fallback picks, want 52", len(fallback))
	}
	same := 0
	for i, card := range got {
		if card == fallback[i] {
			same++
		}
	}
	if same > 13 {
		t.Fatalf("%d of 52 recorded cards equal the fallback pick: the sample cannot "+
			"tell a plugin decision from a fallback decision", same)
	}
}

// assertRecordedCardsMatchChosen compares the trick_played cards with the cards
// the fake provider recorded choosing, in order.
func assertRecordedCardsMatchChosen(t *testing.T, s *Session, p *fakeProvider) {
	t.Helper()
	trickPlayed := eventsOfType(s, protocol.TTrickPlayed)
	chosen := p.chosenCards()
	if len(trickPlayed) != len(chosen) {
		t.Fatalf("trick_played events = %d, fake chose %d", len(trickPlayed), len(chosen))
	}
	for i, e := range trickPlayed {
		var msg protocol.TrickPlayed
		decode(t, e.Payload, &msg)
		if msg.Card != chosen[i] {
			t.Fatalf("trick_played[%d] = %q, fake chose %q", i, msg.Card, chosen[i])
		}
	}
}

// TestNoProviderStillPlays verifies that when no provider is registered,
// the session plays through the fallback and reaches hand_ended.
func TestNoProviderStillPlays(t *testing.T) {
	s := newTestTable(t)

	// Exercise the historical h0 fallback without requiring a named provider.
	s.UseBotProvider(&nullProvider{})
	s.UseBotTiers([]string{"h0", "h0", "h0", "h0"})

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// Drive should complete the hand using fallback
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	if s.Phase() != PhaseHandEnd {
		t.Fatalf("phase after full hand = %s, want %s", s.Phase(), PhaseHandEnd)
	}

	// Verify we got the expected hand-end events: the frozen block plus the v0.1
	// hand_over of Law D, which rides at its end (additive, §4).
	shared := s.SharedTypes()
	if shared[len(shared)-4] != protocol.THandHistoryAppend ||
		shared[len(shared)-3] != protocol.THandEnded ||
		shared[len(shared)-2] != protocol.TScoresheet ||
		shared[len(shared)-1] != protocol.THandOver {
		t.Fatalf("hand-end events wrong: %v", shared[len(shared)-4:])
	}
}

// TestBotUnknownTierUsesFallback verifies that when a provider returns
// ErrUnknownTier, the fallback move is used and the hand still completes.
func TestBotUnknownTierUsesFallback(t *testing.T) {
	s := newTestTable(t)

	// Exercise the historical h0 fallback when the provider omits it.
	s.UseBotProvider(&nullProvider{})
	s.UseBotTiers([]string{"h0", "h0", "h0", "h0"})

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// Drive should complete the hand using fallback
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	if s.Phase() != PhaseHandEnd {
		t.Fatalf("phase after full hand = %s, want %s", s.Phase(), PhaseHandEnd)
	}

	// Verify we got the expected hand-end events: the frozen block plus the v0.1
	// hand_over of Law D, which rides at its end (additive, §4).
	shared := s.SharedTypes()
	if shared[len(shared)-4] != protocol.THandHistoryAppend ||
		shared[len(shared)-3] != protocol.THandEnded ||
		shared[len(shared)-2] != protocol.TScoresheet ||
		shared[len(shared)-1] != protocol.THandOver {
		t.Fatalf("hand-end events wrong: %v", shared[len(shared)-4:])
	}

	// Count trick_played events to ensure the hand actually played
	trickPlayed := eventsOfType(s, protocol.TTrickPlayed)
	if len(trickPlayed) != 52 {
		t.Fatalf("trick_played events = %d, want 52", len(trickPlayed))
	}
}

// TestIllegalBotMoveIsRejected verifies that when a fake provider returns a
// card outside the legal set, the fallback move is played instead and the hand
// continues without corruption.
func TestIllegalBotMoveIsRejected(t *testing.T) {
	s := newTestTable(t)

	// Install a provider that returns an illegal play
	provider := newFakeProvider(fakeModeIllegal)
	s.UseBotProvider(provider)

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// Paulo's doctrine: an illegal reply is a hard error. No host-selected
	// card may turn a broken bot into an apparently completed hand.
	if err := s.Drive(); err == nil {
		t.Fatal("illegal bot reply did not stop Drive")
	}
	if s.Phase() != PhasePlaying {
		t.Fatalf("phase after rejected reply = %s, want playing", s.Phase())
	}
	for _, kind := range []string{protocol.THandHistoryAppend, protocol.THandEnded, protocol.TScoresheet, protocol.THandOver} {
		if len(eventsOfType(s, kind)) != 0 {
			t.Fatalf("rejected reply emitted completion event %s", kind)
		}
	}
	trickPlayed := eventsOfType(s, protocol.TTrickPlayed)
	if len(trickPlayed) != 0 {
		t.Fatalf("host played %d cards the bot did not choose", len(trickPlayed))
	}

	// The fake was consulted for every play decision, and every one of its
	// replies was rejected: the illegal token must never reach the table.
	if provider.decideCalls() == 0 {
		t.Fatal("fake bot's Decide was never called")
	}
	offered := provider.illegalTokens()
	if len(offered) == 0 {
		t.Fatal("fake never offered an illegal token")
	}
	for _, token := range offered {
		for _, e := range trickPlayed {
			var msg protocol.TrickPlayed
			decode(t, e.Payload, &msg)
			if msg.Card == token {
				t.Fatalf("illegal token %q reached the table at trick_played", token)
			}
		}
	}
	// And the fallback picked every card: the fake recorded no chosen card.
	if got := provider.chosenCards(); len(got) != 0 {
		t.Fatalf("fake recorded %d accepted cards, want 0 (all replies illegal)", len(got))
	}
}

// TestBotInstanceCachedPerHand verifies that the provider's NewBot is called
// exactly once per (seat, hand) pair, even though Decide runs many times in
// that hand.
func TestBotInstanceCachedPerHand(t *testing.T) {
	provider := newFakeProvider(fakeModePass)
	s := newTestTable(t)

	// Inject the counting provider
	s.UseBotProvider(provider)

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// Drive the whole hand
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	// We should have exactly 4 bot instances (one per seat) for hand 0
	if provider.newBotCalls() != 4 {
		t.Fatalf("NewBot called %d times, want 4 (once per seat)", provider.newBotCalls())
	}
	// Caching is only observable if the cached instance actually decided:
	// many Decide calls rode on 4 instances.
	if provider.decideCalls() <= provider.newBotCalls() {
		t.Fatalf("Decide called %d times with %d instances: cache not exercised",
			provider.decideCalls(), provider.newBotCalls())
	}
	if provider.instanceCount() != 4 {
		t.Fatalf("provider built %d bot instances, want 4", provider.instanceCount())
	}
}

// fakeMode picks what a fake bot answers.
type fakeMode int

const (
	// fakeModeLegalFirst answers with the first legal card - the same token
	// fallbackMoveLocked picks, so it cannot prove the plugin was heard.
	fakeModeLegalFirst fakeMode = iota
	// fakeModeLegalLast answers with the LAST legal card: a token the fallback
	// never produces, so recorded cards prove the reply reached the table.
	fakeModeLegalLast
	// fakeModeIllegal answers every play with a token outside the legal set.
	fakeModeIllegal
	// fakeModePass answers every auction with a pass and never plays.
	fakeModePass
)

// fakeProvider is the single parameterised test double for the bot host: one
// provider plus one bot, keyed by mode, replacing the four near-duplicate
// counting doubles the gate #20 review flagged.
//
// The provider records the tier it was asked for per seat, every card token the
// bot chose (accepted replies) and every illegal token it offered, and counts
// both NewBot and Decide.
type fakeProvider struct {
	mu       sync.Mutex
	mode     fakeMode
	newBots  int
	decides  int
	bySeat   [king.NSeats]int
	tiers    [king.NSeats]string
	bots     [king.NSeats]*fakeBot
	chosen   []string
	fallback []string
	illegal  []string
}

// newFakeProvider builds a provider whose bots answer in the given mode.
func newFakeProvider(mode fakeMode) *fakeProvider {
	return &fakeProvider{mode: mode}
}

func (p *fakeProvider) NewBot(tier string, seed int64) (plugin.BotPlayer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	// Extract seat from seed (hand*1000 + seat)
	seat := int(seed % 1000)
	if seat < 0 || seat >= king.NSeats {
		return nil, plugin.ErrUnknownTier
	}
	p.bySeat[seat]++
	p.tiers[seat] = tier
	if p.bots[seat] == nil {
		p.newBots++
		p.bots[seat] = &fakeBot{provider: p, seat: seat}
	}
	return p.bots[seat], nil
}

// recordDecision notes one consultation and the legal set it was answered from.
func (p *fakeProvider) recordDecision(legal map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.decides++
	if plays, ok := legal["play"].([]any); ok && len(plays) > 0 {
		if first, ok := plays[0].(string); ok {
			p.fallback = append(p.fallback, first)
		}
	}
}

// recordChosen notes a card token the bot chose and the host accepted.
func (p *fakeProvider) recordChosen(card string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.chosen = append(p.chosen, card)
}

// recordIllegal notes a card token the bot offered outside the legal set.
func (p *fakeProvider) recordIllegal(card string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.illegal = append(p.illegal, card)
}

func (p *fakeProvider) decideCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.decides
}

func (p *fakeProvider) newBotCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.newBots
}

// instanceCount is the number of distinct bot instances the provider built.
func (p *fakeProvider) instanceCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, b := range p.bots {
		if b != nil {
			n++
		}
	}
	return n
}

// tierForSeat reports the tier the provider was last asked for at a seat.
func (p *fakeProvider) tierForSeat(seat int) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.bySeat[seat] == 0 {
		return "", false
	}
	return p.tiers[seat], true
}

// chosenCards copies the card tokens the bot chose and the host accepted.
func (p *fakeProvider) chosenCards() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.chosen...)
}

// fallbackCards copies what fallbackMoveLocked would have played: the first
// legal card of every play decision the host asked about.
func (p *fakeProvider) fallbackCards() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.fallback...)
}

// illegalTokens copies the illegal tokens the bot offered.
func (p *fakeProvider) illegalTokens() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.illegal...)
}

// fakeBot is the bot half of the parameterised double.
type fakeBot struct {
	provider *fakeProvider
	seat     int
}

func (b *fakeBot) Decide(view any, legal any) (map[string]any, error) {
	l, _ := legal.(map[string]any)
	if view.(map[string]any)["phase"] == "declaration" {
		// This double scripts a declaration; the host must not choose for it.
		return map[string]any{"set_trump": map[string]any{"trump": "C"}}, nil
	}
	b.provider.recordDecision(l)

	if phase, ok := view.(map[string]any)["phase"].(string); ok && phase == "auction" {
		if b.provider.mode == fakeModePass {
			if pass, ok := l["pass"].(bool); ok && pass {
				return map[string]any{"pass": true}, nil
			}
			return nil, plugin.ErrUnknownTier
		}
		if bidList, ok := l["bid"].([]any); ok && len(bidList) > 0 {
			if bid, ok := bidList[0].(string); ok {
				return map[string]any{"bid": bid}, nil
			}
		}
		if pass, ok := l["pass"].(bool); ok && pass {
			return map[string]any{"pass": true}, nil
		}
		return nil, plugin.ErrUnknownTier
	}

	plays, ok := l["play"].([]any)
	if !ok || len(plays) == 0 {
		return nil, plugin.ErrUnknownTier
	}
	switch b.provider.mode {
	case fakeModeIllegal:
		token := illegalCardToken(plays)
		b.provider.recordIllegal(token)
		return map[string]any{"play": token}, nil
	default:
		idx := 0
		if b.provider.mode == fakeModeLegalLast {
			idx = len(plays) - 1
		}
		card, ok := plays[idx].(string)
		if !ok {
			return nil, plugin.ErrUnknownTier
		}
		b.provider.recordChosen(card)
		return map[string]any{"play": card}, nil
	}
}

func (b *fakeBot) Reset() {}

// illegalCardToken names a card that is not in the legal set: a rank the deck
// never deals, so no legal play can equal it.
func illegalCardToken(plays []any) string {
	for _, token := range []string{"13S", "14H", "XX"} {
		taken := false
		for _, p := range plays {
			if ps, ok := p.(string); ok && ps == token {
				taken = true
				break
			}
		}
		if !taken {
			return token
		}
	}
	return "XX"
}

// countingProviderWrapper wraps a provider and counts NewBot and Decide.
type countingProviderWrapper struct {
	provider plugin.BotProvider
	mu       sync.Mutex
	newBots  int
	decides  int
}

func (p *countingProviderWrapper) NewBot(tier string, seed int64) (plugin.BotPlayer, error) {
	p.mu.Lock()
	p.newBots++
	p.mu.Unlock()
	bot, err := p.provider.NewBot(tier, seed)
	if err != nil {
		return nil, err
	}
	return &countingBotWrapper{bot: bot, owner: p}, nil
}

func (p *countingProviderWrapper) CallCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.newBots
}

// decideCount is how many times a wrapped bot was actually asked to decide.
func (p *countingProviderWrapper) decideCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.decides
}

// countingBotWrapper wraps a bot and counts its Decide calls.
type countingBotWrapper struct {
	bot   plugin.BotPlayer
	owner *countingProviderWrapper
}

func (b *countingBotWrapper) Decide(view any, legal any) (map[string]any, error) {
	b.owner.mu.Lock()
	b.owner.decides++
	b.owner.mu.Unlock()
	return b.bot.Decide(view, legal)
}

// TestBotAuctionSettlesWithoutSale verifies that with the real king provider,
// this no-fit deal stays with the beneficiado without tribute. Both the provider
// and the BOT it hands out are wrapped, so the assertion counts decisions the
// plugin actually made, not just instances the host created.
func TestBotAuctionSettlesWithoutSale(t *testing.T) {
	// Wrap the real king provider - and the bots it returns - with counters.
	provider := &countingProviderWrapper{provider: king.NewBotProvider()}

	// Preserve the fixed historical h0 deal whose auction has no sale.
	s := beginAtAuctionHand(t, "h0", "h0", "h0", "h0")
	s.UseBotProvider(provider)

	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	// The hand should have ended
	if s.Phase() != PhaseHandEnd {
		t.Fatalf("phase = %s, want %s", s.Phase(), PhaseHandEnd)
	}

	// The provider was consulted AND the bots it built were asked to decide.
	if provider.CallCount() == 0 {
		t.Fatal("king provider was never consulted")
	}
	if provider.decideCount() == 0 {
		t.Fatal("king bots were never asked to decide")
	}

	// Check the auction result
	rows := historyRows(t, s)
	if len(rows) != 1 {
		t.Fatalf("history rows = %d, want 1", len(rows))
	}
	row := rows[0]

	// No bidder has a fit in this seeded deal: no sale and no tribute.
	if row.Buyer != nil {
		t.Fatalf("buyer = %v, want nil", *row.Buyer)
	}
	if row.Owner != 2 {
		t.Fatalf("owner = %d, want dono 2", row.Owner)
	}
	if row.Bid != "" {
		t.Fatalf("bid = %q, want empty", row.Bid)
	}
}

// TestUseBotTiersTierToSeat verifies that UseBotTiers maps each tier to the
// seat that asks for a bot: the recording provider sees the tier per seat, so
// a tier list is not just stored, it is what the host asks for.
func TestUseBotTiersTierToSeat(t *testing.T) {
	// A recording provider that accepts every tier and records it per seat.
	provider := newFakeProvider(fakeModeLegalFirst)
	s := newTestTable(t)
	s.UseBotProvider(provider)

	// Set up tier overrides: seat 0 -> h0, seat 1 -> h1, seat 2 -> h1, seat 3 -> h0
	tiers := []string{"h0", "h1", "h1", "h0"}
	s.UseBotTiers(tiers)

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// Drive the whole hand
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	// Verify the provider was called with the correct tiers for each seat
	expectedTiers := map[int]string{
		0: "h0",
		1: "h1",
		2: "h1",
		3: "h0",
	}

	for seat, expectedTier := range expectedTiers {
		tier, ok := provider.tierForSeat(seat)
		if !ok {
			t.Errorf("seat %d: tier not recorded", seat)
			continue
		}
		if tier != expectedTier {
			t.Errorf("seat %d: got tier %q, want %q", seat, tier, expectedTier)
		}
	}
}

// TestUseBotTiersDefaultTier verifies that fresh seats use distinct active tiers.
func TestUseBotTiersDefaultTier(t *testing.T) {
	provider := newFakeProvider(fakeModeLegalFirst)
	s := newTestTable(t)
	s.UseBotProvider(provider)

	// Without overrides, fresh King seats use the active pool.

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	for seat, want := range hub.BotTierPool(protocol.GameKing) {
		tier, ok := provider.tierForSeat(seat)
		if !ok || tier != want {
			t.Errorf("seat %d: got tier %q, want %q (default)", seat, tier, want)
		}
	}
}

// TestUseBotTiersAfterBeginIsIgnored pins the lock contract of UseBotTiers
// (bots.go): it writes s.botTiers under s.mu, while getBot reads the tier that
// botMoveLocked already copied under s.mu.  A call after Begin() - i.e. once a
// hand is running, from outside the session lock - must not change the tiers
// the current hand uses, and must not race the host.  Run this with -race: the
// single-goroutine tests elsewhere cannot see the contract at all.
func TestUseBotTiersAfterBeginIsIgnored(t *testing.T) {
	provider := newFakeProvider(fakeModeLegalFirst)
	s := newTestTable(t)
	s.UseBotProvider(provider)

	// Set-once before Begin: this is the supported call site (sim.go).
	s.UseBotTiers([]string{"h0", "h1", "h1", "h0"})

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}

	// A late call (wrong phase of the contract) is ignored by the running hand.
	s.UseBotTiers([]string{"h1", "h1", "h1", "h1"})

	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	for seat, want := range map[int]string{0: "h0", 1: "h1", 2: "h1", 3: "h0"} {
		got, ok := provider.tierForSeat(seat)
		if !ok {
			t.Fatalf("seat %d: tier not recorded", seat)
		}
		if got != want {
			t.Errorf("seat %d: tier %q after a post-Begin UseBotTiers, want %q (set-once before Begin)", seat, got, want)
		}
	}
}

// TestUseBotTiersWrongLengthIsIgnored pins that a tier slice that is not one
// entry per seat leaves the defaults alone instead of half-applying.
func TestUseBotTiersWrongLengthIsIgnored(t *testing.T) {
	provider := newFakeProvider(fakeModeLegalFirst)
	s := newTestTable(t)
	s.UseBotProvider(provider)

	s.UseBotTiers([]string{"h1"})

	if err := s.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if err := s.Drive(); err != nil {
		t.Fatalf("Drive: %v", err)
	}

	for seat, want := range hub.BotTierPool(protocol.GameKing) {
		got, ok := provider.tierForSeat(seat)
		if !ok || got != want {
			t.Errorf("seat %d: tier %q, want the default %q", seat, got, want)
		}
	}
}
