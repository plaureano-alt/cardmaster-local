package live

import (
	"cardmaster-local/server/bridge"
	"cardmaster-local/server/protocol"
)

// bridgeSystemOfTier maps an internal Bridge bot tier to the partnership
// system it plays. Only these tiers ("" is the default h0) are known; a
// registered API bot, another tier or a human seat has no known system, so nothing is
// explained for it (#414: honest no-data).
func bridgeSystemOfTier(tier string) string {
	switch tier {
	case "", "h0", "h1", "bot_timoneiro", "bot_almirante", "bot_astrb":
		return bridge.ProfileBBO2Over1SAYC
	}
	return ""
}

// bridgeSeatSystemLocked is the known system of seat, "" for a human or an
// unknown occupant. Caller holds s.mu.
func (s *Session) bridgeSeatSystemLocked(seat int) string {
	if seat < 0 || seat >= Seats || s.actors[seat] != actorBot {
		return ""
	}
	if s.registeredBotSeat(seat) {
		return "" // a registered external bot plays its own, unknown system
	}
	return bridgeSystemOfTier(s.botTiers[seat])
}

func bridgeWireExplanation(system string, e bridge.CallExplanation) *protocol.BridgeCallExplanation {
	tags := append([]string{}, e.Tags...)
	return &protocol.BridgeCallExplanation{System: system, Convention: e.ConventionID, MeaningKey: e.MeaningKey, Tags: tags}
}

// bridgeExplainLocked explains call, about to be made by seat, from the public
// auction only; nil when seat's system is unknown or the call is unmapped.
func (s *Session) bridgeExplainLocked(seat int, call bridge.Call) *protocol.BridgeCallExplanation {
	g := s.bridge
	system := s.bridgeSeatSystemLocked(seat)
	if g == nil || g.auction == nil || system == "" {
		return nil
	}
	e, ok := bridge.ExplainPublicCall(g.board.Dealer, g.auction.Calls(), bridge.Player(seat), call, system)
	if !ok {
		return nil
	}
	return bridgeWireExplanation(system, e)
}

// bridgeCandidatesLocked maps every legal call of seat's turn to how seat's
// partner reads it. Only a known-system bot partner yields entries; nil
// otherwise, so a human partner leaves the payload byte-identical.
func (s *Session) bridgeCandidatesLocked(seat int) map[string]protocol.BridgeCallExplanation {
	g := s.bridge
	if g == nil || g.auction == nil || s.phase != PhaseAuction {
		return nil
	}
	system := s.bridgeSeatSystemLocked((seat + 2) % 4)
	if system == "" || int(g.auction.Turn()) != seat || g.claim != nil {
		return nil
	}
	out := map[string]protocol.BridgeCallExplanation{}
	for _, c := range g.auction.LegalCalls() {
		if e, ok := bridge.ExplainPublicCall(g.board.Dealer, g.auction.Calls(), bridge.Player(seat), c, system); ok {
			out[c.String()] = *bridgeWireExplanation(system, e)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// recordCall stores expl for the call just made, keeping callExpl
// parallel to the auction even for a recovered older session.
func (g *bridgeGame) recordCall(expl *protocol.BridgeCallExplanation) {
	n := len(g.auction.Calls())
	for len(g.callExpl) < n-1 {
		g.callExpl = append(g.callExpl, protocol.BridgeCallExplanation{})
	}
	var e protocol.BridgeCallExplanation
	if expl != nil {
		e = *expl
	}
	g.callExpl = append(g.callExpl[:n-1], e)
}
