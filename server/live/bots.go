// Bots of the live King session (docs/protocol-v0.md §7, host-0).
//
// Package live is now a HOST for bot decisions: it builds the public view and
// legal sets, validates and marshals what a plugin returns, and never decides a
// card itself.  The King plugin (server/king/bot.go) implements the policy.
package live

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"

	"cardmaster-local/server/bridge"
	"cardmaster-local/server/hub"
	"cardmaster-local/server/king"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
	"cardmaster-local/server/sueca"
)

// botCache holds a bot instance per (seat, hand, tier).
type botCache struct {
	mu     sync.Mutex
	bySeat [king.NSeats]*botEntry
}

type botEntry struct {
	hand int
	tier string
	bot  plugin.BotPlayer
}

// botProviders holds the registered bot providers by game name.
// It is immutable after package init and must not be mutated at runtime.
var botProviders = map[string]plugin.BotProvider{
	"king":   king.NewBotProvider(),
	"sueca":  sueca.NewBotProvider(),
	"bridge": bridge.NewBotProvider(),
}

// getBotProvider returns the bot provider for the given game, or nil if none.
func getBotProvider(game string) plugin.BotProvider {
	return botProviders[game]
}

// FillBots turns every seat that is not a claimed/live human into a bot actor
// (§7: "empty seats become bot at hand start").  It is idempotent and runs at
// the start of every hand.
func (s *Session) FillBots() error {
	if s.room.SeatCount() == 0 {
		if _, _, err := s.room.Join(Seats, nil); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for seat := 0; seat < Seats; seat++ {
		if s.claimed[seat] || s.room.SeatState(seat) == hub.SeatConnected {
			s.actors[seat] = actorHuman
			continue
		}
		s.actors[seat] = actorBot
	}
	return nil
}

// turnLocked reports whose move the session expects next and whether the table
// is waiting for a move at all.  Caller holds s.mu.
func (s *Session) turnLocked() (int, bool) {
	if s.actionCommitBlockedLocked() != nil {
		return 0, false
	}
	if s.game == protocol.GameBridge {
		return s.bridgeTurnLocked()
	}
	if s.game == protocol.GameSueca {
		if s.phase == PhaseTrumpChoice && s.sueca != nil {
			return s.sueca.Dealer, true
		}
		if s.phase == PhasePlaying && s.sueca != nil && s.sueca.HandResult() == nil {
			return s.sueca.Turn, true
		}
		return 0, false
	}
	switch s.phase {
	case "declaration":
		return s.declarer, s.table != nil && s.declarer >= 0
	case PhaseAuction:
		if s.table == nil {
			return 0, false
		}
		if s.declarer >= 0 {
			return s.declarer, true
		}
		if seat := s.table.Auction.Current(); seat >= 0 {
			return seat, true
		}
		return 0, false
	case PhasePlaying:
		if s.table != nil && !s.table.Settled {
			return s.table.TurnSeat(), true
		}
	}
	return 0, false
}

// buildBotView constructs the view map for a bot decision.
// It contains only public information: the seat's perspective, phase, auction,
// trick, declarer, trump, hand (this seat's cards), tricks_won (per seat), and
// contract (settled auction: owner, buyer, bid).
func (s *Session) buildBotView(seat int) (map[string]any, error) {
	if s.game == protocol.GameBridge {
		return s.buildBridgeBotView(seat)
	}
	if s.game == protocol.GameSueca {
		return s.buildSuecaBotView(seat)
	}
	if s.table == nil {
		return nil, fmt.Errorf("live: no table for view")
	}

	view := map[string]any{
		"you":      seat,
		"phase":    s.phase,
		"trump":    nil,
		"trick":    nil,
		"history":  []any{},
		"declarer": -1,
		"auction": map[string]any{
			"dono":           s.beneficiado,
			"current_bid":    nil,
			"active_bidders": []any{},
		},
		"hand":       []any{},
		"tricks_won": map[string]any{},
		"contract":   nil,
	}

	// Trump
	if s.table.Trump != nil {
		view["trump"] = string(*s.table.Trump)
	}

	// Declarer (beneficiado answering accept/refuse)
	if s.declarer >= 0 {
		view["declarer"] = s.declarer
	}

	// Auction: a fixed-contract hand (the six negative rounds) has no auction
	// block at all; the view keeps the empty defaults.
	if auction := s.table.Auction; auction != nil {
		if auction.Best != nil {
			view["auction"].(map[string]any)["current_bid"] = auction.Best.String()
		}
		active := auction.Active()
		activeBidders := make([]any, len(active))
		for i, s := range active {
			activeBidders[i] = s
		}
		view["auction"].(map[string]any)["active_bidders"] = activeBidders
		view["auction"].(map[string]any)["eight_plus_offered"] = auction.EightPlusOffered
		view["auction"].(map[string]any)["after_curto"] = auction.AfterCurto
		view["auction"].(map[string]any)["eight_or_nulos_pending"] = auction.EightOrNulosPending
		if auction.Leader != nil {
			view["auction"].(map[string]any)["current_bidder"] = *auction.Leader
		}
	}

	// Contract: the fixed negative rounds are legible only through the view.
	if s.table.Contract != "" {
		view["contract"] = string(s.table.Contract)
	}

	// Hand: this seat's own cards (public information per protocol-v0.md §7)
	hand := s.table.Hands[seat]
	handList := make([]any, len(hand))
	for i, card := range hand {
		handList[i] = card.String()
	}
	view["hand"] = handList
	// A server-side decision/learning view, not a protocol field. Only this
	// seat's cards contribute, so the estimates reveal no other hand.
	if s.phase == PhaseAuction {
		view["bid_evaluation"] = king.EvaluateBids(hand, king.DefaultBidPolicyWeights())
	}

	// Tricks won: per seat counts (mirror the tricks_won field the protocol sends)
	// Use the helper from live.go that counts from table.Tricks
	tricks := tricksWon(s.table)
	tricksWonMap := make(map[string]any)
	for seatIdx, trickCount := range tricks {
		tricksWonMap[fmt.Sprintf("%d", seatIdx)] = trickCount
	}
	view["tricks_won"] = tricksWonMap

	// Contract: settled auction result
	if s.table.AuctionResult != nil {
		bidStr := ""
		if s.table.AuctionResult.Bid != nil {
			bidStr = s.table.AuctionResult.Bid.String()
		}
		buyer := any(nil)
		if s.table.AuctionResult.Buyer != nil {
			buyer = *s.table.AuctionResult.Buyer
		}
		view["contract"] = map[string]any{
			"owner": s.table.AuctionResult.Owner,
			"buyer": buyer,
			"bid":   bidStr,
			"kind":  string(s.table.Contract),
		}
	}

	if s.phase == PhasePlaying {
		view["first_leader"] = s.firstLeader
	} else if s.table.AuctionResult != nil && s.table.AuctionResult.FirstLeader != nil {
		view["first_leader"] = *s.table.AuctionResult.FirstLeader
	}
	// Trick (only when playing and after first card)
	if s.phase == PhasePlaying && len(s.table.Plays) > 0 {
		trickPlays := make([]any, len(s.table.Plays))
		for i, card := range s.table.Plays {
			trickPlays[i] = map[string]any{
				"seat": (s.table.Leader + i) % king.NSeats,
				"card": card.String(),
			}
		}
		view["trick"] = map[string]any{
			"lead":  s.table.Leader,
			"plays": trickPlays,
		}
	}
	history := make([]any, 0, len(s.table.Tricks))
	for trickIndex, trick := range s.table.Tricks {
		lead := 0
		if trickIndex == 0 {
			// Trick 1 belongs to the Lei da saída seat, recorded when the hand
			// opened (Session.firstLeader), not to beneficiado+1: a sold hand opens on
			// the buyer (mão de leilão sem trunfo) or the buyer's left, and attributing
			// these four cards to the wrong seats makes the voids a bot infers
			// from the record impossible, which is what BotGPTK reports as
			// "no sampled deal was consistent with the public record".
			lead = s.firstLeader
		} else {
			lead = s.table.Tricks[trickIndex-1].Winner
		}
		plays := make([]any, len(trick.Plays))
		for i, card := range trick.Plays {
			plays[i] = map[string]any{
				"seat": (lead + i) % king.NSeats,
				"card": card.String(),
			}
		}
		history = append(history, map[string]any{
			"lead":  lead,
			"plays": plays,
		})
	}
	view["history"] = history

	return view, nil
}

// KingPlayView constructs exactly the live public playing view for an offline
// replay. It never includes any opponent's private cards.
func KingPlayView(table *king.Table, seat, firstLeader, beneficiado int) (map[string]any, error) {
	if table == nil || seat < 0 || seat >= king.NSeats {
		return nil, fmt.Errorf("live: invalid replay view")
	}
	s := &Session{game: protocol.GameKing, table: table, phase: PhasePlaying, beneficiado: beneficiado, declarer: -1, firstLeader: firstLeader}
	return s.buildBotView(seat)
}

// buildBotLegal constructs the legal map for a bot decision.
// It contains exactly: pass (bool), bid ([]any of rung strings), play ([]any of card tokens).
func (s *Session) buildBotLegal(seat int) (map[string]any, error) {
	if s.game == protocol.GameBridge {
		return s.buildBridgeBotLegal(seat)
	}
	if s.game == protocol.GameSueca {
		return s.buildSuecaBotLegal(seat)
	}
	if s.table == nil {
		return nil, fmt.Errorf("live: no table for legal")
	}

	if s.phase == "declaration" {
		if seat != s.declarer {
			return nil, fmt.Errorf("declaration: wrong seat")
		}
		if ownerDeclaring(s.table) {
			return map[string]any{"declare": ownerDeclarationMenu(s.table.Auction)}, nil
		}
		return map[string]any{"set_trump": declarationMenu()}, nil
	}
	legal := map[string]any{
		"pass": false,
		"bid":  []any{},
		"play": []any{},
	}

	switch s.phase {
	case PhaseAuction:
		if s.declarer >= 0 && seat == s.declarer {
			// Dedicated voices plus legacy pass/bid acceptance.
			voices := []any{}
			for _, voice := range beneficiadoVoices(s.table.Auction) {
				voices = append(voices, voice)
			}
			legal["auction_decision"] = voices
			legal["pass"] = s.table.Auction.CanRetake()
			if s.table.Auction.Best != nil && s.table.Auction.Leader != nil && s.table.Auction.IsActive(*s.table.Auction.Leader) {
				legal["bid"] = []any{s.table.Auction.Best.String()}
			}
		} else if s.table.Auction.IsActive(seat) && s.table.Auction.Current() == seat {
			// Regular auction turn
			legal["pass"] = true
			bids := []any{}
			for _, bid := range king.Ladder {
				if s.table.Auction.BidAccepted(seat, bid) {
					bids = append(bids, bid.String())
				}
			}
			legal["bid"] = bids
		}

	case PhasePlaying:
		if s.table.TurnSeat() == seat {
			// Playing turn
			cards := legalOrHand(s.table, seat)
			playList := make([]any, len(cards))
			for i, card := range cards {
				playList[i] = card.String()
			}
			legal["play"] = playList
		}
	}

	return legal, nil
}

// validateBotMove checks that the bot's reply is valid and returns the move.
// It returns an error if the reply is invalid or illegal.
func (s *Session) validateBotMove(seat int, reply map[string]any, legal map[string]any) (move, error) {
	if declaration, ok := reply["declare"]; ok {
		if len(reply) != 1 || s.phase != "declaration" || seat != s.declarer {
			return move{}, fmt.Errorf("illegal declare reply")
		}
		raw, err := json.Marshal(declaration)
		if err != nil {
			return move{}, err
		}
		menu, ok := legal["declare"].([]any)
		if !ok || len(menu) == 0 {
			return move{}, fmt.Errorf("declare: impossible legal menu")
		}
		for _, candidate := range menu {
			allowed, _ := json.Marshal(candidate)
			if string(raw) == string(allowed) {
				var d king.OwnerDeclaration
				if err := json.Unmarshal(raw, &d); err != nil {
					return move{}, err
				}
				return move{Declare: &d}, nil
			}
		}
		return move{}, fmt.Errorf("declare outside legal menu")
	}
	if declaration, ok := reply["set_trump"]; ok {
		if len(reply) != 1 || s.phase != "declaration" || seat != s.declarer {
			return move{}, fmt.Errorf("illegal declaration reply")
		}
		raw, err := json.Marshal(declaration)
		if err != nil {
			return move{}, err
		}
		menu, ok := legal["set_trump"].([]any)
		if !ok || len(menu) == 0 {
			return move{}, fmt.Errorf("declaration: impossible legal menu")
		}
		for _, candidate := range menu {
			allowed, _ := json.Marshal(candidate)
			if string(raw) == string(allowed) {
				var d king.TrumpDeclaration
				if err := json.Unmarshal(raw, &d); err != nil {
					return move{}, err
				}
				return move{SetTrump: &d}, nil
			}
		}
		return move{}, fmt.Errorf("declaration outside legal menu")
	}
	// Must have exactly one of bid, pass, play
	bid, hasBid := reply["bid"]
	pass, hasPass := reply["pass"]
	play, hasPlay := reply["play"]
	decision, hasDecision := reply["auction_decision"]
	if hasDecision {
		if hasBid || hasPass || hasPlay {
			return move{}, fmt.Errorf("live: mixed auction decision")
		}
		choice, ok := decision.(string)
		if ok {
			voices, _ := legal["auction_decision"].([]any)
			for _, allowed := range voices {
				if allowed == choice {
					return move{Decision: choice}, nil
				}
			}
		}
		return move{}, fmt.Errorf("live: illegal auction decision %v", decision)
	}

	// Check for exactly one field
	hasOne := 0
	if hasBid {
		hasOne++
	}
	if hasPass {
		hasOne++
	}
	if hasPlay {
		hasOne++
	}
	if hasOne != 1 {
		return move{}, fmt.Errorf("live: bot reply must have exactly one of bid/pass/play, got %d", hasOne)
	}

	switch {
	case hasBid:
		bidStr, ok := bid.(string)
		if !ok {
			return move{}, fmt.Errorf("live: bid must be string, got %T", bid)
		}
		// Validate against legal bids
		legalBids, ok := legal["bid"].([]any)
		if !ok {
			return move{}, fmt.Errorf("live: legal bid is not a list")
		}
		legalBidSet := make(map[string]bool)
		for _, b := range legalBids {
			if bs, ok := b.(string); ok {
				legalBidSet[bs] = true
			}
		}
		if !legalBidSet[bidStr] {
			return move{}, fmt.Errorf("live: bid %q not in legal set", bidStr)
		}
		return move{Bid: bidStr}, nil

	case hasPass:
		passBool, ok := pass.(bool)
		if !ok {
			return move{}, fmt.Errorf("live: pass must be bool, got %T", pass)
		}
		if !passBool {
			return move{}, fmt.Errorf("live: pass must be true")
		}
		// Validate pass is allowed
		legalPass, ok := legal["pass"].(bool)
		if !ok || !legalPass {
			return move{}, fmt.Errorf("live: pass not allowed")
		}
		return move{Pass: true}, nil

	case hasPlay:
		playStr, ok := play.(string)
		if !ok {
			return move{}, fmt.Errorf("live: play must be string, got %T", play)
		}
		// Validate against legal plays
		legalPlays, ok := legal["play"].([]any)
		if !ok {
			return move{}, fmt.Errorf("live: legal play is not a list")
		}
		legalPlaySet := make(map[string]bool)
		for _, p := range legalPlays {
			if ps, ok := p.(string); ok {
				legalPlaySet[ps] = true
			}
		}
		if !legalPlaySet[playStr] {
			return move{}, fmt.Errorf("live: play %q not in legal set", playStr)
		}
		return move{Play: playStr}, nil
	}

	return move{}, fmt.Errorf("live: invalid bot reply")
}

// getBotProviderForSession returns the bot provider for the session's game,
// or the session's override if set.
func (s *Session) getBotProviderForSession() plugin.BotProvider {
	if s.botProviderOverride != nil {
		return s.botProviderOverride
	}
	return getBotProvider(s.room.Game())
}

// UseBotTiers sets per-seat tier overrides for bot selection.
// The sim harness may explicitly select historical tiers, including h0.
// Fresh implicit King and Sueca seats otherwise use distinct active tiers.
//
// LOCK CONTRACT (gate #28 debt, pinned by TestUseBotTiersAfterBeginIsIgnored):
// botTiers is SET-ONCE before Begin().  The write here takes s.mu and the only
// reader, botMoveLocked, also holds s.mu; getBot never touches botTiers, it
// receives the tier botMoveLocked copied under that same lock.  Nothing else
// guards the field, so a call after the first hand has started is IGNORED: it
// would otherwise retier a hand already in flight (the per-(seat,hand) bot
// cache is only cleared at hand start), and that hazard is invisible to
// go test -race in single-goroutine tests.  Call it on a fresh session, before
// Begin, exactly as sim.Run does.
func (s *Session) UseBotTiers(tiers []string) {
	if len(tiers) != Seats {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hand >= 0 {
		return // set-once before Begin: a running hand keeps its tiers
	}
	s.botTiersExplicit = true
	for i := 0; i < Seats; i++ {
		s.botTiers[i] = tiers[i]
	}
}

// getBot returns a bot instance for the given seat, hand and tier.
// A takeover may change the tier during the same hand.
// The tier for this seat is passed in to avoid needing s.mu.
func (s *Session) getBot(seat int, hand int, tier string) (plugin.BotPlayer, error) {
	// First, check the cache under botCache.mu
	s.botCache.mu.Lock()
	entry := s.botCache.bySeat[seat]
	if entry != nil && entry.hand == hand && entry.tier == tier {
		bot := entry.bot
		s.botCache.mu.Unlock()
		return bot, nil
	}
	s.botCache.mu.Unlock()

	// Cache miss: create bot
	provider := s.getBotProviderForSession()
	if provider == nil {
		return nil, fmt.Errorf("live: no bot provider for game %q", s.room.Game())
	}

	bot, err := provider.NewBot(tier, int64(hand*1000+seat))
	// A plugin may omit a built-in King tier. Resolve that tier with the
	// registered King policy, not with a host-chosen substitute move. Errors
	// from Decide or illegal replies remain hard errors, including for h0/h1.
	if err == plugin.ErrUnknownTier && s.room.Game() == protocol.GameKing && (tier == "h0" || tier == "h1") {
		bot, err = king.NewBotProvider().NewBot(tier, int64(hand*1000+seat))
	}
	if err != nil {
		return nil, err
	}

	// Store in cache under botCache.mu
	s.botCache.mu.Lock()
	// Double-check: another goroutine might have filled the cache
	entry = s.botCache.bySeat[seat]
	if entry != nil && entry.hand == hand && entry.tier == tier {
		s.botCache.mu.Unlock()
		return entry.bot, nil
	}
	s.botCache.bySeat[seat] = &botEntry{
		hand: hand,
		tier: tier,
		bot:  bot,
	}
	s.botCache.mu.Unlock()

	return bot, nil
}

// botFailureLocked preserves a bot's identity and reason; Step returns the
// hard error without applying any substitute legal move.
func (s *Session) botFailureLocked(seat int, stage string, err error) move {
	tier := s.botTiers[seat]
	if tier == "" {
		tier = "h0"
	}
	return move{failure: fmt.Errorf("live: bot %s seat %d %s: %w", tier, seat, stage, err)}
}

// botMoveLocked builds the public view, asks the bot, and validates its reply.
// Caller holds s.mu. An error never chooses a replacement move.
func (s *Session) botMoveLocked(seat int) move {
	// This pre-deal choice has no cards to evaluate and no clock. The live
	// Sueca bot always chooses por baixo, including an offline-seat rescue.
	if s.game == protocol.GameSueca && s.phase == PhaseTrumpChoice {
		return move{TrumpChoice: sueca.PorBaixo}
	}
	// Build view and legal
	view, err := s.buildBotView(seat)
	if err != nil {
		return s.botFailureLocked(seat, "view", err)
	}

	legal, err := s.buildBotLegal(seat)
	if err != nil {
		return s.botFailureLocked(seat, "legal", err)
	}

	// Get bot instance - read tier under s.mu (caller holds s.mu)
	tier := s.botTiers[seat]
	if tier == "" {
		tier = "h0" // default tier
	}
	bot, err := s.getBot(seat, s.hand, tier)
	if err != nil {
		return s.botFailureLocked(seat, "instance", err)
	}

	// ORLA alone receives the public match prefix; legacy views stay unchanged.
	if s.game == protocol.GameKing && tier == "bot_orla" {
		var totals [4]int
		copy(totals[:], s.totalBySeat)
		view = withKingBotContext(view, s.hand, totals, s.publicAuctionHistoryLocked())
	}

	// Call bot
	reply, err := bot.Decide(view, legal)
	if err != nil {
		return s.botFailureLocked(seat, "decide", err)
	}

	// Validate reply
	m, err := s.validateBotMove(seat, reply, legal)
	if err != nil {
		return s.botFailureLocked(seat, "reply", err)
	}

	return m
}

// logBotFallbackLocked records the one moment the host still plays a card the
// bot did not choose. The host keeps that safety net so a room cannot stall, but
// a silent fallback used to make a reasoning bot indistinguishable from a random
// one, so every use is now logged with the bot's own reason. Paulo, 2026-11-23:
// «make it return a hard error instead of picking "legal moves" from the list. I
// want to know if there is ANY occasion where it fails to choose a move based on
// card history played so far in the game».
func (s *Session) logBotFallbackLocked(seat int, stage string, err error) {
	tier := s.botTiers[seat]
	if tier == "" {
		tier = "h0"
	}
	code := ""
	if s.room != nil {
		code = s.room.Code
	}
	slog.Warn("live: bot fell back to a legal move it did not choose",
		"game", string(s.game),
		"room", code,
		"hand", s.hand,
		"seat", seat,
		"tier", tier,
		"phase", s.phase,
		"stage", stage,
		"err", err,
	)
}

// fallbackMoveLocked returns the first legal move for the seat.
// This is used when the bot is unavailable or returns an invalid move.
func (s *Session) fallbackMoveLocked(seat int) move {
	if s.game == protocol.GameBridge {
		legal, err := s.buildBridgeBotLegal(seat)
		if err != nil {
			return move{}
		}
		if plays, ok := legal["play"].([]any); ok && len(plays) > 0 {
			if play, ok := plays[0].(string); ok {
				return move{Play: play}
			}
		}
		return move{Pass: true}
	}
	if s.game == protocol.GameSueca {
		legal, err := s.buildSuecaBotLegal(seat)
		if err != nil {
			return move{}
		}
		if plays, ok := legal["play"].([]any); ok && len(plays) > 0 {
			if play, ok := plays[0].(string); ok {
				return move{Play: play}
			}
		}
		return move{}
	}
	legal, err := s.buildBotLegal(seat)
	if err != nil {
		return move{Pass: true}
	}

	switch s.phase {
	case PhaseAuction:
		// Declarer answer: accept by repeating winning rung, pass if no bid
		if s.declarer >= 0 && seat == s.declarer {
			if bids, ok := legal["bid"].([]any); ok && len(bids) > 0 {
				if bid, ok := bids[0].(string); ok {
					return move{Bid: bid}
				}
			}
			if pass, ok := legal["pass"].(bool); ok && pass {
				return move{Pass: true}
			}
			return move{Pass: true}
		}

		// Regular auction: bid the first legal rung, else pass
		if bids, ok := legal["bid"].([]any); ok && len(bids) > 0 {
			if bid, ok := bids[0].(string); ok {
				return move{Bid: bid}
			}
		}
		if pass, ok := legal["pass"].(bool); ok && pass {
			return move{Pass: true}
		}

	case PhasePlaying:
		// Playing: play the first legal card
		if plays, ok := legal["play"].([]any); ok && len(plays) > 0 {
			if play, ok := plays[0].(string); ok {
				return move{Play: play}
			}
		}
	}

	return move{Pass: true}
}

// UseBotProvider installs a per-session bot provider override.
// It is intended for tests that need to inject a fake provider.
func (s *Session) UseBotProvider(p plugin.BotProvider) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.botProviderOverride = p
	if s.game == protocol.GameKing {
		// King creates its actors at hand start, before a possibly card-less
		// frustrado. An injected provider must replace those cached actors too.
		s.clearBotCache()
	}
}
