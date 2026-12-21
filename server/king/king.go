// Package king is the Go implementation of the King (individual) rules as a
// conformance plugin: it replays the fixtures under conformance/corpus/king/
// and must reach the same verdicts, trick winners and scores as the Python
// oracle in king/.
//
// Rules mirrored from king/rules.py (adopted convention):
//   - following suit is mandatory, overtaking is NOT;
//   - trump may only be played when void of the led suit, and cutting is
//     optional;
//   - hearts may not be led in hands 2 (no_hearts) and 5 (no_king_of_hearts)
//     while another suit is held;
//   - the holder of the King of Hearts must play it when void of a
//     non-hearts led suit in hand 5.
//
// Scoring mirrors king/scoring.py: negative hands total -260/-260/-200/-240/
// -160/-180, mãos de leilão always total +325.
package king

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"cardmaster-local/server/plugin"
)

// NSeats is the seat count of a King table.
const NSeats = 4

// Suit is a playing-card suit.
type Suit string

// Suits, spelled as in the fixtures.
const (
	Clubs    Suit = "C"
	Diamonds Suit = "D"
	Hearts   Suit = "H"
	Spades   Suit = "S"
)

// Rank is a playing-card rank.
type Rank string

// Ranks, canonical tokens (2..10, J, Q, K, A).
const (
	Two   Rank = "2"
	Three Rank = "3"
	Four  Rank = "4"
	Five  Rank = "5"
	Six   Rank = "6"
	Seven Rank = "7"
	Eight Rank = "8"
	Nine  Rank = "9"
	Ten   Rank = "10"
	Jack  Rank = "J"
	Queen Rank = "Q"
	King  Rank = "K"
	Ace   Rank = "A"
)

// rankStrength orders the deck: A K Q J 10 9 ... 2 (2 is the weakest).
var rankStrength = map[Rank]int{
	Two: 2, Three: 3, Four: 4, Five: 5, Six: 6, Seven: 7, Eight: 8, Nine: 9,
	Ten: 10, Jack: 11, Queen: 12, King: 13, Ace: 14,
}

// Card is a playing card; the zero value is never produced by ParseCard.
type Card struct {
	Rank Rank
	Suit Suit
}

// String renders the canonical fixture token, e.g. "10S", "KH".
func (c Card) String() string { return string(c.Rank) + string(c.Suit) }

// KingOfHearts is the "King" of the fifth negative hand.
var KingOfHearts = Card{Rank: King, Suit: Hearts}

// ParseCard parses a canonical card token ("KH", "10D", "7S").
func ParseCard(token string) (Card, error) {
	text := strings.TrimSpace(token)
	if len(text) < 2 {
		return Card{}, fmt.Errorf("cartão inválido: %q (esperado ex. 'KH', '10S')", token)
	}
	suit := Suit(text[len(text)-1:])
	rank := Rank(strings.ToUpper(text[:len(text)-1]))
	if _, ok := rankStrength[rank]; !ok {
		return Card{}, fmt.Errorf("cartão inválido: %q (rank desconhecido)", token)
	}
	switch suit {
	case Clubs, Diamonds, Hearts, Spades:
		return Card{Rank: rank, Suit: suit}, nil
	}
	return Card{}, fmt.Errorf("cartão inválido: %q (naipe desconhecido)", token)
}

// Contract is the declaration of a hand: 6 negative hands + 3 mão de leilão flavours.
type Contract string

// The contracts a `setup` payload may declare.
const (
	NoTricks       Contract = "no_tricks"
	NoHearts       Contract = "no_hearts"
	NoQueens       Contract = "no_queens"
	NoKingsJacks   Contract = "no_kings_jacks"
	NoKingOfHearts Contract = "no_king_of_hearts"
	LastTwoTricks  Contract = "last_two_tricks"
	FestaUp        Contract = "festa_up"
	FestaDown      Contract = "festa_down"
	FestaNoTrump   Contract = "festa_no_trump"
)

// negativeContracts are the hands that score penalties.
var negativeContracts = map[Contract]bool{
	NoTricks: true, NoHearts: true, NoQueens: true,
	NoKingsJacks: true, NoKingOfHearts: true, LastTwoTricks: true,
}

// maoContracts are the hands played for points.
var maoContracts = map[Contract]bool{FestaUp: true, FestaDown: true, FestaNoTrump: true}

// IsNegativeContract reports whether a contract is one of the six fixed
// negative hands, which are dealt without an auction.
func IsNegativeContract(c Contract) bool { return negativeContracts[c] }

// Frustrado is a table state, never a setup contract: the beneficiado MARKED the
// 4-3-3-3 at any unaccepted close, so the hand is not played at all
// (K-RULES-1.1 clause 4, gate #51). It is distinct from a nulos retake,
// which is played as FestaDown.
const Frustrado Contract = "frustrado"

// heartsLeadRestricted: opening a trick with hearts is forbidden here while
// another suit is held (hands 2 and 5).
var heartsLeadRestricted = map[Contract]bool{NoHearts: true, NoKingOfHearts: true}

// NegativeTotals are the score totals the rules guarantee per negative hand.
var NegativeTotals = map[Contract]int{
	NoTricks: -260, NoHearts: -260, NoQueens: -200,
	NoKingsJacks: -240, NoKingOfHearts: -160, LastTwoTricks: -180,
}

// PenaltyCards returns a fresh inventory of the card-based negative penalties.
// NoTricks and LastTwoTricks depend on trick positions, not cards, so they
// return no inventory and must still play all thirteen tricks.
func PenaltyCards(contract Contract) []Card {
	var cards []Card
	for _, suit := range []Suit{Clubs, Diamonds, Hearts, Spades} {
		for _, rank := range []Rank{Two, Three, Four, Five, Six, Seven, Eight, Nine, Ten, Jack, Queen, King, Ace} {
			if (contract == NoHearts && suit == Hearts) ||
				(contract == NoQueens && rank == Queen) ||
				(contract == NoKingsJacks && (rank == King || rank == Jack)) ||
				(contract == NoKingOfHearts && suit == Hearts && rank == King) {
				cards = append(cards, Card{Rank: rank, Suit: suit})
			}
		}
	}
	return cards
}

// PenaltiesExhausted reports whether completed tricks captured every penalty
// card. Cards in the current, unfinished trick do not close a live hand.
func (t *Table) PenaltiesExhausted() bool {
	remaining := trickPenaltyMask(t.Contract)
	if remaining == 0 {
		return false
	}
	for _, trick := range t.Tricks {
		for _, card := range trick.Plays {
			remaining &^= astraBit(card)
		}
	}
	return remaining == 0
}

// MaoTotal is the score total every mão de leilão guarantees.
const MaoTotal = 325

// setupPayload is King's `setup.payload` (schema.md, King section): exactly one
// of `contract` (fixed contract) or `auction` (live auction, amendment 2026-11-12).
type setupPayload struct {
	Hands    [][]string           `json:"hands"`
	Contract string               `json:"contract"`
	Auction  *auctionSetupPayload `json:"auction"`
	Trump    *string              `json:"trump"`
	Leader   *int                 `json:"leader"`
}

// actionPayload is King's play / assert_* payload.
type actionPayload struct {
	Card string `json:"card"`
}

// Trick is a finished trick: winner seat + plays in play order.
type Trick struct {
	Winner int
	Plays  []Card
}

// Table is the King state while a scenario is replayed.
type Table struct {
	Hands    [][]Card
	Contract Contract
	Trump    *Suit
	// Leader is the seat on turn to open the *current* trick: the dealt (or
	// declared) leader opens trick 1, and from there the winner of each trick
	// takes the lead (rule 5, like the oracle's king.game.play_hand).
	Leader  int
	Plays   []Card
	Tricks  []Trick
	Settled bool

	// Live auction (schema.md amendment 2026-11-12): the beneficiado, the machine,
	// its settled result and whether the buyer already named trunfo.
	Beneficiado   int
	Auction       *Auction
	AuctionResult *AuctionResult
	AuctionClosed bool
	TrumpDeclared bool
	// BeneficiadoChoice is the beneficiado's explicit choice at a bid-less close
	// ("frustrado"/"nulos"/"cartear"); empty for a sold close (gate #51).
	BeneficiadoChoice string
}

// Plugin is the King implementation of plugin.GamePlugin.
type Plugin struct{}

// New returns a King replay plugin.
func New() *Plugin { return &Plugin{} }

// Game implements plugin.GamePlugin.
func (*Plugin) Game() string { return "king" }

// Replay walks the fixture's steps and reports the first divergence.
func (p *Plugin) Replay(scenario *plugin.Scenario) error {
	_, err := p.ReplayObserved(scenario, nil)
	return err
}

// ReplayObserved is Replay that also hands back the final table and calls
// observe (when non-nil) after every step that applied cleanly, with the
// step as the engine actually saw it.  It adds no rule: Replay is exactly
// this with no observer.  The corpus report is built from it.
func (p *Plugin) ReplayObserved(scenario *plugin.Scenario, observe func(index int, step plugin.Step, table *Table)) (*Table, error) {
	if scenario.Game != p.Game() {
		return nil, fmt.Errorf("o replayer do king recebeu game=%q", scenario.Game)
	}
	table := &Table{}
	historicalSale := false
	for index, step := range scenario.Steps {
		if step.Kind == plugin.KindExpectAuctionClosed && scenario.SchemaVersion == 0 {
			var close auctionExpectation
			if raw, err := step.Expected(); err == nil && json.Unmarshal(raw, &close) == nil {
				historicalSale = close.BeneficiadoChoice == nil && close.Buyer != nil && close.Bid != nil
			}
		}
		if step.Kind == plugin.KindSetTrump && historicalSale && table.Contract == FestaUp {
			var err error
			step, err = historicalDeclarationStep(step)
			if err != nil {
				return table, fmt.Errorf("%s: historical declaration: %w", scenarioLabel(scenario), err)
			}
		}
		if err := table.Apply(step); err != nil {
			return table, fmt.Errorf("%s: step %d (%s): %w", scenarioLabel(scenario), index, step.Kind, err)
		}
		if observe != nil {
			observe(index, step, table)
		}
	}
	if len(table.Hands) == 0 {
		return table, fmt.Errorf("%s: cenário sem distribuição de cartas", scenarioLabel(scenario))
	}
	return table, table.CheckInvariants()
}

func scenarioLabel(scenario *plugin.Scenario) string {
	if scenario.ScenarioID != "" {
		return scenario.ScenarioID
	}
	return scenario.Source
}

// Apply applies/verifies one step against the current state.
func (t *Table) Apply(step plugin.Step) error {
	switch step.Kind {
	case plugin.KindSetup:
		return t.Setup(step)
	case plugin.KindPlay:
		return t.Play(step)
	case plugin.KindAssertLegal:
		return t.AssertLegal(step)
	case plugin.KindAssertIllegal:
		return t.AssertIllegal(step)
	case plugin.KindExpectTrickWinner:
		return t.ExpectTrickWinner(step)
	case plugin.KindExpectScores:
		return t.ExpectScores(step)
	case plugin.KindBid:
		return t.Bid(step)
	case plugin.KindBidPass:
		return t.BidPass(step)
	case plugin.KindAuctionCurto:
		return t.AuctionCurto(step)
	case plugin.KindAssertLegalBid:
		return t.AssertLegalBid(step)
	case plugin.KindAssertIllegalBid:
		return t.AssertIllegalBid(step)
	case plugin.KindExpectAuctionClosed:
		return t.ExpectAuctionClosed(step)
	case plugin.KindSetTrump:
		return t.SetTrump(step)
	}
	return fmt.Errorf("kind não reproduzível: %s", step.Kind)
}

// Setup deals the hands and declares the contract (state mutation).
func (t *Table) Setup(step plugin.Step) error {
	if len(t.Hands) > 0 {
		return fmt.Errorf("setup só pode aparecer antes de as cartas estarem distribuídas")
	}
	raw, err := step.Payload()
	if err != nil {
		return err
	}
	var payload setupPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("setup.payload malformado: %w", err)
	}
	if len(payload.Hands) != NSeats {
		return fmt.Errorf("setup distribuiu %d mãos (esperado %d)", len(payload.Hands), NSeats)
	}
	hands := make([][]Card, NSeats)
	total := 0
	for seat, tokens := range payload.Hands {
		hand := make([]Card, 0, len(tokens))
		for _, token := range tokens {
			card, err := ParseCard(token)
			if err != nil {
				return fmt.Errorf("seat %d: %w", seat, err)
			}
			hand = append(hand, card)
		}
		hands[seat] = hand
		total += len(hand)
	}
	if total != 52 {
		return fmt.Errorf("as mãos têm %d cartas (esperado 52)", total)
	}
	if len(cardSet(hands)) != 52 {
		return fmt.Errorf("as mãos contêm cartas repetidas")
	}

	if payload.Auction != nil {
		return t.setupAuctionDeal(payload, hands)
	}
	contract := Contract(payload.Contract)
	if !negativeContracts[contract] && !maoContracts[contract] {
		return fmt.Errorf("setup.payload.contract desconhecido: %q", payload.Contract)
	}
	var trump *Suit
	if payload.Trump != nil && *payload.Trump != "" {
		suit := Suit(strings.ToUpper(*payload.Trump))
		switch suit {
		case Clubs, Diamonds, Hearts, Spades:
		default:
			return fmt.Errorf("setup.payload.trump inválido: %q", *payload.Trump)
		}
		if !negativeContracts[contract] && contract != FestaUp {
			return fmt.Errorf("trunfo só pode ser declarado numa festa para cima (contrato %s)", contract)
		}
		if negativeContracts[contract] {
			return fmt.Errorf("mão negativa %s não declara trunfo", contract)
		}
		trump = &suit
	}

	leader := 0
	if payload.Leader != nil {
		leader = *payload.Leader
	}
	if leader < 0 || leader >= NSeats {
		return fmt.Errorf("setup.payload.leader fora do tabuleiro: %d", leader)
	}

	t.Hands = hands
	t.Contract = contract
	t.Trump = trump
	t.Leader = leader
	return nil
}

// setupAuctionDeal deals the hands of a live-auction setup: no contract yet,
// no trunfo yet (the buyer declares it after the close).
func (t *Table) setupAuctionDeal(payload setupPayload, hands [][]Card) error {
	if payload.Contract != "" {
		return fmt.Errorf("setup não pode declarar 'contract' e 'auction' em simultâneo")
	}
	leader := 0
	if payload.Leader != nil {
		leader = *payload.Leader
	}
	if leader < 0 || leader >= NSeats {
		return fmt.Errorf("setup.payload.leader fora do tabuleiro: %d", leader)
	}
	if err := t.SetupAuction(payload.Auction.Beneficiado, payload.Trump); err != nil {
		return err
	}
	t.Hands = hands
	t.Leader = leader
	return nil
}

func cardSet(hands [][]Card) map[string]bool {
	seen := map[string]bool{}
	for _, hand := range hands {
		for _, card := range hand {
			seen[card.String()] = true
		}
	}
	return seen
}

// TurnSeat is the seat that owes the next card in the trick in play.
func (t *Table) TurnSeat() int { return (t.Leader + len(t.Plays)) % NSeats }

// LegalMoves lists the cards a seat may play right now (the rule probe).
func (t *Table) LegalMoves(seat int) ([]Card, error) {
	if len(t.Hands) == 0 {
		return nil, fmt.Errorf("estado sem cartas distribuídas")
	}
	if t.Settled {
		return nil, fmt.Errorf("a mão já foi pontuada; nada mais pode ser jogado")
	}
	if seat < 0 || seat >= NSeats {
		return nil, fmt.Errorf("seat %d fora do tabuleiro (0..%d)", seat, NSeats-1)
	}
	hand := t.Hands[seat]
	var mask uint64
	for _, card := range hand {
		mask |= astraBit(card)
	}
	led := 4
	if len(t.Plays) > 0 {
		led = suitOrderIndex(t.Plays[0].Suit)
	}
	legalMask := trickLegalMask(mask, led, t.Contract)
	if t.Contract == NoKingOfHearts && led != 4 && legalMask == astraBit(KingOfHearts) && mask&astraBit(KingOfHearts) != 0 && mask&(orlaSuitMask<<(13*led)) == 0 {
		return []Card{KingOfHearts}, nil
	}
	mask = legalMask
	candidates := make([]Card, 0, len(hand))
	for _, card := range hand {
		if mask&astraBit(card) != 0 {
			candidates = append(candidates, card)
		}
	}
	return candidates, nil
}

func holdsKingOfHearts(hand []Card) bool {
	for _, card := range hand {
		if card == KingOfHearts {
			return true
		}
	}
	return false
}

// AssertLegal checks the fixture's card is legal (and its legal set, if given).
func (t *Table) AssertLegal(step plugin.Step) error {
	seat, card, err := t.seatAndCard(step)
	if err != nil {
		return err
	}
	legal, err := t.LegalMoves(seat)
	if err != nil {
		return err
	}
	if !containsCard(legal, card) {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			fmt.Sprintf("seat %d: %s deveria ser legal", seat, card),
			"legal", fmt.Sprintf("illegal; oracle=%s", tokens(legal)))
	}
	if raw, ok := step.Field("legal_cards"); ok {
		var tokensIn []string
		if err := json.Unmarshal(raw, &tokensIn); err != nil {
			return fmt.Errorf("legal_cards malformado: %w", err)
		}
		expected := make([]string, 0, len(tokensIn))
		for _, token := range tokensIn {
			parsed, err := ParseCard(token)
			if err != nil {
				return err
			}
			expected = append(expected, parsed.String())
		}
		sort.Strings(expected)
		actual := tokens(legal)
		if strings.Join(expected, ",") != strings.Join(actual, ",") {
			return plugin.NewVerdictError(nil, 0, step.Kind,
				fmt.Sprintf("conjunto de jogadas legais divergente no seat %d", seat),
				strings.Join(expected, ","), strings.Join(actual, ","))
		}
	}
	return nil
}

// AssertIllegal checks the card is rejected by the rules, not merely absent.
func (t *Table) AssertIllegal(step plugin.Step) error {
	seat, card, err := t.seatAndCard(step)
	if err != nil {
		return err
	}
	legal, err := t.LegalMoves(seat)
	if err != nil {
		return err
	}
	if containsCard(legal, card) {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			fmt.Sprintf("seat %d: %s deveria ser ilegal", seat, card),
			"illegal", fmt.Sprintf("legal; oracle=%s", tokens(legal)))
	}
	if !containsCard(t.Hands[seat], card) {
		return fmt.Errorf("seat %d não tem %s na mão: um assert_illegal deve tentar uma carta "+
			"que a regra rejeita, não uma carta que o jogador simplesmente não tem", seat, card)
	}
	return nil
}

func (t *Table) seatAndCard(step plugin.Step) (int, Card, error) {
	seat, err := step.Seat()
	if err != nil {
		return 0, Card{}, err
	}
	raw, err := step.Payload()
	if err != nil {
		return 0, Card{}, err
	}
	var payload actionPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, Card{}, fmt.Errorf("payload malformado: %w", err)
	}
	if payload.Card == "" {
		return 0, Card{}, fmt.Errorf("payload precisa de 'card'")
	}
	card, err := ParseCard(payload.Card)
	if err != nil {
		return 0, Card{}, err
	}
	return seat, card, nil
}

// Play applies a legal action by the seat whose turn it is.
func (t *Table) Play(step plugin.Step) error {
	seat, card, err := t.seatAndCard(step)
	if err != nil {
		return err
	}
	return t.playCard(seat, card)
}

// playCard is the typed engine move shared by fixture/wire Play and in-process
// simulations. Both paths check the turn, ownership and the same LegalMoves.
func (t *Table) playCard(seat int, card Card) error {
	if len(t.Hands) == 0 {
		return fmt.Errorf("estado sem cartas distribuídas")
	}
	if t.Settled {
		return fmt.Errorf("a mão já foi pontuada; nada mais pode ser jogado")
	}
	if expected := t.TurnSeat(); seat != expected {
		return plugin.NewVerdictError(nil, 0, plugin.KindPlay,
			fmt.Sprintf("seat %d jogou fora da ordem", seat),
			fmt.Sprintf("seat %d", expected), fmt.Sprintf("seat %d", seat))
	}
	if !containsCard(t.Hands[seat], card) {
		return fmt.Errorf("seat %d não tem %s na mão", seat, card)
	}
	legal, err := t.LegalMoves(seat)
	if err != nil {
		return err
	}
	if !containsCard(legal, card) {
		return plugin.NewVerdictError(nil, 0, plugin.KindPlay,
			fmt.Sprintf("jogada ilegal: %s", card),
			strings.Join(tokens(legal), ","), card.String())
	}
	t.Hands[seat] = removeCard(t.Hands[seat], card)
	t.Plays = append(t.Plays, card)
	if len(t.Plays) == NSeats {
		relative := TrickWinner(t.Plays, t.Trump)
		winner := (t.Leader + relative) % NSeats
		t.Tricks = append(t.Tricks, Trick{
			Winner: winner,
			Plays:  append([]Card(nil), t.Plays...),
		})
		t.Plays = nil
		// Rule 5: quem ganha a vaza abre a seguinte. Leader only opens the
		// first trick; from there the winner of each trick takes the lead,
		// exactly like the oracle's king.game.play_hand.
		t.Leader = winner
	}
	return nil
}

func removeCard(hand []Card, card Card) []Card {
	out := make([]Card, 0, len(hand))
	removed := false
	for _, c := range hand {
		if !removed && c == card {
			removed = true
			continue
		}
		out = append(out, c)
	}
	return out
}

func containsCard(cards []Card, card Card) bool {
	for _, c := range cards {
		if c == card {
			return true
		}
	}
	return false
}

func tokens(cards []Card) []string {
	out := make([]string, 0, len(cards))
	for _, card := range cards {
		out = append(out, card.String())
	}
	sort.Strings(out)
	return out
}

// ExpectTrickWinner checks the winner of the most recently completed trick.
func (t *Table) ExpectTrickWinner(step plugin.Step) error {
	if len(t.Tricks) == 0 {
		return fmt.Errorf("sem vazas concluídas para verificar")
	}
	expected, err := step.ExpectedInt()
	if err != nil {
		return err
	}
	last := t.Tricks[len(t.Tricks)-1]
	if last.Winner != expected {
		return plugin.NewVerdictError(nil, 0, step.Kind,
			fmt.Sprintf("vencedor da vaza %d", len(t.Tricks)),
			fmt.Sprintf("seat %d", expected), fmt.Sprintf("seat %d", last.Winner))
	}
	return nil
}

// ExpectScores scores the finished hand and compares the whole vector.
func (t *Table) ExpectScores(step plugin.Step) error {
	if t.Settled {
		return fmt.Errorf("a mão já foi pontuada")
	}
	if t.Contract == Frustrado {
		if err := t.CheckInvariants(); err != nil {
			return err
		}
	} else {
		if len(t.Tricks) != 13 {
			return plugin.NewVerdictError(nil, 0, step.Kind, "a mão não tem 13 vazas",
				"13 vazas", fmt.Sprintf("%d vazas", len(t.Tricks)))
		}
		for seat, hand := range t.Hands {
			if len(hand) != 0 {
				return fmt.Errorf("sobraram cartas na mão do seat %d", seat)
			}
		}
	}
	expected, err := step.ExpectedInts()
	if err != nil {
		return err
	}
	if len(expected) != NSeats {
		return fmt.Errorf("expected com %d valores (esperado %d)", len(expected), NSeats)
	}
	scores := t.Scores()
	if !equalInts(scores, expected) {
		return plugin.NewVerdictError(nil, 0, step.Kind, "pontuação divergente",
			fmt.Sprint(expected), fmt.Sprint(scores))
	}
	t.Settled = true
	return nil
}

// Scores scores the played hand per king/scoring.py.
func (t *Table) Scores() []int {
	base := trickBase(t.Contract, t.Beneficiado, t.AuctionResult)
	scores := append([]int(nil), base[:]...)
	if t.Contract == Frustrado {
		return scores
	}
	for i, trick := range t.Tricks {
		var mask uint64
		for _, card := range trick.Plays {
			bit := astraBit(card)
			// Partial tables can contain duplicates; the old scorer counted each
			// occurrence for these contracts rather than deduplicating them.
			if mask&bit != 0 && (t.Contract == NoHearts || t.Contract == NoQueens || t.Contract == NoKingsJacks) {
				scores[trick.Winner] += trickPoints(t.Contract, i, bit)
			}
			mask |= bit
		}
		scores[trick.Winner] += trickPoints(t.Contract, i, mask)
	}
	return scores
}

func countCards(cards []Card, pred func(Card) bool) int {
	n := 0
	for _, card := range cards {
		if pred(card) {
			n++
		}
	}
	return n
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TrickWinner returns the index (in play order) of the card that wins the trick.
func TrickWinner(plays []Card, trump *Suit) int {
	if len(plays) == 0 {
		return 0
	}
	ledSuit := plays[0].Suit
	if trump != nil {
		best := -1
		for i, card := range plays {
			if card.Suit == *trump && (best < 0 || rankStrength[card.Rank] > rankStrength[plays[best].Rank]) {
				best = i
			}
		}
		if best >= 0 {
			return best
		}
	}
	best := -1
	for i, card := range plays {
		if card.Suit == ledSuit && (best < 0 || rankStrength[card.Rank] > rankStrength[plays[best].Rank]) {
			best = i
		}
	}
	return best
}

// SettleLive closes a live hand after thirteen tricks or the capture of the
// last penalty card. Replay keeps using ExpectScores and CheckInvariants,
// which deliberately require a full round for oracle/corpus verification.
func (t *Table) SettleLive() error {
	if t.Settled {
		return fmt.Errorf("a mão já foi pontuada")
	}
	if err := t.checkInvariants(true); err != nil {
		return err
	}
	t.Settled = true
	return nil
}

// CheckInvariants enforces the totals for a finished oracle/replay hand.
func (t *Table) CheckInvariants() error {
	if !t.Settled {
		return nil
	}
	return t.checkInvariants(false)
}

func (t *Table) checkInvariants(live bool) error {
	if t.Contract == Frustrado {
		if !t.AuctionClosed || t.BeneficiadoChoice != "frustrado" || len(t.Tricks) != 0 || len(t.Plays) != 0 || t.AuctionResult == nil || t.AuctionResult.Buyer != nil {
			return fmt.Errorf("frustrado exige fecho sem comprador e sem vazas")
		}
		return nil
	}
	expected, ok := NegativeTotals[t.Contract]
	if !ok {
		if !maoContracts[t.Contract] {
			return fmt.Errorf("contrato desconhecido: %q", t.Contract)
		}
		expected = MaoTotal
	}
	total := 0
	for _, score := range t.Scores() {
		total += score
	}
	if total != expected {
		return fmt.Errorf("total pontuado %d != invariante %d do contrato %s",
			total, expected, t.Contract)
	}
	if len(t.Plays) != 0 {
		return fmt.Errorf("vaza incompleta no fim da mão")
	}
	if live && len(t.Tricks) < 13 && t.PenaltiesExhausted() {
		return nil
	}
	if len(t.Tricks) != 13 {
		return fmt.Errorf("%d vazas concluídas (esperado 13)", len(t.Tricks))
	}
	if len(cardSet(t.Hands)) != 0 {
		return fmt.Errorf("cartas fora das vazas no fim da mão")
	}
	return nil
}
