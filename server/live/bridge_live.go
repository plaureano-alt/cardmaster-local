package live

import (
	"encoding/json"
	"time"

	"cardmaster-local/server/bridge"
	"cardmaster-local/server/protocol"
)

// BridgeBoardsPerMatch is the length of one bridge match in scored boards
// (docs/rules-bridge-v0.md §3: Chicago-style 4-deal cycle).  A passed-out
// board scores 0 and counts as one of the four boards, as on BBO.
const BridgeBoardsPerMatch = 4

// bridgeGame is the per-session bridge state.  Seat i of the room is the
// bridge.Player of the same number (N, E, S, W): seats 0+2 are North-South and
// seats 1+3 East-West, so partners sit opposite exactly as in sueca.
type bridgeGame struct {
	bridgeOnlineFields
	boardIndex int // 0-based index of the board being played (== scored boards)
	board      bridge.Board
	auction    *bridge.Auction
	round      *bridge.Round
	contract   bridge.Contract
	hasCon     bool
	scored     int // boards scored so far
	ns         int // running North-South total (East-West is its negation)
	last       *protocol.BridgeLast
	matchOver  bool
	claim      *bridgeClaim // pending claim or concession (#413); play is suspended
	// callExpl parallels the auction's calls (#414): the public meaning of
	// each call when its maker was a known bot, zero otherwise (gob cannot carry nil elements). It is fixed at
	// call time so a later seat takeover never relabels an earlier call.
	callExpl []protocol.BridgeCallExplanation
}

// bridgeScoresRow is the scoresheet row of one scored board.
type bridgeScoresRow struct {
	Hand            int      `json:"hand"`
	Board           int      `json:"board"`
	Dealer          int      `json:"dealer"`
	Vul             string   `json:"vul"`
	Contract        string   `json:"contract"`
	Declarer        int      `json:"declarer"`
	Tricks          int      `json:"tricks"`
	Made            bool     `json:"made"`
	NS              int      `json:"ns"`
	TotalNS         int      `json:"total_ns"`
	PassedOut       bool     `json:"passed_out"`
	IMPNS           *int     `json:"imp_ns,omitempty"`
	MPNSPct         *float64 `json:"mp_ns_pct,omitempty"`
	ComparisonCount *int     `json:"comparison_count,omitempty"`
	Provisional     *bool    `json:"provisional,omitempty"`
}

func (s *Session) beginBridgeAt(beneficiado int) error {
	s.mu.Lock()
	if s.phase != PhaseLobby || s.gameClosed {
		s.mu.Unlock()
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if beneficiado >= 0 && beneficiado < Seats {
		s.beneficiadoBase = beneficiado
	}
	if s.bridge == nil {
		s.bridge = &bridgeGame{}
	}
	if err := s.bridgeStartCheckLocked(); err != nil {
		s.mu.Unlock()
		return err
	}
	s.onMatchStartLocked()
	s.onTableModeMarkLocked()
	s.onMatchRecordStartLocked()
	s.mu.Unlock()
	if err := s.FillBots(); err != nil {
		return err
	}
	return s.startBridgeHand()
}

func (s *Session) playNextBridgeHand() error {
	s.mu.Lock()
	phase := s.phase
	s.mu.Unlock()
	if phase != PhaseHandEnd {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if err := s.FillBots(); err != nil {
		return err
	}
	return s.startBridgeHand()
}

func (s *Session) startBridgeHand() error {
	s.mu.Lock()
	if s.bridge == nil {
		s.bridge = &bridgeGame{}
	}
	before := s.hand
	bErr := s.dealBridgeLocked()
	dealt := s.hand > before
	s.mu.Unlock()
	if bErr != nil && !dealt {
		return bErr
	}
	// dealBridgeLocked ran under s.mu, so the roster publication that
	// SetHand queued goes out here, with no session lock held (#206).
	s.room.PublishPendingRoster()
	sErr := s.sendStates()
	if bErr != nil {
		return bErr
	}
	return sErr
}

// dealBridgeLocked deals the current board and opens its auction. Caller holds s.mu.
func (s *Session) dealBridgeLocked() error {
	g := s.bridge
	board, err := s.nextBridgeBoardLocked(g.boardIndex)
	if err != nil {
		return err
	}
	g.board = board
	g.board.Dealer = bridge.Player(s.nextBridgeDealerLocked(g.boardIndex))
	g.auction = bridge.NewAuction(g.board.Dealer)
	g.round = nil
	g.claim = nil
	g.hasCon = false
	g.contract = bridge.Contract{}
	s.hand++
	s.beneficiado = int(g.board.Dealer)
	cards := make([][]string, Seats)
	for seat, hand := range g.board.Hands {
		for _, card := range hand {
			cards[seat] = append(cards[seat], card.String())
		}
	}
	s.onPartnershipDealLocked(cards)
	s.recordBridgeDealLocked()
	s.phase = PhaseAuction
	s.anchor = "rule.bridge.auction"
	s.lastTrickAt = time.Time{}
	s.room.SetHand(s.hand, true)
	s.onExternalTurnLocked()
	return s.broadcast(protocol.THandStarted, protocol.HandStarted{
		Index: s.hand,
		Kind:  protocol.HandNormal,
	})
}

// bridgeTurnLocked is the seat that owes the next move.  During play it is the
// controller: declarer answers for dummy.  Caller holds s.mu.
func (s *Session) bridgeTurnLocked() (int, bool) {
	g := s.bridge
	if g == nil {
		return 0, false
	}
	switch s.phase {
	case PhaseAuction:
		if g.auction != nil && !g.auction.Closed() {
			return int(g.auction.Turn()), true
		}
	case PhasePlaying:
		if g.round != nil && !g.round.Finished() {
			if g.claim != nil {
				// Play is suspended (Law 68D). Only a vote held by a bot
				// (a rescued human seat) is a move the server must drive.
				for _, v := range g.claim.needVotes() {
					if s.actors[v] == actorBot {
						return v, true
					}
				}
				return 0, false
			}
			return int(g.round.Controller()), true
		}
	}
	return 0, false
}

func cardCodes(cards []bridge.Card) []string {
	out := make([]string, 0, len(cards))
	for _, c := range cards {
		out = append(out, c.String())
	}
	return out
}

// bridgeLegalLocked is the engine's legal-move set for seat, in the shared
// legal payload shape: calls ride "bid" (bids, "X", "XX"), "pass" and "play".
func (s *Session) bridgeLegalLocked(seat int) (bids []string, pass bool, play []string) {
	bids, play = []string{}, []string{}
	turn, ok := s.bridgeTurnLocked()
	if !ok || turn != seat || s.bridge.claim != nil {
		return
	}
	g := s.bridge
	if s.phase == PhaseAuction {
		for _, c := range g.auction.LegalCalls() {
			if c.Kind == bridge.CallPass {
				pass = true
				continue
			}
			bids = append(bids, c.String())
		}
		return
	}
	play = cardCodes(g.round.Legal())
	return
}

func (s *Session) bridgeLegalJSONLocked(seat int) json.RawMessage {
	if seat < 0 || seat >= Seats {
		return nil
	}
	bids, pass, play := s.bridgeLegalLocked(seat)
	out := struct {
		Bid  []string `json:"bid"`
		Pass bool     `json:"pass"`
		Play []string `json:"play"`
		// Claim controls (#413). Present only while a claim is possible or
		// pending, so every other legal payload stays byte-identical.
		CanClaim       *bool `json:"can_claim,omitempty"`
		ClaimRemaining int   `json:"claim_remaining,omitempty"`
		CanAnswer      *bool `json:"can_claim_answer,omitempty"`
		CanCancel      *bool `json:"can_claim_cancel,omitempty"`
	}{Bid: bids, Pass: pass, Play: play}
	if g := s.bridge; g != nil && s.phase == PhasePlaying && g.round != nil && !g.round.Finished() {
		yes := true
		if s.claimEligibleLocked(seat) {
			out.CanClaim, out.ClaimRemaining = &yes, g.round.Remaining()
		}
		if c := g.claim; c != nil {
			if _, voted := c.Votes[seat]; c.isVoter(seat) && !voted {
				out.CanAnswer = &yes
			}
			if c.Seat == seat {
				out.CanCancel = &yes
			}
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return json.RawMessage(`{"bid":[],"pass":false,"play":[]}`)
	}
	return raw
}

func bridgeContractInfo(c bridge.Contract) *protocol.BridgeContract {
	d := ""
	switch c.Doubled {
	case bridge.DoubledX:
		d = "X"
	case bridge.RedoubledXX:
		d = "XX"
	}
	return &protocol.BridgeContract{
		Level: c.Level, Suit: c.Suit.String(), Doubled: d,
		Declarer: int(c.Declarer), Dummy: int(c.Dummy),
		Text: bridge.BidCall(c.Level, c.Suit).String() + d,
	}
}

func bridgeTrickPlays(t bridge.Trick) []protocol.SeatCard {
	plays := make([]protocol.SeatCard, 0, len(t.Cards))
	for i, c := range t.Cards {
		plays = append(plays, protocol.SeatCard{Seat: (int(t.Leader) + i) % 4, Card: c.String()})
	}
	return plays
}

func (s *Session) bridgeStateForLocked(seat int) protocol.State {
	state := protocol.State{
		You:        seat,
		Phase:      s.phase,
		RuleAnchor: s.anchor,
		Names:      s.namesLocked(),
	}
	g := s.bridge
	if g == nil || g.auction == nil {
		return state
	}
	if expected, ok := s.bridgeTurnLocked(); ok && expected >= 0 && expected < Seats {
		state.ExpectedSeat = &expected
	}
	if s.hand >= 0 {
		h := s.hand
		state.HandIndex = &h
	}
	info := &protocol.BridgeInfo{
		Board:  g.board.Number,
		Dealer: int(g.board.Dealer),
		Vul:    g.board.Vul.String(),
		Calls:  []protocol.BridgeCall{},
		Tricks: []protocol.BridgeTrick{},
		Score: protocol.BridgeScore{
			NS: g.ns, EW: -g.ns, Boards: g.scored, BoardsTotal: g.boardsTotal(),
		},
		Last: g.last,
	}
	s.populateExtraTableInfoLocked(info)
	for i, c := range g.auction.Calls() {
		bc := protocol.BridgeCall{Seat: (int(g.board.Dealer) + i) % 4, Call: c.String()}
		if i < len(g.callExpl) && g.callExpl[i].MeaningKey != "" {
			e := g.callExpl[i]
			bc.Explanation = &e
		}
		info.Calls = append(info.Calls, bc)
	}
	if seat >= 0 && seat < Seats {
		info.Candidates = s.bridgeCandidatesLocked(seat)
	}
	if s.phase == PhaseAuction {
		var cur json.RawMessage
		calls := g.auction.Calls()
		for i := len(calls) - 1; i >= 0; i-- {
			if calls[i].Kind == bridge.CallBid {
				cur, _ = json.Marshal(calls[i].String())
				break
			}
		}
		state.Auction = &protocol.AuctionInfo{
			Beneficiado: int(g.board.Dealer), CurrentBid: cur,
			ActiveBidders: []int{int(g.auction.Turn())}, Phase: "bidding",
		}
	}
	if seat >= 0 && seat < Seats && (s.phase == PhaseAuction || s.phase == PhasePlaying) {
		hand := g.board.Hands[seat][:]
		if g.round != nil {
			hand = nil
			for _, c := range g.round.Hand(bridge.Player(seat)) {
				hand = append(hand, c)
			}
		}
		state.Hand = cardCodes(hand)
	}
	if g.hasCon {
		info.Contract = bridgeContractInfo(g.contract)
		state.Contract = info.Contract.Text
		state.Trump = g.contract.Suit.String()
	}
	if g.round != nil {
		if dr, ok := g.round.DummyReveal(); ok && s.phase == PhasePlaying {
			info.Dummy = &protocol.BridgeDummy{Seat: int(dr.Dummy), Hand: cardCodes(dr.Hand)}
		}
		tricks := g.round.CompletedTricks()
		tricksWon := map[int]int{}
		for _, t := range tricks {
			info.Tricks = append(info.Tricks, protocol.BridgeTrick{
				Lead: int(t.Leader), Plays: bridgeTrickPlays(t), Winner: int(t.Winner),
			})
			tricksWon[int(t.Winner)]++
		}
		state.TricksWon = tricksWon
		if s.phase == PhasePlaying {
			tn := len(tricks) + 1
			if tn > 13 {
				tn = 13
			}
			state.TrickNumber = &tn
			if cur := g.round.CurrentTrick(); len(cur.Cards) > 0 {
				state.Trick = &protocol.TrickInfo{Lead: int(cur.Leader), Plays: bridgeTrickPlays(cur), Winner: -1}
			}
		}
	}
	if s.phase == PhasePlaying {
		info.Claim = s.bridgeClaimInfoLocked(seat)
	}
	state.Bridge = info
	state.Legal = s.bridgeLegalJSONLocked(seat)
	return state
}

// applyBridgeLocked validates and applies one move.  Caller holds s.mu.
func (s *Session) applyBridgeLocked(seat int, m move) error {
	g := s.bridge
	if g == nil {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	switch s.phase {
	case PhaseAuction:
		if m.Play != "" {
			return NewError(protocol.ErrCodeIllegal, WhyBadMove)
		}
		return s.applyBridgeCallLocked(seat, m)
	case PhasePlaying:
		if m.Play == "" || m.Bid != "" || m.Pass {
			return NewError(protocol.ErrCodeIllegal, WhyBadMove)
		}
		return s.applyBridgePlayLocked(seat, m.Play)
	}
	return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
}

func (s *Session) applyBridgeCallLocked(seat int, m move) error {
	g := s.bridge
	if (m.Bid != "") == m.Pass {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	call := bridge.PassCall
	if m.Bid != "" {
		var err error
		if call, err = bridge.ParseCall(m.Bid); err != nil {
			return NewError(protocol.ErrCodeIllegal, WhyIllegalBid)
		}
	}
	if int(g.auction.Turn()) != seat {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	expl := s.bridgeExplainLocked(seat, call)
	if err := g.auction.Make(call); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalBid)
	}
	g.recordCall(expl)
	recordedBid := ""
	if call.Kind != bridge.CallPass {
		recordedBid = call.String()
	}
	s.auctionActionLocked(seat, recordedBid, call.Kind == bridge.CallPass)
	var err error
	if call.Kind == bridge.CallPass {
		err = s.broadcast(protocol.TBidPassed, protocol.BidPassed{Seat: seat})
	} else {
		err = s.broadcast(protocol.TBidPlaced, protocol.BidPlaced{Seat: seat, Bid: call.String()})
	}
	if err != nil {
		return err
	}
	if !g.auction.Closed() {
		return nil
	}
	con, ok := g.auction.Contract()
	if !ok {
		// Passed out (BBO / Law 77): the board scores 0 and play moves on.
		if err := s.broadcast(protocol.TAuctionClosed, protocol.AuctionClosed{}); err != nil {
			return err
		}
		return s.endBridgePassOutLocked()
	}
	g.contract, g.hasCon = con, true
	g.round = bridge.NewRound(g.board, con)
	s.phase = PhasePlaying
	s.anchor = "rule.bridge.play"
	owner := int(con.Declarer)
	buyer := int(con.Dummy)
	bid, _ := json.Marshal(bridgeContractInfo(con).Text)
	return s.broadcast(protocol.TAuctionClosed, protocol.AuctionClosed{
		Owner: &owner, Buyer: &buyer, Bid: bid,
	})
}

func (s *Session) applyBridgePlayLocked(seat int, token string) error {
	g := s.bridge
	if g.round == nil || g.round.Finished() {
		return NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	if g.claim != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalPlay) // play is suspended
	}
	if int(g.round.Controller()) != seat {
		return NewError(protocol.ErrCodeNotYourTurn, WhyNotYourTurn)
	}
	card, err := bridge.ParseCard(token)
	if err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyBadMove)
	}
	before := len(g.round.CompletedTricks())
	player := int(g.round.Turn())
	if err := g.round.Play(card); err != nil {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalPlay)
	}
	if err := s.broadcast(protocol.TTrickPlayed, protocol.TrickPlayed{Seat: player, Card: card.String()}); err != nil {
		return err
	}
	tricks := g.round.CompletedTricks()
	if len(tricks) == before {
		return nil
	}
	trick := tricks[len(tricks)-1]
	winning := trick.Cards[(int(trick.Winner)-int(trick.Leader)+4)%4].String()
	s.lastTrickAt = time.Now()
	if err := s.broadcast(protocol.TTrickWon, protocol.TrickWon{Seat: int(trick.Winner), Card: &winning}); err != nil {
		return err
	}
	if g.round.Finished() {
		return s.endBridgeHandLocked()
	}
	return nil
}

func (s *Session) endBridgeHandLocked() error {
	g := s.bridge
	res, ok := g.round.Result()
	if !ok {
		return NewError(protocol.ErrCodeIllegal, WhyIllegalPlay)
	}
	s.onBridgeHandDoneLocked(res.NS)
	row := bridgeScoresRow{
		Hand: s.hand, Board: g.board.Number, Dealer: int(g.board.Dealer),
		Vul: g.board.Vul.String(), Contract: bridgeContractInfo(g.contract).Text,
		Declarer: int(g.contract.Declarer), Tricks: res.Tricks, Made: res.Made,
		NS: res.NS, TotalNS: g.ns + res.NS,
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	return s.finishBridgeBoardLocked(raw)
}

// endBridgePassOutLocked closes a passed-out board: recorded in the corpus,
// scored 0 NS, and the match advances to the next board (or ends on board 4).
// Caller holds s.mu.
func (s *Session) endBridgePassOutLocked() error {
	g := s.bridge
	s.recordBridgePassOutLocked()
	row := bridgeScoresRow{
		Hand: s.hand, Board: g.board.Number, Dealer: int(g.board.Dealer),
		Vul: g.board.Vul.String(), Declarer: -1, NS: 0, TotalNS: g.ns, PassedOut: true,
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	return s.finishBridgeBoardLocked(raw)
}

// finishBridgeBoardLocked delegates persistence and advancement to the active mode.
func (s *Session) finishBridgeBoardLocked(raw []byte) error {
	return s.finishBridgeBoardOnlineLocked(raw)
}

// finishBridgeBoardCommittedLocked advances only after the durable acknowledgement.
func (s *Session) finishBridgeBoardCommittedLocked(raw []byte) error {
	var row bridgeScoresRow
	if err := json.Unmarshal(raw, &row); err != nil {
		return err
	}
	g := s.bridge
	g.ns = row.TotalNS
	g.scored++
	g.boardIndex++
	g.last = &protocol.BridgeLast{NS: row.NS, Tricks: row.Tricks, Made: row.Made, PassedOut: row.PassedOut,
		IMPNS: row.IMPNS, MPNSPct: row.MPNSPct, ComparisonCount: row.ComparisonCount, Provisional: row.Provisional}
	g.matchOver = g.scored >= g.boardsTotal()
	for seat := 0; seat < Seats; seat++ {
		if seat%2 == 0 {
			s.totalBySeat[seat] = g.ns
		} else {
			s.totalBySeat[seat] = -g.ns
		}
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
	return s.bridgeGameFlowLocked()
}

func (s *Session) bridgeGameFlowLocked() error {
	g := s.bridge
	totals := append([]int(nil), s.totalBySeat...)
	nextBeneficiado := -1
	if !g.matchOver {
		nextBeneficiado = s.nextBridgeDealerLocked(g.boardIndex)
	}
	over := protocol.HandOver{HandNo: s.hand + 1, Scores: totals, NextBeneficiado: nextBeneficiado}
	s.lastHandOver = &over
	if err := s.broadcast(protocol.THandOver, over); err != nil {
		return err
	}
	if !g.matchOver {
		return nil
	}
	s.phase = PhaseMatchEnd
	s.onHandScoreLocked(totals)
	s.onMatchEndLocked(totals)
	s.gameEnded = true
	s.rematchAsked = s.humanSeatsLocked()
	s.rematchAccept = map[int]bool{}
	for _, seat := range s.botSeatsLocked() {
		s.rematchAccept[seat] = true
	}
	result := gameOutcome(totals)
	s.lastGameOver = &result
	if err := s.broadcast(protocol.TGameOver, result); err != nil {
		return err
	}
	if s.isSpecialTableLocked() {
		return nil // a set assignment can never be replayed as a rematch
	}
	return s.broadcast(protocol.TRematchPrompt, protocol.RematchPrompt{Seats: s.rematchAsked})
}

func bridgeBotPhase(phase string) string {
	if phase == PhasePlaying {
		return "play"
	}
	return "auction"
}

func bridgeBotVul(v bridge.Vul) map[string]any {
	return map[string]any{
		"code": v.String(),
		"ns":   v.Vulnerable(bridge.North),
		"ew":   v.Vulnerable(bridge.East),
	}
}

func bridgeBotSeed(board, seat int, phase string, calls, tricks, tableCards int) int64 {
	phaseBit := int64(0)
	if phase == "play" {
		phaseBit = 1
	}
	// The bot must make identical choices for identical public states; this
	// seed is a pure function of that state (board/seat/phase/history size).
	return int64(board)*1_000_000 + int64(seat)*10_000 + phaseBit*1_000 +
		int64(calls)*10 + int64(tricks)*4 + int64(tableCards)
}

// buildBridgeBotView is the public bridge view handed to a bot. It includes
// enough public state to drive external adapters while never revealing hidden
// hands before the rules expose them. The trick in progress is included in
// `current` because those cards are already played: a defender who cannot see
// the lead cannot play from the history. `scores` carries the running totals
// the pair needs to judge game and slam, and `tricks_left` the tricks still in
// play.
func (s *Session) buildBridgeBotView(seat int) (map[string]any, error) {
	if s.bridge == nil || s.bridge.auction == nil {
		return nil, NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	g := s.bridge
	phase := bridgeBotPhase(s.phase)
	handCards := g.board.Hands[seat][:]
	if g.round != nil {
		handCards = g.round.Hand(bridge.Player(seat))
	}
	hand := make([]any, 0, len(handCards))
	for _, c := range handCards {
		hand = append(hand, c.String())
	}
	calls := g.auction.Calls()
	callTokens := make([]any, 0, len(calls))
	for _, c := range calls {
		callTokens = append(callTokens, c.String())
	}
	contract := any(nil)
	declarer, dummy := -1, -1
	doubled, redoubled := false, false
	trump := any(nil)
	if g.hasCon {
		contract = bridge.BidCall(g.contract.Level, g.contract.Suit).String()
		doubled = g.contract.Doubled == bridge.DoubledX || g.contract.Doubled == bridge.RedoubledXX
		redoubled = g.contract.Doubled == bridge.RedoubledXX
		declarer = int(g.contract.Declarer)
		dummy = int(g.contract.Dummy)
		trump = g.contract.Suit.String()
	}
	leader, turn := int(g.auction.Turn()), int(g.auction.Turn())
	completed := make([]bridge.Trick, 0)
	tableCards := 0
	table := []any{}
	current := any(nil)
	dummyHand := any(nil)
	playsOf := func(leader int, cards []bridge.Card) []any {
		plays := make([]any, 0, len(cards))
		for i, c := range cards {
			plays = append(plays, map[string]any{
				"seat": (leader + i) % 4,
				"card": c.String(),
			})
		}
		return plays
	}
	if g.round != nil {
		cur := g.round.CurrentTrick()
		leader = int(cur.Leader)
		turn = int(g.round.Turn())
		tableCards = len(cur.Cards)
		completed = g.round.CompletedTricks()
		table = make([]any, 0, len(completed))
		for _, t := range completed {
			table = append(table, map[string]any{
				"leader": int(t.Leader),
				"cards":  playsOf(int(t.Leader), t.Cards),
			})
		}
		// The cards already played in the trick in progress are public: a bot
		// that cannot see the lead it must answer cannot play from the history.
		current = map[string]any{
			"leader": int(cur.Leader),
			"cards":  playsOf(int(cur.Leader), cur.Cards),
		}
		if dr, ok := g.round.DummyReveal(); ok {
			exposed := make([]any, 0, len(dr.Hand))
			for _, c := range dr.Hand {
				exposed = append(exposed, c.String())
			}
			dummyHand = exposed
		}
	}
	// Match scoreboard context.
	// A pair bidding a game or a slam needs to know what the match total
	// still asks for, so the bot is given the same scoreboard the
	// players see: running totals per side, and this seat's side.
	nsTotal, ewTotal, youTotal := 0, 0, 0
	if len(s.totalBySeat) == 4 {
		nsTotal = s.totalBySeat[int(bridge.North)]
		ewTotal = s.totalBySeat[int(bridge.East)]
		if seat == int(bridge.North) || seat == int(bridge.South) {
			youTotal = nsTotal
		} else {
			youTotal = ewTotal
		}
	}
	legal := make([]any, 0, 16)
	bids, pass, plays := s.bridgeLegalLocked(seat)
	if pass {
		legal = append(legal, "P")
	}
	for _, c := range bids {
		legal = append(legal, c)
	}
	for _, c := range plays {
		legal = append(legal, c)
	}
	return map[string]any{
		"you":         seat,
		"phase":       phase,
		"hand":        hand,
		"board":       g.board.Number,
		"dealer":      int(g.board.Dealer),
		"vul":         bridgeBotVul(g.board.Vul),
		"calls":       callTokens,
		"contract":    contract,
		"doubled":     doubled,
		"redoubled":   redoubled,
		"declarer":    declarer,
		"dummy":       dummy,
		"dummy_hand":  dummyHand,
		"leader":      leader,
		"turn":        turn,
		"table":       table,
		"current":     current,
		"trump":       trump,
		"tricks_left": 13 - len(completed),
		"scores":      map[string]any{"ns": nsTotal, "ew": ewTotal, "you": youTotal},
		"legal":       legal,
		"seed":        bridgeBotSeed(g.board.Number, seat, phase, len(calls), len(completed), tableCards),
	}, nil
}

func (s *Session) buildBridgeBotLegal(seat int) (map[string]any, error) {
	if s.bridge == nil {
		return nil, NewError(protocol.ErrCodeIllegal, WhyWrongPhase)
	}
	bids, pass, play := s.bridgeLegalLocked(seat)
	toAny := func(in []string) []any {
		out := make([]any, 0, len(in))
		for _, v := range in {
			out = append(out, v)
		}
		return out
	}
	return map[string]any{"pass": pass, "bid": toAny(bids), "play": toAny(play)}, nil
}
