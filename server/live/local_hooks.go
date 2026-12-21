
package live

import (
	"cardmaster-local/server/bridge"
	"cardmaster-local/server/king"
	"cardmaster-local/server/plugin"
	"cardmaster-local/server/protocol"
)

type sessionOnlineFields struct {
	speeches []protocol.AuctionSpeech
}
type bridgeOnlineFields struct{}

func (s *Session) clearBridgePrebuiltBoardsLocked() {}
func (g *bridgeGame) boardsTotal() int              { return BridgeBoardsPerMatch }
func (s *Session) nextBridgeBoardLocked(boardIndex int) (bridge.Board, error) {
	return bridge.RandomBoard(s.rng, boardIndex), nil
}
func (s *Session) nextBridgeDealerLocked(boardIndex int) int {
	return (s.beneficiadoBase + boardIndex) % Seats
}

func (s *Session) publicAuctionHistoryLocked() []protocol.AuctionSpeech {
	return append([]protocol.AuctionSpeech(nil), s.speeches...)
}
func (s *Session) lastAuctionSpeechSeatLocked() int {
	if len(s.speeches) == 0 {
		return -1
	}
	return s.speeches[len(s.speeches)-1].Seat
}
func (s *Session) auctionActionLocked(seat int, bid string, pass bool) {
	voice := protocol.AuctionSpeech{Seat: seat}
	switch {
	case pass:
		voice.Passed = true
	case bid == "curto":
		voice.Curto = true
	case bid == "eight_or_nulos":
		voice.Curto, voice.Ultimatum = true, true
	default:
		voice.Bid = bid
	}
	s.speeches = append(s.speeches, voice)
}
func (s *Session) onDealStartLocked()                                    { s.speeches = nil }
func (s *Session) onPartnershipDealLocked(_ [][]string)                  { s.speeches = nil }
func (s *Session) onMatchStartLocked()                                   {}
func (s *Session) onMatchRecordStartLocked()                             {}
func (s *Session) onHandScoreLocked(_ []int)                             {}
func (s *Session) onMatchEndLocked(_ []int)                              {}
func (s *Session) onHandSummaryLocked(_ scoresRow)                       {}
func (s *Session) onSettleMatchLocked(_ bool)                            {}
func (s *Session) onSeatOccupationLocked(_ int, _ bool)                  {}
func (s *Session) onSeatInitLocked(_ int)                                {}
func (s *Session) onStepSetupLocked(step plugin.Step, _ int) plugin.Step { return step }
func (s *Session) touchHumanLocked(_ int)                                {}
func (s *Session) isHumanActorLocked(_ int) bool                         { return true }
func (s *Session) onSeatAbandonLocked(_ int)                             {}
func (s *Session) hasFixtureDealsLocked() bool                           { return false }
func (s *Session) onExternalTurnLocked()                                 {}
func (s *Session) isExternallyManagedLocked() bool                       { return false }
func (s *Session) externallyManaged() bool                               { return false }
func (s *Session) isExternalSeatLocked(_ int) bool                       { return false }
func (s *Session) registeredBotSeat(_ int) bool                          { return false }
func (s *Session) isSpecialTableLocked() bool                            { return false }
func (s *Session) actionCommitBlockedLocked() error                      { return nil }
func (s *Session) bridgeStartCheckLocked() error                         { return nil }
func (s *Session) onTableModeMarkLocked()                                {}
func (s *Session) populateExtraTableInfoLocked(_ *protocol.BridgeInfo)   {}
func (s *Session) recordBridgeDealLocked()                               {}
func (s *Session) recordBridgePassOutLocked()                            {}
func (s *Session) onBridgeHandDoneLocked(_ int)                          {}
func (s *Session) onSuecaHandDoneLocked()                                {}
func (s *Session) finishBridgeBoardOnlineLocked(raw []byte) error {
	return s.finishBridgeBoardCommittedLocked(raw)
}
func (s *Session) recordSuecaTrumpLocked(_ string)                        {}
func (s *Session) recordOwnerDeclarationLocked(_ king.OwnerDeclaration)   {}
func (s *Session) recordBeneficiadoChoiceLocked(_ string)                 {}
func (s *Session) recordBridgeClaimLocked(_ *bridgeClaim, _ bridge.Trick) {}
func (s *Session) MarkDisconnect()                                        {}
func (s *Session) markSpecialTableInterruption(_ int)                     {}
