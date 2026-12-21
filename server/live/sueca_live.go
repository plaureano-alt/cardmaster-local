package live

import (
	"encoding/json"
	"time"

	"cardmaster-local/server/protocol"
	"cardmaster-local/server/sueca"
)

type suecaScoresRow struct {
	Hand       int    `json:"hand"`
	Dealer     int    `json:"dealer"`
	Trump      string `json:"trump"`
	TeamPoints [2]int `json:"team_points"`
	TricksWon  [2]int `json:"tricks_won"`
	RisksWon   [2]int `json:"risks_won"`
	RisksTotal [2]int `json:"risks_total"`
}

func teamForSeat(seat int) int {
	if seat%2 == 0 {
		return 0
	}
	return 1
}

func (s *Session) beginSuecaAt(beneficiado int) error {
	if err := s.room.EnsureSeats(Seats); err != nil {
		return err
	}
	s.mu.Lock()
	if s.phase != PhaseLobby || s.gameClosed {
		s.mu.Unlock()
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if beneficiado >= 0 && beneficiado < Seats {
		s.beneficiadoBase = beneficiado
	}
	if s.sueca == nil {
		table, err := sueca.NewTable(s.nextBeneficiadoLocked())
		if err != nil {
			s.mu.Unlock()
			return err
		}
		s.sueca = table
	}
	var bots []int
	for seat := 0; seat < Seats; seat++ {
		if !s.claimed[seat] {
			bots = append(bots, seat)
		}
	}
	var overrides []string
	if s.botTiersExplicit {
		overrides = s.botTiers[:]
	}
	tiers := s.room.ResolveSuecaBotTiers(bots, overrides)
	copy(s.botTiers[:], tiers)
	// Sueca matches are rated like King's (Paulo 2026-11-23: bots are
	// classified from complete games on the server). The window must open
	// here too — suecaGameFlowLocked closes it.
	s.onMatchStartLocked()
	s.onMatchRecordStartLocked()
	s.mu.Unlock()
	if err := s.FillBots(); err != nil {
		return err
	}
	return s.startSuecaHand()
}

func (s *Session) playNextSuecaHand() error {
	s.mu.Lock()
	phase := s.phase
	s.mu.Unlock()
	if phase != PhaseHandEnd {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if err := s.FillBots(); err != nil {
		return err
	}
	return s.startSuecaHand()
}

func (s *Session) startSuecaHand() error {
	s.mu.Lock()
	if s.sueca == nil {
		table, err := sueca.NewTable(s.nextBeneficiadoLocked())
		if err != nil {
			s.mu.Unlock()
			return err
		}
		s.sueca = table
	}
	// Clear the previous hand without dealing or exposing cards before the
	// dealer's choice. Match totals and the engine's rotated dealer survive.
	table, err := sueca.NewTable(s.sueca.Dealer)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	table.Risks = s.sueca.Risks
	s.sueca = table
	s.hand++
	s.beneficiado = s.sueca.Dealer
	s.phase = PhaseTrumpChoice
	s.anchor = "rule.sueca.deal"
	s.lastTrickAt = time.Time{}
	// A paced driver can open the next hand outside the API coordinator.
	// Publish a new revision so it issues a fresh turn and private snapshots.
	s.onExternalTurnLocked()
	s.mu.Unlock()
	s.room.SetHand(s.hand, true)
	s.room.PublishPendingRoster()
	bErr := s.broadcast(protocol.THandStarted, protocol.HandStarted{
		Index: s.hand,
		Kind:  protocol.HandNormal,
	})
	sErr := s.sendStates()
	if bErr != nil {
		return bErr
	}
	return sErr
}

func suecaLegalCodes(table *sueca.Table, phase string, seat int) json.RawMessage {
	if seat < 0 || seat >= Seats {
		return nil
	}
	codes := struct {
		Bid         []string `json:"bid"`
		Pass        bool     `json:"pass"`
		Play        []string `json:"play"`
		TrumpChoice []string `json:"trump_choice,omitempty"`
	}{Bid: []string{}, Play: []string{}}
	if table != nil && phase == PhaseTrumpChoice && table.Dealer == seat {
		codes.TrumpChoice = []string{sueca.PorCima, sueca.PorBaixo}
	}
	if table != nil && phase == PhasePlaying && table.HandResult() == nil && table.Turn == seat {
		legal, _ := table.LegalMoves(seat)
		for _, card := range legal {
			codes.Play = append(codes.Play, card.String())
		}
	}
	raw, err := json.Marshal(codes)
	if err != nil {
		return json.RawMessage(`{"bid":[],"pass":false,"play":[]}`)
	}
	return raw
}

func (s *Session) suecaStateForLocked(seat int) protocol.State {
	state := protocol.State{
		You:        seat,
		Phase:      s.phase,
		RuleAnchor: s.anchor,
		Names:      s.namesLocked(),
	}
	if s.sueca == nil {
		return state
	}
	risks := s.sueca.Risks
	state.RisksTotal = &risks
	if s.hand >= 0 {
		h := s.hand
		state.HandIndex = &h
	}
	if expected, ok := s.turnLocked(); ok && expected >= 0 && expected < Seats {
		// #324/#197: the engine's own actor (Sueca passes to the RIGHT, so a
		// client must never infer it from lead+count). Public and identical
		// for every seat; absent between hands, so no prompt is ever invented.
		state.ExpectedSeat = &expected
	}
	if s.phase == PhaseTrumpChoice {
		dealer := s.sueca.Dealer
		state.Dealer = &dealer
		state.Legal = suecaLegalCodes(s.sueca, s.phase, seat)
		return state
	}
	if seat >= 0 && seat < Seats && (s.phase == PhaseAuction || s.phase == PhasePlaying) {
		hand := sueca.SortHand(s.sueca.Hands[seat], s.sueca.Trump)
		state.Hand = make([]string, 0, len(hand))
		for _, card := range hand {
			state.Hand = append(state.Hand, card.String())
		}
	}
	if s.phase == PhasePlaying {
		tn := len(s.sueca.Tricks) + 1
		if tn > sueca.TricksPerHand {
			tn = sueca.TricksPerHand
		}
		state.TrickNumber = &tn
	}
	state.Trump = string(s.sueca.Trump)
	// Gitea #149: the turned card stays on the table, visible to every seat,
	// until the hand plays it.  Public information, exactly like the suit.
	if s.phase == PhasePlaying && !s.sueca.TurnedCardPlayed() {
		state.TrumpCard = s.sueca.TrumpCard.String()
	}
	if len(s.sueca.Current) > 0 {
		plays := make([]protocol.SeatCard, 0, len(s.sueca.Current))
		for _, play := range s.sueca.Current {
			plays = append(plays, protocol.SeatCard{Seat: play.Seat, Card: play.Card.String()})
		}
		state.Trick = &protocol.TrickInfo{Lead: s.sueca.Leader, Plays: plays, Winner: -1}
	}
	tricksWon := map[int]int{}
	for _, trick := range s.sueca.Tricks {
		tricksWon[trick.Winner]++
	}
	state.TricksWon = tricksWon
	var points [2]int
	for _, trick := range s.sueca.Tricks {
		for _, play := range trick.Plays {
			points[teamForSeat(trick.Winner)] += sueca.CardPoints(play.Card)
		}
	}
	state.CardPoints = &points
	if s.phase == PhasePlaying {
		dealer := s.sueca.Dealer
		state.Dealer = &dealer
		if n := len(s.sueca.Tricks); n > 0 {
			last := s.sueca.Tricks[n-1]
			info := &protocol.LastTrick{Lead: last.Lead, Winner: last.Winner}
			for _, play := range last.Plays {
				info.Plays = append(info.Plays, protocol.SeatCard{Seat: play.Seat, Card: play.Card.String()})
				info.Points += sueca.CardPoints(play.Card)
			}
			state.LastTrick = info
		}
	}
	state.Legal = suecaLegalCodes(s.sueca, s.phase, seat)
	return state
}

// applySuecaChoiceLocked is the only path from the pre-deal choice to play.
func (s *Session) applySuecaChoiceLocked(seat int, choice string) error {
	if s.phase != PhaseTrumpChoice || s.sueca == nil {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if seat != s.sueca.Dealer {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	if choice != sueca.PorCima && choice != sueca.PorBaixo {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	if err := s.sueca.StartHandWithChoice(sueca.ShuffledDeck(s.rng), choice); err != nil {
		return err
	}
	cards := make([][]string, Seats)
	for player, hand := range s.sueca.Hands {
		for _, card := range hand {
			cards[player] = append(cards[player], card.String())
		}
	}
	s.onPartnershipDealLocked(cards)
	s.recordSuecaTrumpLocked(choice)
	s.phase = PhasePlaying
	s.anchor = "rule.sueca.play"
	return s.broadcast(protocol.TTrumpChosen, protocol.TrumpChosen{
		Seat: seat, Choice: choice, Trump: string(s.sueca.Trump), TrumpCard: s.sueca.TrumpCard.String(),
	})
}

func (s *Session) applySuecaPlayLocked(seat int, token string) error {
	if s.phase != PhasePlaying || s.sueca == nil || s.sueca.HandResult() != nil {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if s.sueca.Turn != seat {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	card, err := sueca.ParseCard(token)
	if err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	before := len(s.sueca.Tricks)
	if err := s.sueca.Play(seat, card); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalPlay)
	}
	if err := s.broadcast(protocol.TTrickPlayed, protocol.TrickPlayed{Seat: seat, Card: card.String()}); err != nil {
		return err
	}
	if len(s.sueca.Tricks) == before {
		return nil
	}
	trick := s.sueca.Tricks[len(s.sueca.Tricks)-1]
	winning := ""
	for _, play := range trick.Plays {
		if play.Seat == trick.Winner {
			winning = play.Card.String()
			break
		}
	}
	s.lastTrickAt = time.Now()
	if err := s.broadcast(protocol.TTrickWon, protocol.TrickWon{Seat: trick.Winner, Card: &winning}); err != nil {
		return err
	}
	if s.sueca.HandResult() != nil {
		return s.endSuecaHandLocked()
	}
	return nil
}

func (s *Session) endSuecaHandLocked() error {
	result := s.sueca.HandResult()
	if result == nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalPlay)
	}
	// Fixed-rule anchors, audited item by item against suecaria.com/sueca/variantes
	// (rev. 2026-11-03) in Gitea #162: a 60-60 hand marks nobody and the next hand
	// is worth the normal amount (Almeirim, Azambuja and Vila Flor regulations all
	// say the same), and a renúncia cannot happen because LegalMoves only offers
	// legal cards.  The old TODOs here pointed at #86, which is a King auction
	// ruling, not a Sueca one.
	s.onSuecaHandDoneLocked()
	teamTotals := s.sueca.Risks
	for seat := 0; seat < Seats; seat++ {
		s.totalBySeat[seat] = teamTotals[teamForSeat(seat)]
	}
	row := suecaScoresRow{
		Hand:       s.hand,
		Dealer:     result.Dealer,
		Trump:      string(s.sueca.Trump),
		TeamPoints: result.TeamPoints,
		TricksWon:  result.TricksWon,
		RisksWon:   result.RisksWon,
		RisksTotal: teamTotals,
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	historyRow := json.RawMessage(raw)
	s.history = append(s.history, historyRow)
	if err := s.broadcast(protocol.THandHistoryAppend, protocol.HandHistoryAppend{Row: historyRow}); err != nil {
		return err
	}
	totals := map[int]int{}
	for seat, total := range s.totalBySeat {
		totals[seat] = total
	}
	rows := make([]json.RawMessage, len(s.history))
	copy(rows, s.history)
	if err := s.broadcast(protocol.THandEnded, protocol.HandEnded{Totals: totals, HistoryRows: rows}); err != nil {
		return err
	}
	if err := s.broadcast(protocol.TScoresheet, protocol.Scoresheet{Rows: rows}); err != nil {
		return err
	}
	s.phase = PhaseHandEnd
	s.room.SetHand(s.hand, false)
	return s.suecaGameFlowLocked()
}

func (s *Session) suecaGameFlowLocked() error {
	totals := append([]int(nil), s.totalBySeat...)
	nextBeneficiado := -1
	if s.sueca != nil && !s.sueca.MatchOver {
		nextBeneficiado = s.sueca.Dealer
	}
	over := protocol.HandOver{HandNo: s.hand + 1, Scores: totals, NextBeneficiado: nextBeneficiado}
	s.lastHandOver = &over
	if err := s.broadcast(protocol.THandOver, over); err != nil {
		return err
	}
	if s.sueca == nil || !s.sueca.MatchOver {
		return nil
	}

	// Match ends the moment a team reaches sueca.TargetRisks (4), the length of a
	// Suecaria table.  Their Saturday tournament plays to 3, which we do not
	// support; the audit in Gitea #162 left this as the only untested edge here.
	s.phase = PhaseMatchEnd
	// Bots are classified like registered users (Paulo 2026-11-23): a complete
	// Sueca match feeds the rating bank exactly as a King one does.
	s.onHandScoreLocked(totals)
	s.onMatchEndLocked(totals)
	s.gameEnded = true
	s.rematchAsked = s.humanSeatsLocked()
	s.rematchAccept = map[int]bool{}
	for _, seat := range s.botSeatsLocked() {
		s.rematchAccept[seat] = true
	}
	result := suecaGameOutcome(totals, s.sueca.WinnerTeam)
	s.lastGameOver = &result
	if err := s.broadcast(protocol.TGameOver, result); err != nil {
		return err
	}
	return s.broadcast(protocol.TRematchPrompt, protocol.RematchPrompt{Seats: s.rematchAsked})
}

// suecaGameOutcome is gameOutcome for a Sueca match: the scores stay the per-seat
// team risks, but the winners are exclusively the two seats of winnerTeam (#194).
// Both teams normally hold risks at match end (2-1, 3-1 ...), so "total > 0"
// would crown the losers too. winnerTeam -1 (no winner) crowns nobody.
func suecaGameOutcome(totals []int, winnerTeam int) protocol.GameOver {
	result := gameOutcome(totals)
	result.Winners = []int{}
	for seat := range totals {
		if winnerTeam >= 0 && teamForSeat(seat) == winnerTeam {
			result.Winners = append(result.Winners, seat)
		}
	}
	return result
}

func (s *Session) buildSuecaBotView(seat int) (map[string]any, error) {
	if s.sueca == nil {
		return nil, NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	view, err := sueca.BotView(s.sueca, seat, s.phase)
	if err != nil {
		return nil, NewError(protocol.ErrCodeIllegal, err.Error())
	}
	return view, nil
}

func (s *Session) buildSuecaBotLegal(seat int) (map[string]any, error) {
	if s.sueca == nil {
		return nil, NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	legal := map[string]any{"pass": false, "bid": []any{}, "play": []any{}}
	if s.phase != PhasePlaying || s.sueca.HandResult() != nil || s.sueca.Turn != seat {
		return legal, nil
	}
	cards, err := s.sueca.LegalMoves(seat)
	if err != nil {
		return legal, err
	}
	play := make([]any, 0, len(cards))
	for _, card := range cards {
		play = append(play, card.String())
	}
	legal["play"] = play
	return legal, nil
}
