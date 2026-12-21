// Message shapes of protocol v0 (docs/protocol-v0.md §3 client→server and §4
// server→client).  Every struct embeds Envelope and declares Type(), so it both
// decodes from and encodes to the flat envelope.  Field names and json tags are
// the frozen wire keys — renaming one is a design amendment.
package protocol

import "encoding/json"

// Client → server message names (§3).
const (
	TCreate = "create"
	TJoin   = "join"
	TResume = "resume"
	TLeave  = "leave"
	// TObserve is the read-only seat of protocol v0.1: a socket that holds no
	// seat watches a room's broadcasts (see cmd/cardmasterd/ws.go handleObserve).
	TObserve          = "observe"
	TAction           = "action"
	TPresentationDone = "presentation_done"
	TReqScoresheet    = "req_scoresheet"
	// TRematchAnswer is the v0.1 answer to the game-end rematch poll (Law D).
	TRematchAnswer = "rematch_answer"
)

// Server → client message names (§4).
const (
	TRoom              = "room"
	TSeatAssigned      = "seat_assigned"
	TSeatState         = "seat_state"
	TSeatRescued       = "seat_rescued"
	TState             = "state"
	THandStarted       = "hand_started"
	TAuctionState      = "auction_state"
	TBidPlaced         = "bid_placed"
	TBidPassed         = "bid_passed"
	TAuctionCurto      = "auction_curto"
	TAuctionUltimatum  = "auction_ultimatum"
	TAuctionClosed     = "auction_closed"
	TTrumpChosen       = "trump_chosen"
	TTrickPlayed       = "trick_played"
	TTrickWon          = "trick_won"
	TBoardRevealed     = "board_revealed"
	THandHistoryAppend = "hand_history_append"
	TScoresheet        = "scoresheet"
	THandEnded         = "hand_ended"
	// The three v0.1 game-end messages (PLAN.md "Law D"), additive per
	// protocol decision D1: a v0 client simply ignores them.
	THandOver      = "hand_over"
	TGameOver      = "game_over"
	TRematchPrompt = "rematch_prompt"
	TError         = "error"
	// The two additive Bridge claim events (#413, Protocol D1): a v0 client
	// ignores them.  Neither carries any hand.
	TClaimProposed = "claim_proposed"
	TClaimResolved = "claim_resolved"
)

// Error codes (§5).  "why" values are locale-neutral codes, not constants.
const (
	ErrCodeVersion        = "version"
	ErrCodeUnknownType    = "unknown_type"
	ErrCodeRoomFull       = "room_full"
	ErrCodeNoRoom         = "no_room"
	ErrCodeBadCode        = "bad_code"
	ErrCodeSeatTaken      = "seat_taken"
	ErrCodeNotYourTurn    = "not_your_turn"
	ErrCodeIllegal        = "illegal"
	ErrCodeAlreadyInRoom  = "already_in_room"
	ErrCodeNotHost        = "not_host"
	ErrCodePhaseLobby     = "phase_lobby"
	ErrCodePhasePlaying   = "phase_playing"
	ErrCodeSeatIsBot      = "seat_is_bot"
	ErrCodeSeatNotEmpty   = "seat_not_empty"
	ErrCodeSeatsNotFilled = "seats_not_filled"
	ErrCodeRoomStarted    = "room_started"
	ErrCodeBadName        = "bad_name"
)

// Enumerated wire values (§2, §4, §6).
const (
	GameKing   = "king"
	GameSueca  = "sueca"
	GameBridge = "bridge"

	PhaseLobby       = "lobby"
	PhaseAuction     = "auction"
	PhasePlaying     = "playing"
	PhaseTrumpChoice = "trump_choice" // Sueca only, before the deal.
	PhaseHandEnd     = "hand_end"
	PhaseMatchEnd    = "match_end"

	ConnHuman        = "human"
	ConnDisconnected = "disconnected"
	ConnBot          = "bot"
	ConnGone         = "gone"

	SeatConnected    = "connected"
	SeatDisconnected = "disconnected"
	SeatBot          = "bot"
	SeatGone         = "gone"

	RescueTimeout = "timeout"
	RescueLeft    = "left"

	HandNormal    = "normal"
	HandFestaUp   = "festa_up"
	HandFestaDown = "festa_down"
	HandNulos     = "nulos"
)

// HandsPerGame is the length of one game (PLAN.md "Law D": a game = 10 hands).
// It is a platform ruling, not a King rule: the rules layer has no game-end
// notion, the live layer counts hands.
const HandsPerGame = 10

// clientToServer and serverToClient keep the §3/§4 ordering of MessageTypes.
var (
	clientToServer = append([]string{
		TCreate, TJoin, TResume, TLeave, TObserve, TAction, TPresentationDone, TReqScoresheet, TRematchAnswer, TEmote,
		TRoomCreate, TRoomStart, TRoomList, TReqLeaderboard, TRoomRename, TSetNick, TRoomVisibility, TSeatMode,
	}, onlineClientMessageTypes()...)
	serverToClient = append([]string{
		TRoom, TSeatAssigned, TSeatState, TSeatRescued, TState, THandStarted,
		TAuctionState, TBidPlaced, TBidPassed, TAuctionClosed, TTrumpChosen, TTrickPlayed,
		TTrickWon, TBoardRevealed, THandHistoryAppend, TScoresheet, THandEnded,
		THandOver, TGameOver, TRematchPrompt, TError, TClaimProposed, TClaimResolved, TEmote, TRooms, TLeaderboard,
	}, onlineServerMessageTypes()...)
	errorCodes = []string{
		ErrCodeVersion, ErrCodeUnknownType, ErrCodeRoomFull, ErrCodeNoRoom,
		ErrCodeBadCode, ErrCodeSeatTaken, ErrCodeNotYourTurn, ErrCodeIllegal,
		ErrCodeAlreadyInRoom, ErrCodeNotHost, ErrCodePhaseLobby, ErrCodePhasePlaying,
		ErrCodeSeatIsBot, ErrCodeSeatNotEmpty, ErrCodeSeatsNotFilled, ErrCodeRoomStarted, ErrCodeBadName,
	}
)

// Create mints a room; the creator takes seat 0.  game is "king" in v0.
type Create struct {
	Envelope
	Game string `json:"game"`
	// Nick is the OPTIONAL v0.2 display name of the creating seat (§3,
	// design/shell-v0.md D4 amended 2026-11-16).  omitempty keeps a v0 create
	// byte-identical, which is what makes the field additive: a v0 peer neither
	// sends it nor parses it.  The server sanitizes it (trim, control chars,
	// whitespace runs, 24 runes) before storing it on the seat.
	Nick      string `json:"nick,omitempty"`
	Anonymous bool   `json:"anonymous,omitempty"`
}

// Type names the message for Encode.
func (Create) Type() string { return TCreate }

// Join takes a free seat of an existing room; code is "WORD-DD".
type Join struct {
	Envelope
	Code string `json:"code"`
	// Nick is the OPTIONAL v0.2 display name for the seat being taken (§3):
	// same rules as Create.Nick — sanitized server-side, sanitized-empty means
	// absent, repeated names allowed, never a server-invented string (i18n I1).
	Nick      string `json:"nick,omitempty"`
	Anonymous bool   `json:"anonymous,omitempty"`
}

// Type names the message for Encode.
func (Join) Type() string { return TJoin }

// Resume reattaches a seat with its 32-hex-char token (before bot rescue).
type Resume struct {
	Envelope
	Code  string `json:"code"`
	Token string `json:"token"`
}

// Type names the message for Encode.
func (Resume) Type() string { return TResume }

// Leave releases the seat (immediate rescue if a hand is in play).
type Leave struct {
	Envelope
}

// Type names the message for Encode.
func (Leave) Type() string { return TLeave }

// Observe binds a socket to a room as a pure watcher: it takes no seat, is
// never in the roster, and receives the room's broadcasts.
type Observe struct {
	Envelope
	Code string `json:"code"`
}

// Type names the message for Encode.
func (Observe) Type() string { return TObserve }

// Action carries one game-opaque move, validated by the plugin (§6).
type Action struct {
	Envelope
	Move json.RawMessage `json:"move"`
}

// Type names the message for Encode.
func (Action) Type() string { return TAction }

// ReqScoresheet asks the server to push a scoresheet now (K1 open button).
type ReqScoresheet struct {
	Envelope
}

// Type names the message for Encode.
func (ReqScoresheet) Type() string { return TReqScoresheet }

// SeatInfo is one seat entry of a room roster. conn is human|disconnected|bot|gone.
type SeatInfo struct {
	I          int      `json:"i"`
	Conn       string   `json:"conn"`
	BotSlot    bool     `json:"bot_slot,omitempty"`
	APIBot     bool     `json:"api_bot,omitempty"`
	Registered bool     `json:"registered,omitempty"`
	Rating     *float64 `json:"rating,omitempty"`
	Anonymous  bool     `json:"anonymous,omitempty"`
	Difficulty string   `json:"difficulty,omitempty"`
	// Level is the bot's difficulty rung within its game's live bot ladder:
	// 1 = weakest ("Tolo") … 4 = fourth-strongest. It is computed server-side
	// from ratings, so clients translate the rung word but never rank bots.
	Level int `json:"level,omitempty"`
}

// Room is the room roster handed to every member after create/join.
type Room struct {
	Envelope
	Code    string     `json:"code"`
	Game    string     `json:"game"`
	Stage   string     `json:"stage,omitempty"` // Locale-neutral development stage; absent if unknown.
	Seats   []SeatInfo `json:"seats"`
	Host    *int       `json:"host,omitempty"`
	Name    string     `json:"name,omitempty"`
	Private bool       `json:"private,omitempty"`
	// Names is the OPTIONAL v0.2 display-name map (§4): decimal seat index →
	// name, e.g. {"2":"Sardinha"}.  Only seats that HAVE a nick appear, so a
	// seat missing from the map is a seat the client names itself (persona
	// prefill, D4) — the server never sends a display string (i18n I1).
	// Repeated names are allowed and kept as-is.  omitempty means a
	// nameless table encodes exactly the v0 room payload.
	Names map[string]string `json:"names,omitempty"`
}

// Type names the message for Encode.
func (Room) Type() string { return TRoom }

// SeatAssigned answers a join with the seat index and its seat token.
type SeatAssigned struct {
	Envelope
	Seat  int    `json:"seat"`
	Token string `json:"token"`
	Nick  string `json:"nick,omitempty"` // accepted name on a waiting-room identity transition
	// BotHands discloses timeout-driven hands on resume (zero-based), not ranking policy.
	BotHands []int `json:"bot_hands,omitempty"`
	// Attribution is private to the seat holder, not part of the public roster.
	Anonymous *bool  `json:"anonymous,omitempty"`
	AccountID string `json:"account_id,omitempty"`
}

// Type names the message for Encode.
func (SeatAssigned) Type() string { return TSeatAssigned }

// SeatState is a connection-state change of one seat.
type SeatState struct {
	Envelope
	Seat  int    `json:"seat"`
	State string `json:"state"`
}

// Type names the message for Encode.
func (SeatState) Type() string { return TSeatState }

// SeatRescued announces that a seat was taken over by a bot (timeout|left).
type SeatRescued struct {
	Envelope
	Seat   int    `json:"seat"`
	Reason string `json:"reason"`
}

// Type names the message for Encode.
func (SeatRescued) Type() string { return TSeatRescued }

// AuctionSpeech is one public voice in the King auction.
type AuctionSpeech struct {
	Seat      int    `json:"seat"`
	Bid       string `json:"bid,omitempty"`
	Passed    bool   `json:"passed,omitempty"`
	Curto     bool   `json:"curto,omitempty"`
	Ultimatum bool   `json:"ultimatum,omitempty"`
}

// AuctionInfo is the "auction" block of a King state snapshot.  current_bid is
// game-opaque (a ladder code such as "3+", or null before the first bid).
type AuctionInfo struct {
	// Wire/persistence key `dono` is frozen for compatibility; pt-PT name: beneficiado.
	Beneficiado         int             `json:"dono"`
	CurrentBid          json.RawMessage `json:"current_bid"`
	CurrentBidder       *int            `json:"current_bidder,omitempty"`
	History             []AuctionSpeech `json:"history,omitempty"`
	ActiveBidders       []int           `json:"active_bidders"`
	Phase               string          `json:"phase"`
	EightOrNulosPending bool            `json:"eight_or_nulos_pending"`
}

// SeatCard is one card played by one seat.
type SeatCard struct {
	Seat int    `json:"seat"`
	Card string `json:"card"`
}

// TrickInfo is the "trick" block of a King state snapshot.
type TrickInfo struct {
	Lead   int        `json:"lead"`
	Plays  []SeatCard `json:"plays"`
	Winner int        `json:"winner"`
}

// LastTrick is the public "last_trick" block of a Sueca snapshot: the four
// played cards in play order, who led, who won and the card points it carried.
type LastTrick struct {
	Lead   int        `json:"lead"`
	Plays  []SeatCard `json:"plays"`
	Winner int        `json:"winner"`
	Points int        `json:"points"`
}

// SeatScores carries plugin-scored points for the current hand and game so far.
type SeatScores struct {
	Hand  int `json:"hand"`
	Total int `json:"total"`
}

// PresentationDone confirms the fade-out of a King bot turn by its revision.
type PresentationDone struct {
	Envelope
	Turn uint64 `json:"turn"`
}

func (PresentationDone) Type() string { return TPresentationDone }

// State is the authority snapshot, per-seat private (§4).  legal is the list of
// codes legal right now, game-opaque to this package.
type State struct {
	Envelope
	You       int                `json:"you"`
	Phase     string             `json:"phase"`
	Hand      []string           `json:"hand,omitempty"`
	Legal     json.RawMessage    `json:"legal,omitempty"`
	Auction   *AuctionInfo       `json:"auction,omitempty"`
	Trick     *TrickInfo         `json:"trick,omitempty"`
	Scores    map[int]SeatScores `json:"scores,omitempty"`
	TricksWon map[int]int        `json:"tricks_won,omitempty"`
	// PlayedPenalties is King-only public history for the three card-target
	// negative rounds, during play. Never includes an unplayed hand card.
	PlayedPenalties []string `json:"played_penalties,omitempty"`
	// CardPoints is the OPTIONAL Sueca-only live tally (#274): card points won
	// so far this hand by team [seats 0·2, seats 1·3]. Public, derived from
	// finished tricks; absent for other games.
	CardPoints *[2]int `json:"card_points,omitempty"`
	// RisksTotal is the OPTIONAL Sueca-only cumulative match risks by team
	// [seats 0·2, seats 1·3] (#215/#196). Public, authoritative; absent for
	// other games.
	RisksTotal *[2]int `json:"risks_total,omitempty"`
	// LastTrick is the OPTIONAL Sueca-only last completed trick of the hand in
	// play (#215/#232): public played cards only, never a hidden hand.
	LastTrick  *LastTrick `json:"last_trick,omitempty"`
	RuleAnchor string     `json:"rule_anchor,omitempty"`
	// Contract and Trump are the v0.2 view of the hand being played: they
	// ride the snapshot once the table has a contract, so a fixed-contract
	// hand (the six negative rounds, dealt without an auction) is legible
	// to a seat without any auction event, and a `resume` re-learns both.
	Contract string `json:"contract,omitempty"`
	Trump    string `json:"trump,omitempty"`
	// BeneficiadoChoice is the public final King auction decision, also on resume.
	BeneficiadoChoice string `json:"beneficiado_choice,omitempty"`
	// Dealer is Sueca-only and present only while the dealer chooses the deal.
	Dealer *int `json:"dealer,omitempty"`
	// TrumpCard is the OPTIONAL v0.2 Sueca-only turned card: the whole card the
	// dealer turned, which Suecaria leaves face up on the table until somebody
	// plays it (Gitea #149).  It rides the snapshot while the card is still
	// there and disappears once it has been played; the suit in trump stays.
	TrumpCard       string `json:"trump_card,omitempty"`
	DeclarationSeat *int   `json:"declaration_seat,omitempty"`
	// ExpectedSeat is the OPTIONAL public seat (0-3) the table waits on next:
	// the card to play, the bid/pass to speak or the declaration to make.
	// Absent when nobody is expected (between hands, settled); never a hint
	// about the hand, so it is identical for every seat and observer (#286).
	ExpectedSeat *int `json:"expected_seat,omitempty"`
	// King turn identifier and whether that actor is bot-driven.
	TurnRevision uint64 `json:"turn_revision,omitempty"`
	TurnBot      bool   `json:"turn_bot,omitempty"`
	FirstLeader  *int   `json:"first_leader,omitempty"`
	// HandIndex is the OPTIONAL v0.2 0-based index of the hand inside the
	// game: it rides every snapshot from the first deal on, so the client
	// numbers the round line after a `resume` without replaying hand_started.
	HandIndex *int `json:"hand_index,omitempty"`
	// TrickNumber is the OPTIONAL v0.2 1-based number of the trick in play:
	// it rides every playing-phase snapshot (len(finished tricks)+1), so the
	// client numbers the trick line from the snapshot alone. The origin
	// pushes a fresh snapshot for every move anyway, and a seat's event
	// fold resets on every snapshot — a counter rebuilt from deltas alone
	// would freeze at 1.
	TrickNumber *int `json:"trick_number,omitempty"`
	// Names is the OPTIONAL v0.2 display-name map, identical in shape to
	// Room.Names (§4) and identical for every seat and every observer: the map
	// is public table state, the hands are not.  It rides the snapshot so a
	// client that reconnects with `resume` re-meets the names immediately.
	Names map[string]string `json:"names,omitempty"`
	// Bridge is the OPTIONAL bridge-only public block (auction history,
	// contract, revealed dummy, played tricks, score); absent for other games.
	Bridge *BridgeInfo `json:"bridge,omitempty"`
}

// BridgeCall is one call of the auction history; call is "P", "X", "XX" or a
// bid such as "3NT".
type BridgeCall struct {
	Seat int    `json:"seat"`
	Call string `json:"call"`
	// Explanation is the OPTIONAL public partnership meaning (#414). It is
	// present only when the caller is a known internal bot whose system is
	// "bbo-2over1-sayc" and the call has a mapped meaning; a human call or an
	// unknown system omits it (honest no-data, never a guessed meaning).
	Explanation *BridgeCallExplanation `json:"explanation,omitempty"`
}

// BridgeCallExplanation is the public meaning of one call under a named
// partnership system. meaning_key is a stable key for client localization;
// it is derived from the public auction only, never from a hand.
type BridgeCallExplanation struct {
	System     string   `json:"system"`
	Convention string   `json:"convention"`
	MeaningKey string   `json:"meaning_key"`
	Tags       []string `json:"tags"`
}

// BridgeContract is the settled contract; doubled is "", "X" or "XX".
type BridgeContract struct {
	Level    int    `json:"level"`
	Suit     string `json:"suit"`
	Doubled  string `json:"doubled"`
	Declarer int    `json:"declarer"`
	Dummy    int    `json:"dummy"`
	Text     string `json:"text"`
}

// BridgeDummy is the exposed dummy hand (visible to every seat once the
// opening lead is down).
type BridgeDummy struct {
	Seat int      `json:"seat"`
	Hand []string `json:"hand"`
}

// BridgeTrick is one completed trick.
type BridgeTrick struct {
	Lead   int        `json:"lead"`
	Plays  []SeatCard `json:"plays"`
	Winner int        `json:"winner"`
}

// BridgeScore is the running match score: ns is the North-South total (East-
// West is its negation), boards the number of scored boards of boards_total.
type BridgeScore struct {
	NS          int `json:"ns"`
	EW          int `json:"ew"`
	Boards      int `json:"boards"`
	BoardsTotal int `json:"boards_total"`
}

// BridgeLast is the result of the board just finished (hand_end/match_end).
type BridgeLast struct {
	NS              int      `json:"ns"`
	Tricks          int      `json:"tricks"`
	Made            bool     `json:"made"`
	PassedOut       bool     `json:"passed_out"`
	IMPNS           *int     `json:"imp_ns,omitempty"`
	MPNSPct         *float64 `json:"mp_ns_pct,omitempty"`
	ComparisonCount *int     `json:"comparison_count,omitempty"`
	Provisional     *bool    `json:"provisional,omitempty"`
}

// BridgeClaim is a pending Bridge claim. Tricks counts further tricks for the
// claimer's side (0 is a concession). Hand is the claimer's remaining cards
// and rides ONLY to the opposing seats that must decide, never to the claimer,
// the claimer's partner or an observer.
type BridgeClaim struct {
	Seat      int            `json:"seat"`
	Side      string         `json:"side"` // "ns" or "ew"
	Tricks    int            `json:"tricks"`
	Remaining int            `json:"remaining"`
	TotalDecl int            `json:"total_decl"` // declaring side's final tricks if accepted
	Hand      []string       `json:"hand,omitempty"`
	Votes     map[int]string `json:"votes,omitempty"`
	NeedVotes []int          `json:"need_votes,omitempty"`
}

// ClaimProposed announces a claim; public, carries no hand.
type ClaimProposed struct {
	Envelope
	Seat      int    `json:"seat"`
	Side      string `json:"side"`
	Tricks    int    `json:"tricks"`
	Remaining int    `json:"remaining"`
	TotalDecl int    `json:"total_decl"`
}

// Type names the message for Encode.
func (ClaimProposed) Type() string { return TClaimProposed }

// ClaimResolved closes a claim: accepted ends the board, otherwise (rejected or
// withdrawn) play resumes. Reason is "", "not_guaranteed", "rejected" or
// "cancelled".
type ClaimResolved struct {
	Envelope
	Accepted bool   `json:"accepted"`
	Seat     int    `json:"seat"`
	Tricks   int    `json:"tricks"`
	Reason   string `json:"reason,omitempty"`
}

// Type names the message for Encode.
func (ClaimResolved) Type() string { return TClaimResolved }

// Type names the message for Encode.
func (State) Type() string { return TState }

// HandStarted opens a hand: index, contract kind and the game-opaque target.
type HandStarted struct {
	Envelope
	Index  int             `json:"index"`
	Kind   string          `json:"kind"`
	Target json.RawMessage `json:"target,omitempty"`
	// Contract is the v0.2 fixed contract of the dealt hand: the six
	// negative rounds are dealt with their contract already chosen, so the
	// frame names it and the client never waits for an auction that will
	// never come.  Empty for the four mão de leilão rounds, where the leilão
	// decides (additive, §4).
	Contract string `json:"contract,omitempty"`
}

// Type names the message for Encode.
func (HandStarted) Type() string { return THandStarted }

// TrumpChosen is the public Sueca dealer choice and turned card.
type TrumpChosen struct {
	Envelope
	Seat      int    `json:"seat"`
	Choice    string `json:"choice"`
	Trump     string `json:"trump"`
	TrumpCard string `json:"trump_card"`
}

// Type names the message for Encode.
func (TrumpChosen) Type() string { return TTrumpChosen }

// AuctionState is the auction delta for the seat being addressed:
// your_legal_bids and current_bid are game-opaque.
type AuctionState struct {
	Envelope
	// Wire/persistence key `dono` is frozen for compatibility; pt-PT name: beneficiado.
	Beneficiado   int             `json:"dono"`
	CurrentBid    json.RawMessage `json:"current_bid"`
	ActiveBidders []int           `json:"active_bidders"`
	YourLegalBids json.RawMessage `json:"your_legal_bids"`
	Phase         string          `json:"phase"`
}

// Type names the message for Encode.
func (AuctionState) Type() string { return TAuctionState }

// BidPlaced records one ladder bid by a seat.
type BidPlaced struct {
	Envelope
	Seat int    `json:"seat"`
	Bid  string `json:"bid"`
}

// Type names the message for Encode.
func (BidPlaced) Type() string { return TBidPlaced }

// BidPassed records a pass by a seat.
type BidPassed struct {
	Envelope
	Seat int `json:"seat"`
}

// Type names the message for Encode.
func (BidPassed) Type() string { return TBidPassed }

// AuctionCurto broadcasts the beneficiado's refusal of a standing price, not a close.
type AuctionCurto struct {
	Envelope
	Seat int    `json:"seat"`
	Bid  string `json:"bid"`
}

// Type names the message for Encode.
func (AuctionCurto) Type() string { return TAuctionCurto }

// AuctionDecision is Action.move's dedicated beneficiado voice. Choice is accept,
// curto, frustrado, nulos or cartear (positive retake).
type AuctionDecision struct {
	Choice string `json:"auction_decision"`
}

// AuctionClosed is the settled auction: the accepted sale carries
// owner == buyer == winner; the beneficiado keeping the hand is frustrated or
// ultimato (§4, per Auction.settle).
type AuctionClosed struct {
	Envelope
	Owner      *int            `json:"owner,omitempty"`
	Buyer      *int            `json:"buyer,omitempty"`
	Bid        json.RawMessage `json:"bid,omitempty"`
	Frustrated bool            `json:"frustrated,omitempty"`
	Ultimato   bool            `json:"ultimato,omitempty"`
	Contract   string          `json:"contract,omitempty"`
	// Wire/persistence key `dono_choice` is frozen for compatibility; pt-PT name: beneficiado.
	BeneficiadoChoice string `json:"dono_choice,omitempty"`
}

// Type names the message for Encode.
func (AuctionClosed) Type() string { return TAuctionClosed }

// TrickPlayed is one card played to the current trick.
type TrickPlayed struct {
	Envelope
	Seat int    `json:"seat"`
	Card string `json:"card"`
}

// Type names the message for Encode.
func (TrickPlayed) Type() string { return TTrickPlayed }

// TrickWon names the winner; card is the winning card when it is known.
type TrickWon struct {
	Envelope
	Seat int     `json:"seat"`
	Card *string `json:"card,omitempty"`
}

// Type names the message for Encode.
func (TrickWon) Type() string { return TTrickWon }

// BoardRevealed is the poker-only board reveal (unused by King).
type BoardRevealed struct {
	Envelope
	Cards []string `json:"cards"`
}

// Type names the message for Encode.
func (BoardRevealed) Type() string { return TBoardRevealed }

// HandHistoryAppend pushes one scoresheet history row (game-opaque shape).
type HandHistoryAppend struct {
	Envelope
	Row json.RawMessage `json:"row"`
}

// Type names the message for Encode.
func (HandHistoryAppend) Type() string { return THandHistoryAppend }

// Scoresheet is the full grid (K1/K2); rows are game-opaque.
type Scoresheet struct {
	Envelope
	Rows []json.RawMessage `json:"rows"`
}

// Type names the message for Encode.
func (Scoresheet) Type() string { return TScoresheet }

// HandEnded closes a hand: per-seat totals and the appended history rows.
type HandEnded struct {
	Envelope
	Totals      map[int]int       `json:"totals"`
	HistoryRows []json.RawMessage `json:"history_rows"`
}

// Type names the message for Encode.
func (HandEnded) Type() string { return THandEnded }

// HandOver is the v0.1 close of one hand inside a game (PLAN.md "Law D").  It
// rides next to hand_ended (which stays exactly as v0 wrote it): hand_over says
// which hand number just finished (1..HandsPerGame), the running totals per
// seat in seat order, and which seat deals the NEXT hand under the rotation law
// beneficiado(h) = (h-1) mod 4 — so a client can show "hand 3 of 10, seat 2 deals".
// Scores are the running totals, not the one-hand row (hand_history_append's
// row carries that).
type HandOver struct {
	Envelope
	HandNo int   `json:"hand_no"`
	Scores []int `json:"scores"`
	// Wire/persistence key `next_dono` is frozen for compatibility; pt-PT name: beneficiado.
	NextBeneficiado int `json:"next_dono"`
}

// Type names the message for Encode.
func (HandOver) Type() string { return THandOver }

// GameOver is the v0.1 end of a 10-hand game (PLAN.md "Law D").  Scores are the
// final totals in seat order; Winners lists the seats whose final score is
// STRICTLY positive — the law congratulates every positive score, so the list
// may be empty, and Congrats/Thanks are always true because the score table and
// the thank-you are shown either way.
type GameOver struct {
	Envelope
	Scores   []int `json:"scores"`
	Winners  []int `json:"winners"`
	Congrats bool  `json:"congrats"`
	Thanks   bool  `json:"thanks"`
}

// Type names the message for Encode.
func (GameOver) Type() string { return TGameOver }

// RematchPrompt is the v0.1 game-end poll (PLAN.md "Law D"): it goes to the
// human seats of the finished game (bots answer accept server-side and are not
// listed).  Seats are the human seats being asked, in seat order.
type RematchPrompt struct {
	Envelope
	Seats []int `json:"seats"`
}

// Type names the message for Encode.
func (RematchPrompt) Type() string { return TRematchPrompt }

// RematchAnswer is the v0.1 reply to rematch_prompt (client→server): accept
// true asks for a rematch on the same seats with the scores reset, false sends
// that seat to the game main menu and closes the game.
type RematchAnswer struct {
	Envelope
	Accept bool `json:"accept"`
}

// Type names the message for Encode.
func (RematchAnswer) Type() string { return TRematchAnswer }

// Error answers with a §5 code and a locale-neutral why code.
type Error struct {
	Envelope
	Code string `json:"code"`
	Why  string `json:"why,omitempty"`
}

// Type names the message for Encode.
func (Error) Type() string { return TError }
