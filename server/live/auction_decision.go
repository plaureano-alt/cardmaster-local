package live

import (
	"slices"

	"cardmaster-local/server/king"
	"cardmaster-local/server/protocol"
)

// beneficiadoVoices is shared by the human wire menu and the bot legal menu.
func beneficiadoVoices(a *king.Auction) []string {
	if a == nil || a.Settled() || !a.Closed() {
		return nil
	}
	if a.Best == nil {
		return []string{"frustrado", "cartear", "nulos"}
	}
	// #145 / #139: a surviving bidder may still raise. The beneficiary
	// must accept or ask for more; refusing does not yet allow starting play.
	if !a.CanRetake() {
		voices := []string{"accept", "curto"}
		if a.CanEightOrNulos() {
			voices = append(voices, "eight_or_nulos")
		}
		return voices
	}
	// Passed bidders' offers are no longer acceptable (#145 comment 2250).
	voices := []string{"frustrado", "cartear"}
	if !a.EightPlusOffered {
		voices = append(voices, "nulos")
	}
	return voices
}

// applyAuctionDecisionLocked handles the beneficiado's four voices. Legacy bid/pass
// answers still reach settleLocked, using the same settlement path.
func (s *Session) applyAuctionDecisionLocked(seat int, choice string) error {
	if s.phase != PhaseAuction || s.table == nil || s.declarer < 0 {
		return errIllegal(WhyWrongPhase)
	}
	if seat != s.declarer {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	if !slices.Contains(beneficiadoVoices(s.table.Auction), choice) {
		return errIllegal(WhyIllegalBid)
	}
	if choice == "curto" || choice == "eight_or_nulos" {
		a := s.table.Auction
		if !a.RefusalLegal() {
			return errIllegal(WhyIllegalBid)
		}
		ask := a.Curto
		event := protocol.TAuctionCurto
		if choice == "eight_or_nulos" {
			ask = a.EightOrNulos
			event = protocol.TAuctionUltimatum
		}
		if err := ask(); err != nil {
			return errIllegal(WhyIllegalBid)
		}
		s.auctionActionLocked(seat, choice, false)
		s.declarer = -1
		return s.broadcast(event, protocol.AuctionCurto{Seat: seat, Bid: a.Best.String()})
	}
	if choice == "cartear" && s.table.Auction.Best != nil {
		// Refusing a standing offer to play positive: the owner now declares.
		if !s.table.Auction.RefusalLegal() {
			return errIllegal(WhyIllegalBid)
		}
		s.auctionActionLocked(seat, "", true)
		return s.openOwnerDeclarationLocked()
	}
	return s.settleChoiceLocked(choice)
}

// settleChoiceLocked records an explicit final choice and emits the actual
// contract (not the hypothetical contract of a refused standing bid).
func (s *Session) settleChoiceLocked(choice string) error {
	a := s.table.Auction
	result := king.AuctionResult{Owner: s.beneficiado}
	switch choice {
	case "accept":
		if a.Best == nil || a.Leader == nil {
			return errIllegal(WhyIllegalBid)
		}
		buyer := *a.Leader
		result = king.AuctionResult{Owner: buyer, Buyer: &buyer, Bid: a.Best}
	case "frustrado", "cartear":
		if !a.RefusalLegal() {
			return errIllegal(WhyIllegalBid)
		}
	case "nulos":
		if !a.RefusalLegal() {
			return errIllegal(WhyIllegalBid)
		}
		if a.EightPlusOffered {
			return errIllegal(WhyIllegalBid)
		}
	default:
		return errIllegal(WhyBadMove)
	}
	if err := s.table.ExpectAuctionClosed(auctionExpectStep(result, choice)); err != nil {
		return errIllegal(WhyIllegalBid)
	}
	sale := result.Buyer != nil
	// Final voices are evidence too. Legacy bid/pass paths already recorded
	// their answer; the dedicated action records the precise new voice here.
	if s.lastAuctionSpeechSeatLocked() != s.beneficiado {
		if a.Best != nil {
			s.auctionActionLocked(s.beneficiado, choice, false)
		}
	}
	s.onSettleMatchLocked(sale)
	s.recordBeneficiadoChoiceLocked(choice)
	s.declarer = -1
	positive := choice == "cartear" || (sale && a.Best.Direction == king.Up)
	if !positive {
		s.table.Trump = nil
		s.table.TrumpDeclared = true
	}
	if err := s.broadcast(protocol.TAuctionClosed, protocol.AuctionClosed{
		Owner: &result.Owner, Buyer: result.Buyer, Bid: bidJSON(result.Bid),
		Frustrated: choice == "frustrado", Contract: string(s.table.Contract), BeneficiadoChoice: choice,
	}); err != nil {
		return err
	}
	if positive {
		s.phase = "declaration"
		s.declarer = result.Owner
		return nil // No clock: a human may take as long as needed.
	}
	s.table.Leader = lawALeader(result, s.table.Contract)
	s.firstLeader = s.table.Leader
	s.anchor = anchorForContract(s.table.Contract)
	s.phase = PhasePlaying
	if choice == "frustrado" {
		return s.endHandLocked() // 100/75, no cards and no buyer/payment
	}
	return nil
}
