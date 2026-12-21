package live

import (
	"encoding/json"
	"fmt"

	"cardmaster-local/server/king"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
)

// declarationMenu is a list of complete wire payloads, not a suggested answer.
// All four suits are legal under King's current SetTrump validation.
func declarationMenu() []any {
	menu := []any{}
	for _, suit := range []string{"C", "D", "H", "S"} {
		menu = append(menu, map[string]any{"trump": suit})
	}
	for _, leader := range []string{"self", "left"} {
		menu = append(menu, map[string]any{"trump": nil, "first_leader": leader})
	}
	return menu
}

// publicDeclarationState gives spectators the same declaration/wait and opener
// as seated players, without borrowing a seat's hand or its legal actions.
func (s *Session) publicDeclarationState() (protocol.State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.publicDeclarationStateLocked()
}

func (s *Session) publicDeclarationStateLocked() (protocol.State, bool) {
	if s.game != protocol.GameKing || s.table == nil || (s.phase != "declaration" &&
		(s.table.AuctionResult == nil || s.table.AuctionResult.FirstLeader == nil)) {
		return protocol.State{}, false
	}
	return s.stateForLocked(-1), true
}

func (s *Session) applyTrumpLocked(seat int, declaration king.TrumpDeclaration) error {
	if s.phase != "declaration" || s.table == nil {
		return errIllegal(WhyWrongPhase)
	}
	if seat != s.declarer {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	if ownerDeclaring(s.table) {
		// Legacy set_trump spelling of the owner's suit / no-trump declaration.
		if declaration.Trump != nil && *declaration.Trump != "" {
			return s.applyOwnerDeclarationLocked(seat, king.OwnerDeclaration{Mode: king.DeclareSuit, Suit: *declaration.Trump})
		}
		return s.applyOwnerDeclarationLocked(seat, king.OwnerDeclaration{Mode: king.DeclareNoTrump, Opener: declaration.FirstLeader})
	}
	step := plugin.Step{Kind: plugin.KindSetTrump, Fields: map[string]json.RawMessage{
		"seat": mustJSON(seat), "payload": mustJSON(declaration),
	}}
	if err := s.table.SetTrump(step); err != nil {
		return fmt.Errorf("set_trump: %w", err)
	}
	s.firstLeader = s.table.Leader
	s.anchor = anchorForContract(s.table.Contract)
	s.declarer = -1
	s.phase = PhasePlaying
	return nil
}

// ownerDeclaring is true while the beneficiado has refused a standing offer
// and the auction is not yet closed: the declaration is still to be made.
func ownerDeclaring(table *king.Table) bool {
	return table != nil && table.Auction != nil && !table.AuctionClosed
}

// ownerDeclarationMenu lists the complete legal `declare` payloads: four
// suits, no trump with either opener, and nulos unless an 8+ was ever offered.
func ownerDeclarationMenu(a *king.Auction) []any {
	menu := []any{}
	for _, d := range king.OwnerDeclarationMenu(a != nil && a.EightPlusOffered) {
		menu = append(menu, d)
	}
	return menu
}

// openOwnerDeclarationLocked is the refusal: the owner passed on the standing
// offer, so the table waits (no clock) for his declaration.
func (s *Session) openOwnerDeclarationLocked() error {
	if !s.table.Auction.CanRetake() {
		return errIllegal(WhyIllegalBid)
	}
	s.phase = "declaration"
	s.declarer = s.beneficiado
	return nil
}

// applyOwnerDeclarationLocked settles a refusal with the owner's declaration:
// a suit or no trump (a festa played up under the chosen trump) or nulos.
// Nulos after any 8+ offer is a hard error, never a substitution.
func (s *Session) applyOwnerDeclarationLocked(seat int, d king.OwnerDeclaration) error {
	if s.phase != "declaration" || s.table == nil || !ownerDeclaring(s.table) {
		return errIllegal(WhyWrongPhase)
	}
	if seat != s.declarer {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	if err := d.Validate(s.table.Auction); err != nil {
		return errIllegal(WhyIllegalBid)
	}
	s.recordOwnerDeclarationLocked(d)
	if d.Mode == king.DeclareNulos {
		return s.settleChoiceLocked("nulos")
	}
	trump, err := d.Trump()
	if err != nil {
		return errIllegal(WhyBadMove)
	}
	if err := s.settleChoiceLocked("cartear"); err != nil {
		return err
	}
	return s.applyTrumpLocked(seat, trump)
}
