package live

import (
	"cardmaster-local/server/bridge"
	"cardmaster-local/server/protocol"
)

// claimMove is the wire shape of {"claim": {"tricks": N}}: the claimer asks the
// table to award its side N of the tricks still to be played (0 concedes).
type claimMove struct {
	Tricks int `json:"tricks"`
}

// bridgeClaim is a pending claim or concession (#413, WBF Laws 68-71). Play is
// suspended while it exists. Voters are the human opposing seats that must
// answer; an opposing bot never votes while a human can (it defers to the
// person), and with no human opponent the public verifier decides at once.
// Exported fields only: it is persisted with the session (recovery.go).
type bridgeClaim struct {
	Seat      int
	Tricks    int
	Remaining int
	Voters    []int
	Votes     map[int]string
}

func sideName(seat int) string {
	if seat%2 == 0 {
		return "ns"
	}
	return "ew"
}

// claimEligibleLocked reports whether seat may start a claim now: only after
// the opening lead, never by dummy, never over a pending claim.
func (s *Session) claimEligibleLocked(seat int) bool {
	g := s.bridge
	if g == nil || s.phase != PhasePlaying || g.round == nil || g.round.Finished() || g.claim != nil {
		return false
	}
	if _, ok := g.round.DummyReveal(); !ok {
		return false
	}
	return seat >= 0 && seat < Seats && bridge.Player(seat) != g.contract.Dummy
}

// claimVotersLocked lists the human seats that must answer a claim by seat:
// the opposing seats, dummy excluded (declarer answers for the declaring side).
func (s *Session) claimVotersLocked(claimer int) []int {
	voters := []int{}
	for seat := 0; seat < Seats; seat++ {
		if seat%2 == claimer%2 || bridge.Player(seat) == s.bridge.contract.Dummy {
			continue
		}
		if s.actors[seat] == actorHuman {
			voters = append(voters, seat)
		}
	}
	return voters
}

func (c *bridgeClaim) isVoter(seat int) bool {
	for _, v := range c.Voters {
		if v == seat {
			return true
		}
	}
	return false
}

// needVotes are the voters who have not answered yet.
func (c *bridgeClaim) needVotes() []int {
	need := []int{}
	for _, v := range c.Voters {
		if _, done := c.Votes[v]; !done {
			need = append(need, v)
		}
	}
	return need
}

// claimTotalDecl is the declaring side's final trick count if the claim stands.
func (s *Session) claimTotalDecl(c *bridgeClaim) int {
	g := s.bridge
	won := g.round.Tricks()
	if bridge.Player(c.Seat).SameSide(g.contract.Declarer) {
		return won + c.Tricks
	}
	return won + c.Remaining - c.Tricks
}

// bridgeClaimInfoLocked is the claim block of seat's snapshot. The claimer's
// remaining hand rides ONLY to the opposing deciding seats: never to the
// claimer, the claimer's partner, dummy or a spectator.
func (s *Session) bridgeClaimInfoLocked(seat int) *protocol.BridgeClaim {
	g := s.bridge
	c := g.claim
	if c == nil || g.round == nil {
		return nil
	}
	info := &protocol.BridgeClaim{
		Seat: c.Seat, Side: sideName(c.Seat), Tricks: c.Tricks, Remaining: c.Remaining,
		TotalDecl: s.claimTotalDecl(c), NeedVotes: c.needVotes(),
	}
	if len(c.Votes) > 0 {
		info.Votes = map[int]string{}
		for k, v := range c.Votes {
			info.Votes[k] = v
		}
	}
	if seat >= 0 && seat < Seats && c.isVoter(seat) && seat%2 != c.Seat%2 {
		info.Hand = cardCodes(g.round.Hand(bridge.Player(c.Seat)))
	}
	return info
}

func (s *Session) proposeBridgeClaimLocked(seat, tricks int) error {
	g := s.bridge
	if !s.claimEligibleLocked(seat) {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	remaining := g.round.Remaining()
	if tricks < 0 || tricks > remaining {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	g.claim = &bridgeClaim{
		Seat: seat, Tricks: tricks, Remaining: remaining,
		Voters: s.claimVotersLocked(seat), Votes: map[int]string{},
	}
	c := g.claim
	if err := s.broadcast(protocol.TClaimProposed, protocol.ClaimProposed{
		Seat: seat, Side: sideName(seat), Tricks: tricks, Remaining: remaining,
		TotalDecl: s.claimTotalDecl(c),
	}); err != nil {
		return err
	}
	if len(c.Voters) > 0 {
		return nil
	}
	// Only bots oppose the claim: the zero-leak public verifier decides now.
	if bridge.VerifyPublicClaim(g.round, bridge.Player(seat), tricks) {
		return s.resolveBridgeClaimLocked(true, "")
	}
	return s.resolveBridgeClaimLocked(false, "not_guaranteed")
}

func (s *Session) answerBridgeClaimLocked(seat int, answer string) error {
	g := s.bridge
	c := g.claim
	if c == nil || !c.isVoter(seat) || (answer != "accept" && answer != "reject") {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	if _, done := c.Votes[seat]; done {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	if answer == "reject" {
		reason := "rejected"
		if s.actors[seat] == actorBot {
			reason = "not_guaranteed"
		}
		return s.resolveBridgeClaimLocked(false, reason)
	}
	c.Votes[seat] = answer
	if len(c.needVotes()) == 0 {
		return s.resolveBridgeClaimLocked(true, "")
	}
	return nil
}

// cancelBridgeClaimLocked withdraws the pending claim; only its claimer may.
func (s *Session) cancelBridgeClaimLocked(seat int) error {
	c := s.bridge.claim
	if c == nil || c.Seat != seat {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	return s.resolveBridgeClaimLocked(false, "cancelled")
}

// resolveBridgeClaimLocked closes the pending claim. An accepted claim settles
// the round and ends the board through the standard board-end frames; any
// other outcome clears the claim and play resumes from the exact pre-claim
// state, with nothing about the hidden hands revealed.
func (s *Session) resolveBridgeClaimLocked(accepted bool, reason string) error {
	g := s.bridge
	c := g.claim
	g.claim = nil
	if err := s.broadcast(protocol.TClaimResolved, protocol.ClaimResolved{
		Accepted: accepted, Seat: c.Seat, Tricks: c.Tricks, Reason: reason,
	}); err != nil {
		return err
	}
	if !accepted {
		return nil
	}
	cur := g.round.CurrentTrick()
	if err := g.round.SettleClaim(bridge.Player(c.Seat), c.Tricks); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	s.recordBridgeClaimLocked(c, cur)
	return s.endBridgeHandLocked()
}

// bridgeClaimBotAnswerLocked is the answer ("accept" or "reject") of a bot that
// holds a claim vote (a human voter whose seat was rescued by a bot): the public
// verifier only. It is "" when no bridge claim is pending.
func (s *Session) bridgeClaimBotAnswerLocked() string {
	g := s.bridge
	if s.game != protocol.GameBridge || g == nil || g.claim == nil {
		return ""
	}
	c := g.claim
	if bridge.VerifyPublicClaim(g.round, bridge.Player(c.Seat), c.Tricks) {
		return "accept"
	}
	return "reject"
}
