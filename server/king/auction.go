// Live auction of the King rules (schema.md amendment 2026-11-14), ported from
// the Python oracle king/auction.py.
//
// The ladder is exactly 1+ 2+ 3+ 1- 4+ 5+ 6+ 2- 7+ 8+ 3- 9+ 10+ 11+ 12+ 13+
// in ascending rank (points: N+ = 25N, N- = 75N).  A new bid must occupy a
// strictly higher rung by **strict points**: bid.points > current.points.
//
// Preference: a speaker at or before the current leader in speech order may
// EQUAL the current bid by the *prefer* rule when the bid has the SAME points
// (the tie pairs 3+/1-, 6+/2-, 3-/9+; re-asserting one's own rung counts).
// Passing locks the seat out (pass_locks_out = true). With at most one bidder
// left, the ladder pauses for the beneficiado to accept or ask for more (curto).
// Only exhausted offers allow the beneficiado to keep and play the hand; a
// standing bidder becomes owner and buyer only when the beneficiado accepts.
//
// Amendment 2026-11-14: 8+ nulos gate - after any 8+ offer, beneficiado can never go
// to nulos on settlement. 3- is illegal for everyone once 8+ has been offered.
package king

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"cardmaster-local/server/plugin"
)

// Direction is which way a mão de leilão is played: up (para cima) or down (nulos).
type Direction string

// The two directions of a bid.
const (
	Up   Direction = "up"
	Down Direction = "down"
)

// Bid is one rung of the ladder, e.g. 3 up or 1 down (nulos).
type Bid struct {
	Tricks    int
	Direction Direction
}

// Points is what the bid is worth: 25 per trick up, 75 per trick down.
func (b Bid) Points() int {
	if b.Direction == Down {
		return 75 * b.Tricks
	}
	return 25 * b.Tricks
}

// String renders the ASCII token fixtures use ("3+", "1-").
func (b Bid) String() string {
	if b.Direction == Down {
		return fmt.Sprintf("%d-", b.Tricks)
	}
	return fmt.Sprintf("%d+", b.Tricks)
}

// Ladder is the ascending ladder of bids, exactly as king/auction.py orders it.
// Extended past 3-: 1+ 2+ 3+ 1- 4+ 5+ 6+ 2- 7+ 8+ 3- 9+ 10+ 11+ 12+ 13+
// 3- and 9+ are a TIE pair at 225 pts.
var Ladder = []Bid{
	{1, Up}, {2, Up}, {3, Up}, {1, Down}, {4, Up},
	{5, Up}, {6, Up}, {2, Down}, {7, Up}, {8, Up},
	{3, Down}, {9, Up}, {10, Up}, {11, Up}, {12, Up}, {13, Up},
}

// MaxBid is the top of the ladder (13+ = 325 pts).
var MaxBid = Bid{13, Up}

// LadderPos returns the index of a bid in the ladder, or -1 when off-ladder.
func LadderPos(bid Bid) int {
	for i, rung := range Ladder {
		if rung == bid {
			return i
		}
	}
	return -1
}

// ParseBid parses a fixture bid code ("3+", "10-").  The token language is
// ASCII-only on purpose: anything but '+'/'-' as the sign — U+2212 included —
// is rejected (pinned by TestLadderMatchesTheOracle and by
// tests/test_king_auction_corpus.py::test_auction_bid_tokens_are_ascii_ladder_codes).
func ParseBid(token string) (Bid, error) {
	text := strings.TrimSpace(token)
	if len(text) < 2 || len(text) > 3 {
		return Bid{}, fmt.Errorf("lance inválido: %q (esperado ex. '3+', '10-')", token)
	}
	// Parse the tricks number (1-13)
	tricksStr := text[:len(text)-1]
	tricks, err := strconv.Atoi(tricksStr)
	if err != nil || tricks < 1 || tricks > 13 {
		return Bid{}, fmt.Errorf("lance inválido: %q (número fora de 1..13)", token)
	}
	// Parse the direction (+ or -)
	directionStr := text[len(text)-1:]
	if directionStr != "+" && directionStr != "-" {
		return Bid{}, fmt.Errorf("lance inválido: %q (esperado '+' ou '-')", token)
	}
	direction := Up
	if directionStr == "-" {
		direction = Down
	}
	bid := Bid{tricks, direction}
	if LadderPos(bid) < 0 {
		return Bid{}, fmt.Errorf("lance fora da escada: %q", token)
	}
	return bid, nil
}

// bidToken renders a possibly-nil bid the way fixtures spell it ("" when nil).
func bidToken(bid *Bid) string {
	if bid == nil {
		return ""
	}
	return bid.String()
}

// Outranks reports whether bid sits strictly above current on the ladder by
// **strict points**: bid.points > current.points.
//
// The old ladder-position comparison (LadderPos(bid) > LadderPos(current))
// is a bug: it let 2- (150 pts) re-tie 6+ (150 pts) forever. With strict
// points, equal-point rungs can never outrank (e.g., 3+ and 1- are both 75 pts).
func Outranks(bid, current Bid) bool {
	return bid.Points() > current.Points()
}

// CanPrefer reports whether bid may EQUAL current by preference: same points.
//
// K-RULES-1.1 clause 3 (re-signed at gates #51/#52): the test is equal POINTS,
// not rung identity — the ladder's tie pairs 3+/1- (75), 6+/2- (150) and 3-/9+
// (225) are the interesting cases, and re-asserting the very same rung counts
// too.  Who may use it is decided by speech order in BidAccepted.
func CanPrefer(bid, current Bid) bool {
	return bid.Points() == current.Points()
}

// Auction is the state machine of the auction between the beneficiado's three
// opponents, mirroring king/auction.py::Auction.
type Auction struct {
	Bidders             []int
	PassLocksOut        bool
	Passed              map[int]bool
	Best                *Bid
	Leader              *int
	lastSpoke           *int
	EightPlusOffered    bool // Amendment 2026-11-14: 8+ nulos gate
	EightOrNulosPending bool // active bidders must offer 8+ or refuse to nulos
	curtoPending        bool // the surviving bidder owes a raise or pass
	AfterCurto          bool // no equal-price preferences after a curto
	settled             bool // distinct from a silent ladder (Closed)
	eightOrNulosRefused bool // mandatory settlement waiting for table materialization
}

// NewAuction seats the beneficiado's three opponents in speaking order (clockwise
// from the beneficiado's left) with the Portuguese rule: passing locks you out.
func NewAuction(beneficiado int) *Auction {
	bidders := make([]int, 0, 3)
	for offset := 1; offset <= 3; offset++ {
		bidders = append(bidders, (beneficiado+offset)%NSeats)
	}
	return &Auction{Bidders: bidders, PassLocksOut: true, Passed: map[int]bool{}}
}

// Active lists the bidders still in the auction, in speaking order.
func (a *Auction) Active() []int {
	out := make([]int, 0, len(a.Bidders))
	for _, seat := range a.Bidders {
		if !a.Passed[seat] {
			out = append(out, seat)
		}
	}
	return out
}

// Closed means the ladder is silent, NOT that the beneficiado has settled it.
func (a *Auction) Closed() bool {
	active := len(a.Active())
	return !a.curtoPending && (active == 0 || (active == 1 && a.Best != nil))
}

// Settled reports whether the beneficiado has made his final choice.
func (a *Auction) Settled() bool { return a.settled }

// Curto refuses the price, retaining it as a floor. Passed seats never return.
// The first active opponent to the beneficiado's left must now raise or pass, even
// when he is the leader. No active opponent means there is nobody left to ask.
func (a *Auction) Curto() error {
	if a.settled || !a.Closed() || a.Best == nil || len(a.Active()) == 0 {
		return fmt.Errorf("curto exige oferta, fecho e lançador ativo")
	}
	a.AfterCurto = true
	a.curtoPending = true
	a.lastSpoke = nil
	return nil
}

// CanEightOrNulos reports whether the owner may demand eight or negatives.
func (a *Auction) CanEightOrNulos() bool {
	return !a.settled && a.Closed() && a.Best != nil && !a.EightPlusOffered && len(a.Active()) > 0
}

// EightOrNulos retains the standing floor and asks active seats clockwise.
func (a *Auction) EightOrNulos() error {
	if !a.CanEightOrNulos() {
		return fmt.Errorf("8 ou nulos exige oferta inferior a 8+ e lançador ativo")
	}
	if err := a.Curto(); err != nil {
		return err
	}
	a.EightOrNulosPending = true
	return nil
}

// Current is the next bidder to speak, or -1 once the auction is closed.
func (a *Auction) Current() int {
	if a.Closed() {
		return -1
	}
	start := 0
	if a.lastSpoke != nil {
		start = a.indexOf(*a.lastSpoke) + 1
	}
	for offset := 0; offset < len(a.Bidders); offset++ {
		seat := a.Bidders[(start+offset)%len(a.Bidders)]
		if !a.Passed[seat] {
			return seat
		}
	}
	return -1
}

func (a *Auction) indexOf(seat int) int {
	for i, s := range a.Bidders {
		if s == seat {
			return i
		}
	}
	return -1
}

// IsActive reports whether the seat is still in the auction.
func (a *Auction) IsActive(seat int) bool {
	return a.indexOf(seat) >= 0 && !a.Passed[seat]
}

// BidAccepted reports whether Place(seat, bid) would be accepted (a probe: it
// mutates nothing).  Mirrors Auction.place: the seat must still be in, the bid
// must outrank the current one by strict points, or equal it by preference
// (same points) for a speaker earlier than the current leader.
func (a *Auction) BidAccepted(seat int, bid Bid) bool {
	if a.settled || a.Closed() || !a.IsActive(seat) || LadderPos(bid) < 0 {
		return false
	}
	if a.EightOrNulosPending && (bid.Direction != Up || bid.Tricks < 8) {
		return false
	}
	// Amendment 2026-11-14: 8+ nulos gate - 3- is illegal for everyone once 8+ has been offered
	if a.EightPlusOffered && bid.Direction == Down && bid.Tricks == 3 {
		return false
	}
	if a.Best == nil {
		return true
	}
	if Outranks(bid, *a.Best) {
		return true
	}
	if a.Leader == nil || a.AfterCurto {
		return false
	}
	// Only a speaker STRICTLY earlier than the current leader may equal the
	// best bid: a later speaker never may, and the leader never re-asserts
	// their own bid (K-RULES-1.1 clause 3, gate #43 item f; mirrored by
	// king/auction.py).
	return a.indexOf(seat) < a.indexOf(*a.Leader) && CanPrefer(bid, *a.Best)
}

// Place applies a bid; it must have been accepted by BidAccepted.
func (a *Auction) Place(seat int, bid Bid) error {
	if !a.BidAccepted(seat, bid) {
		return fmt.Errorf("lance %s não cobre %s (seat %d, ativos=%v)",
			bid, bidToken(a.Best), seat, a.Active())
	}
	clone := bid
	a.Best = &clone
	leader := seat
	a.Leader = &leader
	a.lastSpoke = &seat
	a.curtoPending = false
	a.EightOrNulosPending = false
	// Amendment 2026-11-14: 8+ nulos gate
	// Set flag ONLY for direction UP with tricks >= 8 (8+ .. 13+)
	// 3- is 225 points but DOWN direction — it must NOT count as an 8+ offer
	if bid.Direction == Up && bid.Tricks >= 8 {
		a.EightPlusOffered = true
	}
	// Amendment 2026-11-14: 8+ gate kills 3- for everyone once 8+ has been offered
	// 3- is illegal for everyone after any 8+ offer, regardless of points
	if a.EightPlusOffered && bid.Direction == Down && bid.Tricks == 3 {
		return fmt.Errorf("3- é ilegal após 8+ oferecido")
	}
	return nil
}

// PassBid applies a pass; with PassLocksOut the seat leaves the auction.
func (a *Auction) PassBid(seat int) error {
	if a.settled || a.Closed() || !a.IsActive(seat) {
		return fmt.Errorf("jogador %d não pode passar", seat)
	}
	a.curtoPending = false
	spoke := seat
	a.lastSpoke = &spoke
	if a.PassLocksOut {
		a.Passed[seat] = true
	}
	if a.EightOrNulosPending {
		if len(a.Active()) == 0 {
			a.EightOrNulosPending = false
			a.eightOrNulosRefused = true
			a.settled = true
		} else {
			a.curtoPending = true
		}
	}
	return nil
}

// AuctionResult is the settled auction: owner (quem carteia), buyer (quem
// comprou o direito) and the winning bid.
type AuctionResult struct {
	Owner int
	Buyer *int
	Bid   *Bid
	// FirstLeader is recorded by the positive declaration, never inferred.
	FirstLeader *int
	// expectedFirstLeader is corpus evidence, never an input to the choice.
	expectedFirstLeader *int
}

// PlaysUp is the legacy eight-or-nulos bidding heuristic, not the declaration
// rule. Every bought Up offer declares under Human ruling 2026-11-23.
func (b Bid) PlaysUp() bool { return b == (Bid{8, Up}) }

// OpeningLeader implements Lei da saída for a settled hand. Fixed negatives
// and beneficiado retakes use an unsold result with Owner set to the beneficiado.
func (r AuctionResult) OpeningLeader(contract Contract) int {
	if contract == FestaUp || contract == FestaNoTrump {
		if r.FirstLeader == nil {
			return -1 // Not declared: never silently invent a legal opener.
		}
		return *r.FirstLeader
	}
	if r.Buyer != nil {
		return (*r.Buyer + 1) % NSeats
	}
	return (r.Owner + 1) % NSeats
}

// Refusable reports whether the beneficiado may refuse this standing bid.
// Ruling 2026-11-24 (Paulo, Gitea #86 G1: option 3, "ask at any rung up to
// 13+"): EVERY rung may be refused, 8+ .. 13+ included. What an 8+ takes away is
// the nulos declaration (EightPlusOffered), never the right to refuse.
func (b Bid) Refusable() bool { return true }

// CanRetake reports whether offers have run out, allowing the beneficiary to
// play (or mark frustrado). A silent ladder is not enough while a bidder can raise.
func (a *Auction) CanRetake() bool {
	return !a.settled && a.Closed() && (a.Best == nil || len(a.Active()) == 0)
}

// RefusalLegal reports whether the beneficiado may refuse the standing offer.
// It holds at every close; the hard errors that remain are nulos after an 8+
// offer and a declaration outside the menu.
func (a *Auction) RefusalLegal() bool { return a.Best == nil || a.Best.Refusable() }

// Settle closes the auction: the beneficiado accepts the best bid (then the highest
// bidder is both owner and buyer) or keeps the hand himself.
// If accept=false and nulos=true, the beneficiado retakes and chooses nulos (forbidden if 8+ was offered).
// If accept=false and nulos=false, the beneficiado retakes with a positive contract.
// A retake requires exhausted offers; a silent ladder with a surviving bidder
// only permits accepting the offer or asking that bidder for more (curto).
func (a *Auction) Settle(beneficiado int, accept bool, nulos bool) (AuctionResult, error) {
	if a.eightOrNulosRefused && !accept && nulos {
		a.eightOrNulosRefused = false
		return AuctionResult{Owner: beneficiado}, nil
	}
	if a.settled {
		return AuctionResult{}, fmt.Errorf("o leilão já foi aceite ou retomado")
	}
	if !a.Closed() {
		return AuctionResult{}, fmt.Errorf("o leilão ainda tem licitação pendente")
	}
	if accept {
		if a.Best == nil || a.Leader == nil || !a.IsActive(*a.Leader) {
			return AuctionResult{}, fmt.Errorf("não há oferta para aceitar")
		}
		buyer := *a.Leader
		a.settled = true
		return AuctionResult{Owner: *a.Leader, Buyer: &buyer, Bid: a.Best}, nil
	}
	if !a.CanRetake() {
		return AuctionResult{}, fmt.Errorf("beneficiado deve aceitar ou pedir curto enquanto há lançador ativo")
	}
	// Amendment 2026-11-14: beneficiado retake may NOT choose nulos if 8+ was ever offered
	// Only the nulos choice is forbidden; a retake (positive contract) is still legal
	if a.EightPlusOffered && nulos {
		return AuctionResult{}, fmt.Errorf("beneficiado não pode ir para nulos após 8+ oferecido")
	}
	a.settled = true
	return AuctionResult{Owner: beneficiado}, nil
}

// AuctionCurto reopens a silent ladder at the beneficiado's request.
func (t *Table) AuctionCurto(step plugin.Step) error {
	seat, err := step.Seat()
	if err != nil {
		return err
	}
	if t.Auction == nil || t.AuctionClosed || seat != t.Beneficiado {
		return fmt.Errorf("curto só pertence ao beneficiado antes de aceitar")
	}
	return t.Auction.Curto()
}

// auctionSetupPayload is the `auction` key of a King `setup.payload`.
type auctionSetupPayload struct {
	// Wire/persistence key `dono` is frozen for compatibility; pt-PT name: beneficiado.
	Beneficiado int `json:"dono"`
}

// auctionExpectation is `expect_auction_closed.expected`.
type auctionExpectation struct {
	Owner *int    `json:"owner"`
	Buyer *int    `json:"buyer"`
	Bid   *string `json:"bid"`
	// BeneficiadoChoice records the final voice at every close:
	// accept, frustrado, nulos (gated by 8+), or cartear. Curto is a step,
	// never a final choice.
	// Wire/persistence key `dono_choice` is frozen for compatibility; pt-PT name: beneficiado.
	BeneficiadoChoice *string `json:"dono_choice"`
	FirstLeader       *int    `json:"first_leader"`
}

// setTrumpPayload is `set_trump.payload`.
// TrumpDeclaration is the same payload used by humans, bots and corpus steps.
type TrumpDeclaration struct {
	Trump       *string `json:"trump"`
	FirstLeader string  `json:"first_leader,omitempty"`
}

// UnmarshalJSON preserves the distinction between an absent leader field and
// an explicitly supplied empty/null field: even the latter is illegal with a suit.
func (d *TrumpDeclaration) UnmarshalJSON(raw []byte) error {
	type wire TrumpDeclaration
	var decoded wire
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for key := range fields {
		if key != "trump" && key != "first_leader" {
			return fmt.Errorf("set_trump: unknown field %q", key)
		}
	}
	if _, present := fields["first_leader"]; present && decoded.Trump != nil && *decoded.Trump != "" {
		return fmt.Errorf("first_leader só é permitido sem trunfo")
	}
	*d = TrumpDeclaration(decoded)
	return nil
}

type setTrumpPayload = TrumpDeclaration

// bidPayload is the `bid` / `assert_*_bid` payload.
type bidPayload struct {
	Bid string `json:"bid"`
}

// SetupAuction opens a live auction (setup carried `auction` instead of a
// `contract`): the beneficiado deals and the three opponents bid.
func (t *Table) SetupAuction(beneficiado int, trump *string) error {
	if beneficiado < 0 || beneficiado >= NSeats {
		return fmt.Errorf("setup.payload.auction.dono fora do tabuleiro: %d", beneficiado)
	}
	if trump != nil && *trump != "" {
		return fmt.Errorf("o trunfo é declarado pelo comprador depois do fecho do leilão")
	}
	t.Beneficiado = beneficiado
	t.Auction = NewAuction(beneficiado)
	return nil
}

// seatAndBid reads the seat + ladder token of a bid step.
func (t *Table) seatAndBid(step plugin.Step) (int, Bid, error) {
	if t.Auction == nil {
		return 0, Bid{}, fmt.Errorf("o setup não abriu um leilão (contrato fixo)")
	}
	if t.AuctionClosed {
		return 0, Bid{}, fmt.Errorf("o leilão já fechou; já não se pode ofertar")
	}
	seat, err := step.Seat()
	if err != nil {
		return 0, Bid{}, err
	}
	if seat < 0 || seat >= NSeats {
		return 0, Bid{}, fmt.Errorf("seat %d fora do tabuleiro (0..%d)", seat, NSeats-1)
	}
	raw, err := step.Payload()
	if err != nil {
		return 0, Bid{}, err
	}
	var payload bidPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, Bid{}, fmt.Errorf("payload malformado: %w", err)
	}
	bid, err := ParseBid(payload.Bid)
	if err != nil {
		return 0, Bid{}, err
	}
	return seat, bid, nil
}

// AssertLegalBid checks the ladder accepts the bid for that seat (no mutation).
func (t *Table) AssertLegalBid(step plugin.Step) error {
	seat, bid, err := t.seatAndBid(step)
	if err != nil {
		return err
	}
	if !t.Auction.BidAccepted(seat, bid) {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			fmt.Sprintf("seat %d: o lance %s deveria ser legal", seat, bid),
			"legal", fmt.Sprintf("illegal; escada=%s líder=%v ativos=%v",
				bidToken(t.Auction.Best), t.Auction.Leader, t.Auction.Active()))
	}
	return nil
}

// AssertIllegalBid checks the ladder rejects the bid (outranking, ladder
// position or a passed-out seat — never a mere preference).
func (t *Table) AssertIllegalBid(step plugin.Step) error {
	seat, bid, err := t.seatAndBid(step)
	if err != nil {
		return err
	}
	if t.Auction.BidAccepted(seat, bid) {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			fmt.Sprintf("seat %d: o lance %s deveria ser ilegal", seat, bid),
			"illegal", fmt.Sprintf("legal; escada=%s líder=%v ativos=%v",
				bidToken(t.Auction.Best), t.Auction.Leader, t.Auction.Active()))
	}
	return nil
}

// Bid applies a legal bid by the seat whose turn it is to speak.
func (t *Table) Bid(step plugin.Step) error {
	seat, bid, err := t.seatAndBid(step)
	if err != nil {
		return err
	}
	if current := t.Auction.Current(); seat != current {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			fmt.Sprintf("seat %d ofertou fora da ordem", seat),
			fmt.Sprintf("seat %d", current), fmt.Sprintf("seat %d", seat))
	}
	if !t.Auction.BidAccepted(seat, bid) {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			fmt.Sprintf("lance ilegal: %s", bid),
			fmt.Sprintf("cobrir %s", bidToken(t.Auction.Best)), bid.String())
	}
	return t.Auction.Place(seat, bid)
}

// BidPass applies a pass: in King (pass_locks_out) the seat is out for good.
func (t *Table) BidPass(step plugin.Step) error {
	if t.Auction == nil {
		return fmt.Errorf("o setup não abriu um leilão (contrato fixo)")
	}
	if t.AuctionClosed {
		return fmt.Errorf("o leilão já fechou; ninguém pode passar")
	}
	seat, err := step.Seat()
	if err != nil {
		return err
	}
	if current := t.Auction.Current(); seat != current {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			fmt.Sprintf("seat %d passou fora da ordem", seat),
			fmt.Sprintf("seat %d", current), fmt.Sprintf("seat %d", seat))
	}
	if !t.Auction.IsActive(seat) {
		return fmt.Errorf("seat %d já passou: está fora do leilão", seat)
	}
	return t.Auction.PassBid(seat)
}

// ExpectAuctionClosed settles the auction with the ported oracle machine and
// compares owner/buyer/bid against the fixture.
func (t *Table) ExpectAuctionClosed(step plugin.Step) error {
	if t.Auction == nil {
		return fmt.Errorf("o setup não abriu um leilão (contrato fixo)")
	}
	if t.AuctionClosed {
		return fmt.Errorf("o leilão já fechou neste cenário")
	}
	if !t.Auction.Closed() {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			"o leilão ainda não fechou",
			"nenhum ativo, ou um ativo com lance", fmt.Sprintf("ativos=%v", t.Auction.Active()))
	}
	raw, err := step.Expected()
	if err != nil {
		return err
	}
	var expected auctionExpectation
	if err := json.Unmarshal(raw, &expected); err != nil {
		return fmt.Errorf("expect_auction_closed.expected malformado: %w", err)
	}
	if expected.Owner == nil {
		return fmt.Errorf("expect_auction_closed.expected precisa de 'owner'")
	}
	if expected.BeneficiadoChoice == nil {
		// Frozen schema-v0 sold fixtures predate the explicit accept voice.
		// Materialize that legacy choice; every new close should spell it out.
		if t.Auction.Best == nil {
			return fmt.Errorf("fecho exige dono_choice explícito (accept|frustrado|nulos|cartear)")
		}
		choice := "accept"
		expected.BeneficiadoChoice = &choice
	}
	switch *expected.BeneficiadoChoice {
	case "accept", "frustrado", "nulos", "cartear":
	default:
		return fmt.Errorf("dono_choice inválido: %q (esperado accept|frustrado|nulos|cartear)", *expected.BeneficiadoChoice)
	}
	accept := *expected.BeneficiadoChoice == "accept"
	nulos := *expected.BeneficiadoChoice == "nulos"
	result, err := t.Auction.Settle(t.Beneficiado, accept, nulos)
	if err != nil {
		return err
	}
	if *expected.Owner != result.Owner {
		return plugin.NewVerdictError(nil, 0, step.Kind, "beneficiado do leilão divergente",
			fmt.Sprintf("seat %d", *expected.Owner), fmt.Sprintf("seat %d", result.Owner))
	}
	switch {
	case expected.Buyer == nil && result.Buyer != nil:
		return plugin.NewVerdictError(nil, 0, step.Kind, "comprador do leilão divergente",
			"sem comprador", fmt.Sprintf("seat %d", *result.Buyer))
	case expected.Buyer != nil && result.Buyer == nil:
		return plugin.NewVerdictError(nil, 0, step.Kind, "comprador do leilão divergente",
			fmt.Sprintf("seat %d", *expected.Buyer), "sem comprador")
	case expected.Buyer != nil && *expected.Buyer != *result.Buyer:
		return plugin.NewVerdictError(nil, 0, step.Kind, "comprador do leilão divergente",
			fmt.Sprintf("seat %d", *expected.Buyer), fmt.Sprintf("seat %d", *result.Buyer))
	}
	want := ""
	if expected.Bid != nil {
		want = strings.ReplaceAll(*expected.Bid, "\u2212", "-")
	}
	if want != bidToken(result.Bid) {
		return plugin.NewVerdictError(nil, 0, step.Kind, "lance vencedor divergente",
			want, bidToken(result.Bid))
	}
	if expected.FirstLeader != nil && (*expected.FirstLeader < 0 || *expected.FirstLeader >= NSeats) {
		return fmt.Errorf("expected.first_leader fora do tabuleiro")
	}
	result.expectedFirstLeader = expected.FirstLeader
	t.AuctionResult = &result
	t.AuctionClosed = true
	t.BeneficiadoChoice = ""
	if expected.BeneficiadoChoice != nil {
		t.BeneficiadoChoice = *expected.BeneficiadoChoice
	}
	if result.Bid != nil {
		if result.Bid.Direction == Down {
			t.Contract = FestaDown
		} else {
			t.Contract = FestaUp
		}
	} else {
		switch t.BeneficiadoChoice {
		case "nulos":
			// Retake playing down: a real mão de leilão para baixo (hand IS played).
			t.Contract = FestaDown
		case "cartear":
			// Retake playing positive: the beneficiado names trunfo himself.
			t.Contract = FestaUp
		default: // "frustrado": validated above; hand not played at all.
			t.Contract = Frustrado
		}
	}
	return nil
}

// SetTrump is the buyer's declaration after the close: a suit for a mão de leilão para
// cima, null for nulos (where declaring one is forbidden) or for sem trunfo.
func (t *Table) SetTrump(step plugin.Step) error {
	if !t.AuctionClosed || len(t.Plays) != 0 || len(t.Tricks) != 0 {
		return fmt.Errorf("só se declara trunfo depois do fecho e antes da primeira carta")
	}
	if t.TrumpDeclared {
		return fmt.Errorf("o trunfo já foi declarado neste cenário")
	}
	declarer := t.Beneficiado
	if t.AuctionResult != nil && t.AuctionResult.Buyer != nil {
		declarer = *t.AuctionResult.Buyer
	}
	seat, err := step.Seat()
	if err != nil {
		return err
	}
	if seat != declarer {
		return plugin.NewVerdictError(nil, 0, step.Kind, "seat errado declarou o trunfo",
			fmt.Sprintf("seat %d", declarer), fmt.Sprintf("seat %d", seat))
	}
	raw, err := step.Payload()
	if err != nil {
		return err
	}
	var payload setTrumpPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("set_trump.payload malformado: %w", err)
	}
	var suit *Suit
	if payload.Trump != nil && *payload.Trump != "" {
		if t.Contract == FestaDown || t.Contract == Frustrado {
			return fmt.Errorf("nulos/frustrado (%s) não declara trunfo: %q", t.Contract, *payload.Trump)
		}
		if payload.FirstLeader != "" {
			return fmt.Errorf("first_leader só é permitido sem trunfo")
		}
		parsed := Suit(strings.ToUpper(*payload.Trump))
		switch strings.ToLower(*payload.Trump) {
		case "clubs":
			parsed = Clubs
		case "diamonds":
			parsed = Diamonds
		case "hearts":
			parsed = Hearts
		case "spades":
			parsed = Spades
		}
		switch parsed {
		case Clubs, Diamonds, Hearts, Spades:
		default:
			return fmt.Errorf("set_trump.payload.trump inválido: %q", *payload.Trump)
		}
		if r := t.AuctionResult; r != nil && r.expectedFirstLeader != nil && *r.expectedFirstLeader != (declarer+1)%NSeats {
			return fmt.Errorf("first_leader divergente: esperado %d", *r.expectedFirstLeader)
		}
		suit = &parsed
		t.Contract = FestaUp
	} else {
		switch t.Contract {
		case FestaDown, Frustrado:
			// Legacy corpus confirmation only; live offers no declaration.
			if payload.FirstLeader != "" {
				return fmt.Errorf("nulos/frustrado não escolhe saída")
			}
		case FestaUp, FestaNoTrump:
			leader := declarer
			switch payload.FirstLeader {
			case "self":
			case "left":
				leader = (declarer + 1) % NSeats
			default:
				return fmt.Errorf("sem trunfo exige first_leader self|left")
			}
			if t.AuctionResult == nil {
				return fmt.Errorf("declaração sem resultado de leilão")
			}
			if want := t.AuctionResult.expectedFirstLeader; want != nil && *want != leader {
				return fmt.Errorf("first_leader divergente: esperado %d, declarado %d", *want, leader)
			}
			t.AuctionResult.FirstLeader = &leader
			t.Contract = FestaNoTrump
		default:
			return fmt.Errorf("contrato não declara trunfo")
		}
	}
	if suit != nil && t.AuctionResult != nil {
		leader := (declarer + 1) % NSeats
		t.AuctionResult.FirstLeader = &leader
	}
	t.Trump = suit
	t.TrumpDeclared = true
	if t.AuctionResult != nil {
		t.Leader = t.AuctionResult.OpeningLeader(t.Contract)
	}
	return nil
}
