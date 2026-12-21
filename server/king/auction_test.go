// Unit tests of the Go port of king/auction.py: the ladder, the outranking and
// *prefer* rules, passes that lock a seat out, and the settle that names the
// owner/buyer.  These are the pieces the corpus replay leans on, so they are
// pinned down directly against the oracle's documented numbers.
package king

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"cardmaster-local/server/plugin"
)

// TestLadderMatchesTheOracle pins the ladder order and the point values.
func TestLadderMatchesTheOracle(t *testing.T) {
	want := []string{"1+", "2+", "3+", "1-", "4+", "5+", "6+", "2-", "7+", "8+", "3-", "9+", "10+", "11+", "12+", "13+"}
	if len(Ladder) != len(want) {
		t.Fatalf("escada com %d degraus (esperado %d)", len(Ladder), len(want))
	}
	for i, token := range want {
		if got := Ladder[i].String(); got != token {
			t.Errorf("degrau %d: %s (esperado %s)", i, got, token)
		}
		bid, err := ParseBid(token)
		if err != nil {
			t.Fatalf("ParseBid(%q): %v", token, err)
		}
		if bid != Ladder[i] {
			t.Errorf("ParseBid(%q) = %v (esperado %v)", token, bid, Ladder[i])
		}
	}
	for _, bid := range Ladder {
		wantPoints := 25 * bid.Tricks
		if bid.Direction == Down {
			wantPoints = 75 * bid.Tricks
		}
		if bid.Points() != wantPoints {
			t.Errorf("%s vale %d pts (esperado %d)", bid, bid.Points(), wantPoints)
		}
	}
	if MaxBid.String() != "13+" {
		t.Errorf("MAX_BID = %s", MaxBid)
	}
}

// TestOutranksAndPrefer checks the two rules the ladder probes lean on.
func TestOutranksAndPrefer(t *testing.T) {
	up3, _ := ParseBid("3+")
	down1, _ := ParseBid("1-")
	sixUp, _ := ParseBid("6+")
	down2, _ := ParseBid("2-")
	fiveUp, _ := ParseBid("5+")
	nineUp, _ := ParseBid("9+")
	threeDown, _ := ParseBid("3-")

	// Strict points outrank: 3+ (75 pts) and 1- (75 pts) have equal points
	if Outranks(down1, up3) {
		t.Errorf("1− não deve outrankar 3+ (mesmos 75 pts)")
	}
	if Outranks(up3, down1) {
		t.Errorf("3+ não pode outrankar 1− (mesmos 75 pts)")
	}
	if Outranks(sixUp, sixUp) {
		t.Errorf("igualar o degrau corrente não é outranking")
	}
	// 6+ (150 pts) and 2- (150 pts) have equal points, so canPrefer is TRUE
	if !CanPrefer(sixUp, down2) {
		t.Errorf("6+ prefere 2− (mesmos 150 pts)")
	}
	if !CanPrefer(down2, sixUp) {
		t.Errorf("2− prefere 6+ (mesmos 150 pts)")
	}
	// 5+ (125 pts) does not equal 2- (150 pts)
	if CanPrefer(fiveUp, down2) {
		t.Errorf("5+ (125 pts) não prefere 2− (150 pts)")
	}
	// 3- (225 pts) and 9+ (225 pts) are a tie pair
	if !CanPrefer(threeDown, nineUp) {
		t.Errorf("3− prefere 9+ (mesmos 225 pts)")
	}
	if !CanPrefer(nineUp, threeDown) {
		t.Errorf("9+ prefere 3− (mesmos 225 pts)")
	}
}

// TestParseBidRejectsOffLadderTokens checks loud rejection of bad bid codes.
func TestParseBidRejectsOffLadderTokens(t *testing.T) {
	for _, token := range []string{"", "0+", "3x", "8", "22", "+", "1--", "1 +"} {
		if _, err := ParseBid(token); err == nil {
			t.Errorf("ParseBid(%q) deveria falhar", token)
		}
	}
	// 9+ is now on the ladder (K-RULES-1.1)
	bid, err := ParseBid("9+")
	if err != nil || bid.String() != "9+" {
		t.Errorf("ParseBid(\"9+\") = %v, %v (esperado 9+)", bid, err)
	}
	// The ASCII-only bid-token law: U+2212 is NOT a sign the parser accepts.
	if _, err := ParseBid("2\u2212"); err == nil {
		t.Errorf("ParseBid(\"2\u2212\") deveria falhar (a escada é ASCII: '+' ou '-')")
	}
}

// TestPassLocksSeatOut mirrors pass_locks_out=True in the oracle.
func TestPassLocksSeatOut(t *testing.T) {
	auction := NewAuction(0)
	if got, want := auction.Current(), 1; got != want {
		t.Fatalf("primeiro falante: %d (esperado %d)", got, want)
	}
	two, _ := ParseBid("2+")
	if err := auction.Place(1, two); err != nil {
		t.Fatalf("lance inicial: %v", err)
	}
	if err := auction.PassBid(2); err != nil {
		t.Fatalf("pass: %v", err)
	}
	if auction.IsActive(2) {
		t.Errorf("o seat 2 passou e continua ativo")
	}
	six, _ := ParseBid("6+")
	if auction.BidAccepted(2, six) {
		t.Errorf("o seat 2 bloqueado não pode ofertar 6+")
	}
	if err := auction.Place(2, six); err == nil {
		t.Errorf("Place de um seat bloqueado deveria falhar")
	}
	if auction.Closed() {
		t.Errorf("ainda restam dois ativos: o leilão não fechou")
	}
	if got := auction.Current(); got != 3 {
		t.Errorf("próximo falante: %d (esperado 3)", got)
	}
	if err := auction.PassBid(3); err != nil {
		t.Fatalf("pass do seat 3: %v", err)
	}
	if !auction.Closed() {
		t.Errorf("com um ativo o leilão tem de fechar")
	}
	if got := auction.Current(); got != -1 {
		t.Errorf("leilão fechado: Current() = %d (esperado -1)", got)
	}
	result, err := auction.Settle(0, true, false)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if result.Owner != 1 || result.Buyer == nil || *result.Buyer != 1 {
		t.Errorf("fecho: owner=%d buyer=%v (esperado 1/1)", result.Owner, result.Buyer)
	}
	if result.Bid == nil || result.Bid.String() != "2+" {
		t.Errorf("fecho com lance %v (esperado 2+)", result.Bid)
	}
}

// TestSettleWithoutBidsKeepsTheHand checks the frustrated auction.
func TestSettleWithoutBidsKeepsTheHand(t *testing.T) {
	auction := NewAuction(2)
	for _, seat := range []int{3, 0, 1} {
		if err := auction.PassBid(seat); err != nil {
			t.Fatalf("pass do seat %d: %v", seat, err)
		}
	}
	if _, err := auction.Settle(2, true, false); err == nil {
		t.Errorf("settle(accept) sem ofertas deveria falhar")
	}
	result, err := auction.Settle(2, false, false)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if result.Owner != 2 || result.Buyer != nil || result.Bid != nil {
		t.Errorf("leilão frustrado: %+v (esperado beneficiado 2 sem comprador)", result)
	}
}

// TestPreferNeedsEarlierSpeaker pins the speaker-order half of the rule.
func TestPreferNeedsEarlierSpeaker(t *testing.T) {
	auction := NewAuction(0)
	sixUp, _ := ParseBid("6+")
	sevenUp, _ := ParseBid("7+")
	// Valid sequence: seat 1 bids 6+, seat 2 bids 7+ (outranks), seat 3 tries to prefer (illegal),
	// seat 1 prefers 7+ to equalize with itself (same bid, same points).
	for _, step := range []struct {
		seat int
		bid  Bid
	}{{1, sixUp}, {2, sevenUp}} {
		if err := auction.Place(step.seat, step.bid); err != nil {
			t.Fatalf("lance %s do seat %d: %v", step.bid, step.seat, err)
		}
	}
	// Seat 3 is posterior to 2, so cannot prefer even with same points
	if auction.BidAccepted(3, sevenUp) {
		t.Errorf("o seat 3 falou depois do líder: não pode preferir 7+")
	}
	// Seat 1 is anterior to 2, and 7+ has same points (175) as 7+ (identical bid)
	if !auction.BidAccepted(1, sevenUp) {
		t.Errorf("o seat 1 falou antes do líder: pode preferir 7+")
	}
	// 5+ (125 pts) does not equal 7+ (175 pts)
	if auction.BidAccepted(1, mustBid(t, "5+")) {
		t.Errorf("5+ não tem o mesmo valor do 7+ corrente")
	}
	// Seat 1 can prefer 7+ to equalize with itself (same bid)
	if err := auction.Place(1, sevenUp); err != nil {
		t.Fatalf("aplicar a preferência: %v", err)
	}
	if auction.Leader == nil || *auction.Leader != 1 {
		t.Errorf("o líder deveria passar a ser o seat 1")
	}
}

// TestEightPlusGateKills3Minus tests the 8+ nulos gate: 3- is illegal after 8+.
func TestEightPlusGateKills3Minus(t *testing.T) {
	auction := NewAuction(0)
	eightUp, _ := ParseBid("8+")
	threeDown, _ := ParseBid("3-")
	nineUp, _ := ParseBid("9+")
	sevenUp, _ := ParseBid("7+")

	// 8+ sets the gate
	if err := auction.Place(1, eightUp); err != nil {
		t.Fatalf("8+ should be accepted: %v", err)
	}
	if !auction.EightPlusOffered {
		t.Errorf("EightPlusOffered should be true after 8+")
	}
	// 3- is now illegal for everyone after 8+ was offered
	if auction.BidAccepted(2, threeDown) {
		t.Errorf("3- should be rejected after 8+ was offered")
	}
	if err := auction.Place(2, threeDown); err == nil {
		t.Errorf("Place of 3- after 8+ should fail")
	}
	// 9+ is still legal (climb after 8+)
	if !auction.BidAccepted(2, nineUp) {
		t.Errorf("9+ should be accepted after 8+")
	}
	if err := auction.Place(2, nineUp); err != nil {
		t.Fatalf("9+ should be accepted after 8+: %v", err)
	}
	// 7+ then 3- is legal (3- before any 8+)
	auction2 := NewAuction(0)
	if err := auction2.Place(1, sevenUp); err != nil {
		t.Fatalf("7+ should be accepted: %v", err)
	}
	// 3- outranks 7+ (225 > 175), so it's legal
	if !auction2.BidAccepted(2, threeDown) {
		t.Errorf("3- should be accepted after 7+ (outranks by points)")
	}
	if err := auction2.Place(2, threeDown); err != nil {
		t.Fatalf("3- after 7+ should be accepted: %v", err)
	}
}

// TestAcceptAfterEightPlusStillLegal: after an 8+ is offered (gate set), ACCEPTING
// the best bid remains legal. (A real positive RETAKE is pinned by
// TestRetakePositiveAllowedAfterEightPlus; the name used to claim retake while
// asserting accept — fixed per gate #47 item 4.)
func TestAcceptAfterEightPlusStillLegal(t *testing.T) {
	auction := NewAuction(0)
	eightUp, _ := ParseBid("8+")
	nineUp, _ := ParseBid("9+")

	// 8+ sets the gate
	if err := auction.Place(1, eightUp); err != nil {
		t.Fatalf("8+ should be accepted: %v", err)
	}
	// 9+ is still legal
	if err := auction.Place(2, nineUp); err != nil {
		t.Fatalf("9+ should be accepted after 8+: %v", err)
	}
	// Pass twice to close the auction (seat 3 passes, then seat 1 passes)
	if err := auction.PassBid(3); err != nil {
		t.Fatalf("pass should work: %v", err)
	}
	if err := auction.PassBid(1); err != nil {
		t.Fatalf("pass should work: %v", err)
	}
	if !auction.Closed() {
		t.Errorf("auction should be closed after passes")
	}
	// Settle with accept=true (accept the bid) should still work
	result, err := auction.Settle(0, true, false)
	if err != nil {
		t.Fatalf("settle(accept) should work after 8+: %v", err)
	}
	if result.Owner != 2 || result.Buyer == nil || *result.Buyer != 2 {
		t.Errorf("fecho: owner=%d buyer=%v (esperado 2/2)", result.Owner, result.Buyer)
	}
	if result.Bid == nil || result.Bid.String() != "9+" {
		t.Errorf("fecho com lance %v (esperado 9+)", result.Bid)
	}
}

// TestRetakeNulosForbiddenAfterEightPlus tests that nulos choice is forbidden after 8+.
func TestRetakeNulosForbiddenAfterEightPlus(t *testing.T) {
	auction := NewAuction(0)
	eightUp, _ := ParseBid("8+")
	nineUp, _ := ParseBid("9+")

	// 8+ sets the gate
	if err := auction.Place(1, eightUp); err != nil {
		t.Fatalf("8+ should be accepted: %v", err)
	}
	// 9+ is still legal
	if err := auction.Place(2, nineUp); err != nil {
		t.Fatalf("9+ should be accepted after 8+: %v", err)
	}
	// Pass twice to close the auction (seat 3 passes, then seat 1 passes)
	if err := auction.PassBid(3); err != nil {
		t.Fatalf("pass should work: %v", err)
	}
	if err := auction.PassBid(1); err != nil {
		t.Fatalf("pass should work: %v", err)
	}
	if !auction.Closed() {
		t.Errorf("auction should be closed after passes")
	}
	exhaustAuctionOffers(t, auction)
	// Settle with accept=false (beneficiado retake) and nulos=true should raise error
	_, err := auction.Settle(0, false, true)
	if err == nil {
		t.Errorf("settle(accept=false, nulos=true) should fail after 8+ (dono cannot go to nulos)")
	}
	if !strings.Contains(err.Error(), "não pode ir para nulos após 8+") {
		t.Errorf("error should mention nulos gate: %v", err)
	}
}

// TestRetakePositiveAllowedAfterEightPlus tests that positive retake is allowed after 8+.
func TestRetakePositiveAllowedAfterEightPlus(t *testing.T) {
	auction := NewAuction(0)
	eightUp, _ := ParseBid("8+")
	nineUp, _ := ParseBid("9+")

	// 8+ sets the gate
	if err := auction.Place(1, eightUp); err != nil {
		t.Fatalf("8+ should be accepted: %v", err)
	}
	// 9+ is still legal
	if err := auction.Place(2, nineUp); err != nil {
		t.Fatalf("9+ should be accepted after 8+: %v", err)
	}
	// Pass twice to close the auction (seat 3 passes, then seat 1 passes)
	if err := auction.PassBid(3); err != nil {
		t.Fatalf("pass should work: %v", err)
	}
	if err := auction.PassBid(1); err != nil {
		t.Fatalf("pass should work: %v", err)
	}
	if !auction.Closed() {
		t.Errorf("auction should be closed after passes")
	}
	exhaustAuctionOffers(t, auction)
	// Settle with accept=false (beneficiado retake) and nulos=false should work (positive retake)
	result, err := auction.Settle(0, false, false)
	if err != nil {
		t.Fatalf("settle(accept=false, nulos=false) should work after 8+: %v", err)
	}
	if result.Owner != 0 || result.Buyer != nil || result.Bid != nil {
		t.Errorf("fecho: owner=%d buyer=%v bid=%v (esperado dono 0 sem comprador)", result.Owner, result.Buyer, result.Bid)
	}
}

// Test3MinusNeverSetsGate tests that 3- does NOT set the 8+ gate.
func Test3MinusNeverSetsGate(t *testing.T) {
	auction := NewAuction(0)
	threeDown, _ := ParseBid("3-")
	tenUp, _ := ParseBid("10+")

	// 3- does NOT set the gate
	if err := auction.Place(1, threeDown); err != nil {
		t.Fatalf("3- should be accepted: %v", err)
	}
	if auction.EightPlusOffered {
		t.Errorf("EightPlusOffered should be false after 3-")
	}
	// 10+ is still legal after 3-
	if !auction.BidAccepted(2, tenUp) {
		t.Errorf("10+ should be accepted after 3-")
	}
	if err := auction.Place(2, tenUp); err != nil {
		t.Fatalf("10+ after 3- should be accepted: %v", err)
	}
	// Now 3- is illegal (after 10+ which is >= 8+)
	if auction.BidAccepted(3, threeDown) {
		t.Errorf("3- should be rejected after 10+")
	}
}

// TestRetakeLegalWithoutEightPlus tests that retake+nulos is legal when no 8+ was offered.
func TestRetakeLegalWithoutEightPlus(t *testing.T) {
	auction := NewAuction(0)
	threeUp, _ := ParseBid("3+")
	fourUp, _ := ParseBid("4+")

	// 3+ then 4+ (no 8+)
	if err := auction.Place(1, threeUp); err != nil {
		t.Fatalf("3+ should be accepted: %v", err)
	}
	if err := auction.Place(2, fourUp); err != nil {
		t.Fatalf("4+ should be accepted: %v", err)
	}
	// Pass twice to close the auction
	if err := auction.PassBid(3); err != nil {
		t.Fatalf("pass should work: %v", err)
	}
	if err := auction.PassBid(1); err != nil {
		t.Fatalf("pass should work: %v", err)
	}
	if !auction.Closed() {
		t.Errorf("auction should be closed after passes")
	}
	exhaustAuctionOffers(t, auction)
	// Settle with accept=false (beneficiado retake) and nulos=true should work (no 8+ offered)
	result, err := auction.Settle(0, false, true)
	if err != nil {
		t.Fatalf("settle(accept=false, nulos=true) should work without 8+: %v", err)
	}
	if result.Owner != 0 || result.Buyer != nil || result.Bid != nil {
		t.Errorf("fecho: owner=%d buyer=%v bid=%v (esperado dono 0 sem comprador)", result.Owner, result.Buyer, result.Bid)
	}
}

func mustBid(t *testing.T, token string) Bid {
	t.Helper()
	bid, err := ParseBid(token)
	if err != nil {
		t.Fatalf("ParseBid(%q): %v", token, err)
	}
	return bid
}

// TestTableAuctionToTrump drives the Table through a whole auction: bids, a
// locked-out pass, the close and the buyer's trunfo declaration.
func TestTableAuctionToTrump(t *testing.T) {
	table := &Table{}
	if err := table.SetupAuction(0, nil); err != nil {
		t.Fatalf("abrir leilão: %v", err)
	}
	steps := []struct {
		kind  string
		seat  int
		token string
	}{
		{"bid", 1, "1+"},
		{"bid", 2, "2+"},
		{"bid_pass", 3, ""},
		{"bid", 1, "4+"},
		{"bid_pass", 2, ""},
	}
	for _, step := range steps {
		pluginStep := mustStep(t, step.kind, step.seat,
			`{"bid":"`+step.token+`"}`)
		if err := table.Apply(pluginStep); err != nil {
			t.Fatalf("%s seat %d %s: %v", step.kind, step.seat, step.token, err)
		}
	}
	if table.AuctionClosed {
		t.Fatalf("o leilão ainda não fechou")
	}
	closed := mustStep(t, "expect_auction_closed", 0, `{"owner":1,"buyer":1,"bid":"4+"}`)
	if err := table.Apply(closed); err != nil {
		t.Fatalf("fecho: %v", err)
	}
	if table.Contract != FestaUp {
		t.Errorf("contrato após um 4+ vendido: %s (esperado %s)", table.Contract, FestaUp)
	}
	trump := mustStep(t, "set_trump", 1, `{"trump":"D"}`)
	if err := table.Apply(trump); err != nil {
		t.Fatalf("set_trump: %v", err)
	}
	if table.Trump == nil || *table.Trump != Diamonds {
		t.Errorf("trunfo: %v (esperado D)", table.Trump)
	}
	if table.Contract != FestaUp {
		t.Errorf("contrato com trunfo declarado: %s", table.Contract)
	}
	// A second declaration, and any bid after the close, are refused.
	if err := table.Apply(trump); err == nil || !strings.Contains(err.Error(), "já foi declarado") {
		t.Errorf("segunda declaração de trunfo: %v", err)
	}
	if err := table.Apply(mustStep(t, "bid", 2, `{"bid":"5+"}`)); err == nil {
		t.Errorf("lance depois do fecho deveria falhar")
	}
}

// TestTableNulosAuctionKeepsTrumpNull checks an N- close: contract festa_down,
// no trump, and the beneficiado declares it.
func TestTableNulosAuctionKeepsTrumpNull(t *testing.T) {
	table := &Table{}
	if err := table.SetupAuction(0, nil); err != nil {
		t.Fatalf("abrir leilão: %v", err)
	}
	for _, step := range []struct {
		kind  string
		seat  int
		token string
	}{
		{"bid", 1, "1-"},
		{"bid", 2, "2-"},
		{"bid_pass", 3, ""},
		{"bid_pass", 1, ""},
	} {
		pluginStep := mustStep(t, step.kind, step.seat, `{"bid":"`+step.token+`"}`)
		if err := table.Apply(pluginStep); err != nil {
			t.Fatalf("%s seat %d %s: %v", step.kind, step.seat, step.token, err)
		}
	}
	if err := table.Apply(mustStep(t, "expect_auction_closed", 0,
		`{"owner":2,"buyer":2,"bid":"2-"}`)); err != nil {
		t.Fatalf("fecho: %v", err)
	}
	if table.Contract != FestaDown {
		t.Errorf("contrato de um 2− vendido: %s (esperado %s)", table.Contract, FestaDown)
	}
	if err := table.Apply(mustStep(t, "set_trump", 2, `{"trump":null}`)); err != nil {
		t.Fatalf("set_trump nulo: %v", err)
	}
	if table.Trump != nil {
		t.Errorf("nulos com trunfo %v", *table.Trump)
	}
	if err := table.Apply(mustStep(t, "set_trump", 2, `{"trump":"H"}`)); err == nil {
		t.Errorf("redeclarar trunfo num 2− deveria falhar")
	}
}

// mustStep builds one plugin.Step by hand (kind + seat + payload/expected),
// the way the fixture reader would have produced it.
func mustStep(t *testing.T, kind string, seat int, raw string) plugin.Step {
	t.Helper()
	fields := map[string]json.RawMessage{
		"kind": json.RawMessage(`"` + kind + `"`),
	}
	if kind != "expect_auction_closed" {
		fields["seat"] = json.RawMessage(strconv.Itoa(seat))
	}
	switch kind {
	case "expect_auction_closed":
		fields["expected"] = json.RawMessage(raw)
	default:
		fields["payload"] = json.RawMessage(raw)
	}
	return plugin.Step{Kind: plugin.StepKind(kind), Fields: fields}
}

// signedPrefix is the eleven-rung prefix of the K-RULES-1.1 ladder, ending at
// 3- (225 pts) — the rungs the pre-amendment rules signed off.  The Go Ladder
// deliberately continues with 9+..13+, so these pins walk the prefix by token
// instead of assuming it is the whole ladder.
var signedPrefix = []string{"1+", "2+", "3+", "1-", "4+", "5+", "6+", "2-", "7+", "8+", "3-"}

// TestOutrankIsStrictlyGreaterAbsolutePoints pins the outrank law: a bid
// outranks the current one iff it is worth STRICTLY MORE ABSOLUTE POINTS
// (N+ = 25N, N- = 75N).  Ladder position is irrelevant — the old
// LadderPos(bid) > LadderPos(current) comparison let equal-point rungs
// re-tie each other forever (gate #33).
func TestOutrankIsStrictlyGreaterAbsolutePoints(t *testing.T) {
	cases := []struct {
		bid, current string
		want         bool
		why          string
	}{
		{"1-", "3+", false, "1- (75) nunca vence 3+ (75): mesmos pontos absolutos"},
		{"3+", "1-", false, "3+ (75) nunca vence 1- (75): a igualdade nunca outranka"},
		{"2-", "6+", false, "2- (150) nunca vence 6+ (150): o par de empate não se cobre"},
		{"6+", "2-", false, "6+ (150) nunca vence 2- (150)"},
		{"4+", "1-", true, "4+ (100) cobre 1- (75): pontos estritos, posição na escada irrelevante"},
		{"4+", "3+", true, "4+ (100) cobre 3+ (75)"},
		{"1-", "2+", true, "1- (75) cobre 2+ (50): um degrau mais abaixo na lista, mas +25 pts"},
		{"3-", "9+", false, "3- (225) e 9+ (225) são um par de empate: ninguém cobre ninguém"},
		{"3-", "8+", true, "3- (225) cobre 8+ (200)"},
		{"3+", "3+", false, "reafirmar o próprio degrau não é outranking"},
	}
	for _, c := range cases {
		bid, current := mustBid(t, c.bid), mustBid(t, c.current)
		if got := Outranks(bid, current); got != c.want {
			t.Errorf("Outranks(%s, %s) = %v (esperado %v): %s",
				bid, current, got, c.want, c.why)
		}
	}
	// The points themselves, straight from the oracle's arithmetic.
	for _, c := range []struct {
		token string
		want  int
	}{{"3+", 75}, {"1-", 75}, {"4+", 100}, {"6+", 150}, {"2-", 150}, {"8+", 200}, {"3-", 225}, {"9+", 225}, {"13+", 325}} {
		if got := mustBid(t, c.token).Points(); got != c.want {
			t.Errorf("%s vale %d pts (esperado %d)", c.token, got, c.want)
		}
	}
}

// TestThreeMinusIsTopRungOfTheSignedLadder pins the rung the pre-amendment
// rules signed off: 3- is the top of the SIGNED prefix, outranking 8+ by
// absolute points (225 > 200) and outranked by nothing in that prefix.  Under
// amendment K-RULES-1.1 the ladder keeps running past 3- (9+..13+), so MaxBid
// is 13+ (325 pts) and 3- shares 225 pts with 9+ — the pin states both, so a
// future edit that shrinks the ladder back to ten rungs fails here loudly.
func TestThreeMinusIsTopRungOfTheSignedLadder(t *testing.T) {
	if len(Ladder) < len(signedPrefix) {
		t.Fatalf("escada com %d degraus (esperado pelo menos %d)", len(Ladder), len(signedPrefix))
	}
	for i, token := range signedPrefix {
		if got := Ladder[i].String(); got != token {
			t.Fatalf("degrau %d da escada assinada: %s (esperado %s)", i, got, token)
		}
	}
	threeDown, eightUp, nineUp := mustBid(t, "3-"), mustBid(t, "8+"), mustBid(t, "9+")
	if threeDown.Points() != 225 || eightUp.Points() != 200 {
		t.Fatalf("pontos: 3-=%d 8+=%d (esperado 225/200)", threeDown.Points(), eightUp.Points())
	}
	if !Outranks(threeDown, eightUp) {
		t.Errorf("3- tem de outrankar 8+ (225 > 200): é o topo da escada assinada")
	}
	if Outranks(eightUp, threeDown) {
		t.Errorf("8+ não pode outrankar 3- (200 < 225)")
	}
	// Nothing in the signed prefix outranks 3-, and 3- outranks all of them.
	for _, token := range signedPrefix[:len(signedPrefix)-1] {
		bid := mustBid(t, token)
		if !Outranks(threeDown, bid) {
			t.Errorf("3- deveria outrankar %s (%d pts)", token, bid.Points())
		}
		if Outranks(bid, threeDown) {
			t.Errorf("%s (%d pts) não deveria outrankar 3-", token, bid.Points())
		}
	}
	// K-RULES-1.1: 3- is a TIE pair with 9+ (225 pts each), so it is no longer
	// the top of the whole ladder — MaxBid is the 13+ rung the amendment added.
	if threeDown.Points() != nineUp.Points() || Outranks(threeDown, nineUp) || Outranks(nineUp, threeDown) {
		t.Errorf("3- e 9+ são um par de empate a 225 pts: ninguém cobre ninguém")
	}
	if MaxBid != mustBid(t, "13+") || MaxBid.Points() != 325 {
		t.Errorf("MAX_BID = %s (%d pts) (esperado 13+ = 325 pts, o topo da escada K-RULES-1.1)",
			MaxBid, MaxBid.Points())
	}
	for _, rung := range Ladder {
		if Outranks(rung, MaxBid) {
			t.Errorf("%s (%d pts) não deveria outrankar MAX_BID %s", rung, rung.Points(), MaxBid)
		}
	}
}

// TestPreferenceIdenticalBidEarlierSpeaker pins the speaker-order half of the
// preference rule (K-RULES-1.1 clause 3, gate #43 item f): a bidder STRICTLY
// earlier than the current leader may EQUAL the best bid (same POINTS — the
// tie pairs 3+/1-, 6+/2-, 3-/9+), a LATER speaker may never equal it, and the
// leader never re-asserts their own bid.  Mirrors the corpus fixtures
// auction_prefer_bid_legal / auction_prefer_bid_illegal.
func TestPreferenceIdenticalBidEarlierSpeaker(t *testing.T) {
	twoDown, sixUp := mustBid(t, "2-"), mustBid(t, "6+")
	if twoDown.Points() != sixUp.Points() || twoDown == sixUp {
		t.Fatalf("pressuposto partido: 2- e 6+ deveriam ser um par de empate (150 pts) não-idêntico")
	}
	// Equal-point rungs never OUTRANK each other: preference is the only door.
	if Outranks(sixUp, twoDown) || Outranks(twoDown, sixUp) {
		t.Errorf("6+ (150) e 2- (150) não se cobrem por pontos estritos")
	}

	// A LATER speaker may never equal the best, identical or not
	// (auction_prefer_bid_illegal: seat 1 opens 6+, seat 2 spoke after him).
	later := NewAuction(0) // speaking order 1, 2, 3
	if err := later.Place(1, sixUp); err != nil {
		t.Fatalf("lance inicial 6+ do seat 1: %v", err)
	}
	if later.BidAccepted(2, twoDown) {
		t.Errorf("seat 2 falou DEPOIS do líder: 6+ sobre 2- (mesmos 150 pts) tem de ser ilegal")
	}
	if err := later.Place(2, twoDown); err == nil {
		t.Errorf("Place(2, 2-) sobre 6+ (falante posterior) deveria falhar")
	}
	if err := later.Place(2, mustBid(t, "7+")); err != nil {
		t.Fatalf("7+ do seat 2 cobre 6+ (175 > 150): %v", err)
	}
	if later.BidAccepted(3, mustBid(t, "7+")) {
		t.Errorf("seat 3 falou depois do líder: igualar o 7+ idêntico tem de ser ilegal")
	}
	if err := later.Place(3, mustBid(t, "7+")); err == nil {
		t.Errorf("Place(3, 7+) deveria falhar: preferência é só para falante anterior")
	}

	// An EARLIER speaker may equal the current best by the twin rung of the
	// tie pair (auction_prefer_bid_legal: 3+ abre, 6+ cobre, seat 1 prefere 2-).
	earlier := NewAuction(0)
	if err := earlier.Place(1, mustBid(t, "3+")); err != nil {
		t.Fatalf("3+ do seat 1: %v", err)
	}
	if err := earlier.Place(2, sixUp); err != nil {
		t.Fatalf("6+ do seat 2 cobre 3+ (150 > 75): %v", err)
	}
	if err := earlier.PassBid(3); err != nil {
		t.Fatalf("pass do seat 3: %v", err)
	}
	if !earlier.BidAccepted(1, twoDown) {
		t.Errorf("seat 1 falou antes do líder: 2- (150) deveria poder preferir o 6+ (150) corrente")
	}
	if err := earlier.Place(1, twoDown); err != nil {
		t.Fatalf("aplicar a preferência 2- do seat 1: %v", err)
	}
	if earlier.Leader == nil || *earlier.Leader != 1 {
		t.Errorf("líder após a preferência: %v (esperado 1)", earlier.Leader)
	}
	if earlier.Best == nil || earlier.Best.String() != "2-" {
		t.Errorf("melhor lance após a preferência: %s (esperado 2-)", bidToken(earlier.Best))
	}
	// The seat that just lost the lead is now BEHIND the leader (1), so it may
	// not re-equal the 2- it is now chasing.
	if earlier.BidAccepted(2, sixUp) {
		t.Errorf("seat 2 falou depois do líder (1): não pode reigualar com 6+ (150)")
	}

	// The leader never re-asserts their own bid (gate #43 item f).
	leader := NewAuction(0)
	if err := leader.Place(2, mustBid(t, "7+")); err != nil {
		t.Fatalf("7+ do seat 2: %v", err)
	}
	if leader.BidAccepted(2, mustBid(t, "7+")) {
		t.Errorf("o líder (seat 2) nunca reafirma o próprio 7+")
	}
	if err := leader.Place(2, mustBid(t, "7+")); err == nil {
		t.Errorf("Place(2, 7+) repetido pelo próprio líder deveria falhar")
	}
	// Preference equals the CURRENT best points only: 2- (150) cannot equal a
	// 7+ (175) best, even for the earliest speaker.
	if leader.BidAccepted(1, twoDown) {
		t.Errorf("2- (150) não pode preferir contra 7+ (175): a preferência iguala o lance CORRENTE")
	}
	if !leader.BidAccepted(1, mustBid(t, "8+")) {
		t.Errorf("seat 1 (anterior ao líder) deveria poder cobrir 7+ com 8+ (200 > 175)")
	}
}

// TestPassLocksOutAndClosedIsAtMostOneActive mirrors king/auction.py line for
// line: pass_bid adds to `passed` when pass_locks_out, `active` keeps the
// speaking order, and closure requires zero actives or one standing bidder.
func TestPassLocksOutAndClosedIsAtMostOneActive(t *testing.T) {
	auction := NewAuction(0)
	if !auction.PassLocksOut {
		t.Fatalf("o King joga com pass_locks_out=True")
	}
	if got, want := auction.Active(), []int{1, 2, 3}; !equalInts(got, want) {
		t.Fatalf("ativos iniciais %v (esperado %v)", got, want)
	}
	if auction.Closed() {
		t.Errorf("com 3 ativos o leilão não está fechado")
	}
	threeDown := mustBid(t, "3-")
	if err := auction.Place(1, threeDown); err != nil {
		t.Fatalf("3- do seat 1: %v", err)
	}
	if err := auction.PassBid(2); err != nil {
		t.Fatalf("pass do seat 2: %v", err)
	}
	if auction.IsActive(2) {
		t.Errorf("pass bloqueia o seat: 2 continua ativo")
	}
	if got, want := auction.Active(), []int{1, 3}; !equalInts(got, want) {
		t.Errorf("ativos após o pass: %v (esperado %v)", got, want)
	}
	if auction.Closed() {
		t.Errorf("com 2 ativos closed tem de ser False")
	}
	if got := auction.Current(); got != 3 {
		t.Errorf("próximo falante: %d (esperado 3)", got)
	}
	// A locked-out seat can neither bid nor pass again.
	if auction.BidAccepted(2, mustBid(t, "13+")) {
		t.Errorf("seat 2 bloqueado não pode voltar a ofertar")
	}
	if err := auction.PassBid(2); err == nil {
		t.Errorf("pass repetido de um seat bloqueado deveria falhar")
	}
	if err := auction.PassBid(3); err != nil {
		t.Fatalf("pass do seat 3: %v", err)
	}
	if !auction.Closed() {
		t.Errorf("com 1 ativo closed tem de ser True")
	}
	if got := auction.Current(); got != -1 {
		t.Errorf("leilão fechado: Current() = %d (esperado -1)", got)
	}
	// Zero actives is still closed (the all-pass auction).
	empty := NewAuction(0)
	for _, seat := range []int{1, 2, 3} {
		if err := empty.PassBid(seat); err != nil {
			t.Fatalf("pass do seat %d: %v", seat, err)
		}
	}
	if len(empty.Active()) != 0 || !empty.Closed() {
		t.Errorf("0 ativos: closed tem de ser True (ativos=%v)", empty.Active())
	}
}

// TestBidlessAuctionWaitsForEveryOpponent guards the final bidder's turn.
func TestBidlessAuctionWaitsForEveryOpponent(t *testing.T) {
	a := NewAuction(0)
	for _, seat := range []int{1, 2} {
		if err := a.PassBid(seat); err != nil {
			t.Fatal(err)
		}
	}
	if a.Closed() || a.Current() != 3 || a.Best != nil {
		t.Fatalf("two bidless passes skipped bidder: closed=%v current=%d", a.Closed(), a.Current())
	}
	if err := a.PassBid(3); err != nil {
		t.Fatal(err)
	}
	if !a.Closed() || a.Current() != -1 || a.Best != nil {
		t.Fatal("three passes must close bidless")
	}

	last := NewAuction(0)
	for _, seat := range []int{1, 2} {
		if err := last.PassBid(seat); err != nil {
			t.Fatal(err)
		}
	}
	if err := last.Place(3, mustBid(t, "1+")); err != nil {
		t.Fatalf("last opponent cannot bid: %v", err)
	}
	if !last.Closed() || last.Leader == nil || *last.Leader != 3 {
		t.Fatal("last opponent's bid must reach beneficiary negotiation")
	}

	b := NewAuction(0)
	if err := b.Place(1, mustBid(t, "1+")); err != nil {
		t.Fatal(err)
	}
	for _, seat := range []int{2, 3} {
		if err := b.PassBid(seat); err != nil {
			t.Fatal(err)
		}
	}
	if !b.Closed() || b.Best == nil {
		t.Fatal("standing bid must close with one active bidder")
	}
}

// TestLadderTokensAreTheExactAsciiRungs pins the eleven signed rungs to their
// exact ASCII tokens, in order, both directions: Ladder[i].String() renders
// them and ParseBid accepts them.  The sign is ASCII '+'/'-' only — U+2212 and
// any other dash are rejected (mirrors the Python corpus's
// test_auction_bid_tokens_are_ascii_ladder_codes).
func TestLadderTokensAreTheExactAsciiRungs(t *testing.T) {
	want := []string{"1+", "2+", "3+", "1-", "4+", "5+", "6+", "2-", "7+", "8+", "3-"}
	for i, token := range want {
		if i >= len(Ladder) {
			t.Fatalf("escada tem %d degraus: falta o degrau %d (%s)", len(Ladder), i, token)
		}
		if got := Ladder[i].String(); got != token {
			t.Errorf("degrau %d renderiza %q (esperado %q)", i, got, token)
		}
		bid, err := ParseBid(token)
		if err != nil {
			t.Errorf("ParseBid(%q): %v", token, err)
			continue
		}
		if bid != Ladder[i] {
			t.Errorf("ParseBid(%q) = %v (esperado %v)", token, bid, Ladder[i])
		}
		if len(token) != 2 || (token[1] != '+' && token[1] != '-') {
			t.Errorf("token %q fora da linguagem ASCII da escada", token)
		}
	}
	// The amendment's tail rungs, pinned so the prefix test above cannot pass
	// on a ladder that was truncated back to ten rungs.
	tail := []string{"9+", "10+", "11+", "12+", "13+"}
	if len(Ladder) != len(want)+len(tail) {
		t.Fatalf("escada com %d degraus (esperado %d)", len(Ladder), len(want)+len(tail))
	}
	for i, token := range tail {
		if got := Ladder[len(want)+i].String(); got != token {
			t.Errorf("degrau %d: %s (esperado %s)", len(want)+i, got, token)
		}
	}
	// Off-ladder and non-ASCII spellings are rejected, never silently mapped.
	for _, bad := range []string{"0+", "14+", "4-", "5-", "1", "+", "3\u2212", "3x", "3 +", "3-+"} {
		if bid, err := ParseBid(bad); err == nil {
			t.Errorf("ParseBid(%q) aceitou %v (esperado rejeição)", bad, bid)
		}
	}
}

// TestBotOutranksCurrentIsStrictPoints re-verifies bot.go's outranksCurrent
// against the strict-points law it used to approximate with ladder position:
// equal-point rungs (3+/1-, 6+/2-, 3-/9+) never outrank, a lower-listed rung
// with more points does (1- over 2+), and an open auction accepts any rung.
// Corpus evidence: every auction fixture replays through the same
// king.Outranks law outranksCurrent delegates to (see
// tests/test_king_auction_corpus.py and server/auction_test.go).
func TestBotOutranksCurrentIsStrictPoints(t *testing.T) {
	view := func(current string) map[string]any {
		return map[string]any{"auction": map[string]any{"current_bid": current}}
	}
	cases := []struct {
		bid, current string
		want         bool
	}{
		{"1-", "3+", false},
		{"3+", "1-", false},
		{"2-", "6+", false},
		{"6+", "2-", false},
		{"3-", "9+", false},
		{"4+", "1-", true},
		{"1-", "2+", true},
		{"3-", "8+", true},
		{"3+", "3+", false},
	}
	for _, c := range cases {
		if got := outranksCurrent(view(c.current), mustBid(t, c.bid)); got != c.want {
			t.Errorf("bot.outranksCurrent(%s sobre %s) = %v (esperado %v)",
				c.bid, c.current, got, c.want)
		}
	}
	// An open auction (no current bid) and an unparseable current bid are
	// outranked by any legal rung.
	for _, current := range []string{"", "lixo"} {
		if !outranksCurrent(view(current), mustBid(t, "1+")) {
			t.Errorf("current_bid=%q: qualquer degrau legal deveria cobrir", current)
		}
	}
	if !outranksCurrent(map[string]any{}, mustBid(t, "1+")) {
		t.Errorf("sem a chave auction: o leilão está aberto, 1+ deveria cobrir")
	}
	// The bot never bids a preference rung: with only equal-point rungs left
	// above it, h0 passes instead of re-tying forever (termination, gate #33).
	bot := &botPlayer{tier: botTierH0}
	action, err := bot.decideAuction(view("6+"), map[string]any{
		"bid":  []any{"2-", "6+"},
		"pass": true,
	})
	if err != nil {
		t.Fatalf("decidir com apenas rungs de preferência: %v", err)
	}
	if pass, _ := action["pass"].(bool); !pass {
		t.Errorf("ação do bot: %v (esperado pass: nunca reatar um par de empate)", action)
	}
}
