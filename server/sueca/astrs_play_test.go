package sueca

import (
	"encoding/json"
	"math/bits"
	"math/rand"
	"os"
	"strings"
	"testing"
)

func astrsLowRuffTable(t testing.TB) *Table {
	t.Helper()
	var fixture struct {
		Tricks    [][]string `json:"tricks"`
		Remaining []string   `json:"remaining"`
	}
	raw, err := os.ReadFile("testdata/astrs/low_ruff.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	leads := []int{3, 3, 2, 3, 3, 3, 0, 2, 0}
	var hands [4][]Card
	for i, trick := range fixture.Tricks {
		for j, token := range trick {
			c, e := ParseCard(token)
			if e != nil {
				t.Fatal(e)
			}
			seat := (leads[i] - j + 4) % 4
			hands[seat] = append(hands[seat], c)
		}
	}
	for seat, tokens := range fixture.Remaining {
		for _, token := range strings.Fields(tokens) {
			c, e := ParseCard(token)
			if e != nil {
				t.Fatal(e)
			}
			hands[seat] = append(hands[seat], c)
		}
	}
	var deck []Card
	for _, seat := range []int{3, 2, 1, 0} {
		deck = append(deck, hands[seat]...)
	}
	table, _ := NewTable(0)
	table.Risks = [2]int{2, 2}
	if err = table.StartHand(deck); err != nil {
		t.Fatal(err)
	}
	for _, trick := range fixture.Tricks {
		for _, token := range trick {
			c, _ := ParseCard(token)
			if err = table.Play(table.Turn, c); err != nil {
				t.Fatalf("play %s: %v", token, err)
			}
		}
	}
	return table
}

func TestASTRSLowRuffClosesAt91(t *testing.T) {
	table := astrsLowRuffTable(t)
	if table.Turn != 1 {
		t.Fatalf("turn %d", table.Turn)
	}
	view, err := BotView(table, 1, "playing")
	if err != nil {
		t.Fatal(err)
	}
	player, err := NewBotProvider().NewBot(BotTierASTRS, 211)
	if err != nil {
		t.Fatal(err)
	}
	move, err := player.Decide(view, astrsTestLegal(t, table))
	if err != nil {
		t.Fatal(err)
	}
	if move["play"] != "2S" {
		t.Fatalf("got %v", move)
	}
	for _, tc := range []struct {
		first, second string
		points        int
	}{{"2S", "AS", 91}, {"AS", "2S", 70}} {
		copy := cloneASTRSTable(table)
		first, _ := ParseCard(tc.first)
		if err := copy.Play(copy.Turn, first); err != nil {
			t.Fatal(err)
		}
		for copy.HandResult() == nil {
			var card Card
			if copy.Turn == 1 {
				card, _ = ParseCard(tc.second)
			} else {
				choices, _ := copy.LegalMoves(copy.Turn)
				card = choices[0]
			}
			if err := copy.Play(copy.Turn, card); err != nil {
				t.Fatal(err)
			}
		}
		if got := copy.HandResult().TeamPoints[1]; got != tc.points {
			t.Fatalf("%s: %d", tc.first, got)
		}
	}
}

func TestASTRSMenuPermutation(t *testing.T) {
	table := astrsLowRuffTable(t)
	view, _ := BotView(table, table.Turn, "playing")
	legal := astrsTestLegal(t, table)
	player, _ := NewBotProvider().NewBot(BotTierASTRS, 42)
	a, err := player.Decide(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	menu := legal["play"].([]any)
	menu[0], menu[1] = menu[1], menu[0]
	b, err := player.Decide(view, legal)
	if err != nil {
		t.Fatal(err)
	}
	if a["play"] != b["play"] {
		t.Fatalf("%v != %v", a, b)
	}
	if _, err = player.Decide(map[string]any{}, legal); err == nil {
		t.Fatal("invalid view accepted")
	}
}

func TestASTRSActorLocalInvariance(t *testing.T) {
	table := astrsLowRuffTable(t)
	s := testASTRSState(table)
	a := astrsProject(&s)
	s.hand[0], s.hand[2] = s.hand[2], s.hand[0]
	if a != astrsProject(&s) {
		t.Fatal("private cards leaked into actor projection")
	}
	legal := legalMask(a.hand, a.table[0]/10)
	if chooseASTRSLocal(a, legal, 12) != chooseASTRSLocal(astrsProject(&s), legal, 12) {
		t.Fatal("hidden deal changed decision")
	}
}

func TestASTRSLocalAllocs(t *testing.T) {
	three, _ := astrsCard("3C")
	ace, _ := astrsCard("AC")
	low, _ := astrsCard("2C")
	a := astrsActor{seat: 2, lead: 3, n: 1, trump: 3, turned: 40,
		hand: (uint64(1) << ace) | (uint64(1) << low), played: uint64(1) << three}
	a.table[0] = three
	for _, n := range []uint8{0, 1} {
		a.n = n
		allocs := testing.AllocsPerRun(100, func() {
			chooseASTRSLocal(a, a.hand, 0)
		})
		if allocs != 0 {
			t.Fatalf("n=%d: %v allocations", n, allocs)
		}
	}
}

func TestASTRSFirstTrickFollowAndRuff(t *testing.T) {
	three, _ := astrsCard("3C")
	ace, _ := astrsCard("AC")
	low, _ := astrsCard("2C")
	trump, _ := astrsCard("AS")
	a := astrsActor{seat: 2, lead: 3, n: 1, best: 0, trump: trump / 10, turned: 40,
		hand: (uint64(1) << ace) | (uint64(1) << low), played: uint64(1) << three}
	a.table[0] = three
	if astrsThreat(a, ace, a.seat) {
		t.Fatal("unproved void must not allow a ruff")
	}
	if got := chooseASTRSLocal(a, a.hand, 0); got != ace {
		t.Fatalf("failed to win first trick: %s", astrsCardAt(got))
	}
	// Even with all other trumps accounted for, the void dealer's exposed
	// trump is a playable ruff, not an unknown card owned by another seat.
	a.dealer, a.turned = 1, trump
	a.void[1] = 1 << (three / 10)
	a.played |= (uint64(0x3ff) << (10 * a.trump)) &^ (uint64(1) << trump)
	if !astrsThreat(a, ace, a.seat) {
		t.Fatal("missed void dealer's exposed trump")
	}
	a.void[1] = 0
	if astrsThreat(a, ace, a.seat) {
		t.Fatal("dealer must follow suit before ruffing")
	}
	seven, _ := astrsCard("7C")
	a.hand = (uint64(1) << seven) | (uint64(1) << low)
	a.played |= uint64(1) << ace
	if astrsThreat(a, seven, a.seat) {
		t.Fatal("unproved void must not threaten the master seven")
	}
	a.void[1] = 1 << (three / 10)
	if !astrsThreat(a, seven, a.seat) {
		t.Fatal("void dealer's trump must threaten the seven")
	}
	if got := chooseASTRSLocal(a, a.hand, 0); got != low {
		t.Fatalf("exposed seven to known ruff: %s", astrsCardAt(got))
	}
}

func TestASTRSThreatStillCountsLegalFollowSuit(t *testing.T) {
	three, _ := astrsCard("3C")
	seven, _ := astrsCard("7C")
	ace, _ := astrsCard("AC")
	a := astrsActor{seat: 2, lead: 3, n: 1, trump: 3, turned: 40,
		hand: uint64(1) << seven, played: uint64(1) << three}
	a.table[0] = three
	// An unproved void rules out speculative ruffs, not a higher club.
	if !astrsThreat(a, seven, a.seat) {
		t.Fatal("missed an unseen higher card that can follow suit")
	}
	a.played |= uint64(1) << ace
	if astrsThreat(a, seven, a.seat) {
		t.Fatal("counted an unseen trump without evidence of a club void")
	}
}

func TestASTRSRuffThreatRequiresRemainingTrump(t *testing.T) {
	three, _ := astrsCard("3C")
	ace, _ := astrsCard("AC")
	a := astrsActor{seat: 2, lead: 3, n: 1, trump: 3, turned: 40,
		hand: uint64(1) << ace, played: uint64(1) << three}
	a.table[0] = three
	a.void[1] = (1 << (three / 10)) | (1 << a.trump)
	if astrsThreat(a, ace, a.seat) {
		t.Fatal("opponent void in trump cannot ruff")
	}
	a.void[1] &^= 1 << a.trump
	if !astrsThreat(a, ace, a.seat) {
		t.Fatal("opponent void in clubs may ruff with an unseen trump")
	}
}

func TestASTRSRuffThreatRespectsTurnOrderAndExposedOwner(t *testing.T) {
	three, _ := astrsCard("3C")
	ace, _ := astrsCard("AC")
	trump, _ := astrsCard("AS")
	clubVoid := uint8(1 << (three / 10))
	base := astrsActor{seat: 2, lead: 3, n: 1, trump: trump / 10, turned: 40,
		hand:   uint64(1) << ace,
		played: (uint64(1) << three) | ((uint64(0x3ff) << (10 * (trump / 10))) &^ (uint64(1) << trump))}
	base.table[0] = three
	for _, tc := range []struct {
		name   string
		dealer uint8
		turned uint8
		void   [4]uint8
		want   bool
	}{
		{"unknown trump, no void", 1, 40, [4]uint8{}, false},
		{"unknown trump, opponent void", 1, 40, [4]uint8{1: clubVoid}, true},
		{"unknown trump, partner void", 1, 40, [4]uint8{0: clubVoid}, false},
		{"exposed trump, void dealer", 1, trump, [4]uint8{1: clubVoid}, true},
		{"exposed trump, dealer must follow", 1, trump, [4]uint8{}, false},
		{"exposed trump held by partner", 0, trump, [4]uint8{1: clubVoid}, false},
		{"opponent void in both suits", 1, 40, [4]uint8{1: clubVoid | 1<<(trump/10)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := base
			a.dealer, a.turned, a.void = tc.dealer, tc.turned, tc.void
			if got := astrsThreat(a, ace, a.seat); got != tc.want {
				t.Fatalf("threat = %v, want %v", got, tc.want)
			}
		})
	}

	// A void opponent who has already played cannot ruff this trick.
	heart, _ := astrsCard("2H")
	base.seat, base.n = 1, 2
	base.table[1] = heart
	base.played |= uint64(1) << heart
	base.void[2] = clubVoid
	if astrsThreat(base, ace, base.seat) {
		t.Fatal("already-played opponent cannot ruff")
	}
	base.void[0] = clubVoid
	if !astrsThreat(base, ace, base.seat) {
		t.Fatal("remaining void opponent can ruff")
	}
}

func TestASTRSPartnerSafeWinner(t *testing.T) {
	ace, _ := astrsCard("AC")
	king, _ := astrsCard("KC")
	low, _ := astrsCard("2C")
	other, _ := astrsCard("3C")
	seven, _ := astrsCard("7C")
	a := astrsActor{seat: 1, lead: 3, n: 2, best: 0, trump: 3, turned: 40,
		hand: (uint64(1) << ace) | (uint64(1) << low), played: (uint64(1) << king) | (uint64(1) << other) | (uint64(1) << seven)}
	a.table[0], a.table[1] = king, other
	// The ace in our hand makes partner's king a known master.
	if got := chooseASTRSLocal(a, a.hand, 0); got != low {
		t.Fatalf("overtook partner's safe winner: %s", astrsCardAt(got))
	}
}

func TestASTRSFeedsPartnerWithoutOvertaking(t *testing.T) {
	seven, _ := astrsCard("7C")
	ace, _ := astrsCard("AC")
	king, _ := astrsCard("KC")
	low, _ := astrsCard("2C")
	other, _ := astrsCard("3C")
	a := astrsActor{seat: 1, lead: 3, n: 2, best: 0, trump: 3, turned: 40, pot: 10,
		pts: [2]uint8{30, 30}, won: [2]uint8{1, 1},
		hand:   (uint64(1) << ace) | (uint64(1) << king) | (uint64(1) << low),
		played: (uint64(1) << seven) | (uint64(1) << other)}
	a.table[0], a.table[1] = seven, other
	if got := chooseASTRSLocal(a, a.hand, 0); got != king {
		t.Fatalf("failed to feed partner safely while preserving the ace: %s", astrsCardAt(got))
	}
}

func TestASTRSPreservesMasterOnPartnerWinner(t *testing.T) {
	clubAce, _ := astrsCard("AC")
	clubLow, _ := astrsCard("2C")
	heartAce, _ := astrsCard("AH")
	heartSeven, _ := astrsCard("7H")
	heartLow, _ := astrsCard("2H")
	discard, _ := astrsCard("2D")
	a := astrsActor{seat: 1, lead: 3, n: 2, best: 0, trump: 3, turned: 40,
		pot: 11, pts: [2]uint8{33, 33}, won: [2]uint8{1, 1},
		played: (uint64(1) << clubAce) | (uint64(1) << clubLow)}
	a.table[0], a.table[1] = clubAce, clubLow
	for _, master := range []uint8{heartAce, heartSeven} {
		a.hand = (uint64(1) << master) | (uint64(1) << heartLow) | (uint64(1) << discard)
		if master == heartSeven {
			a.played |= uint64(1) << heartAce
		}
		got := chooseASTRSLocal(a, legalMask(a.hand, clubAce/10), 0)
		if got == master {
			t.Fatalf("discarded master %s on partner's safe ace", astrsCardAt(master))
		}
	}
	// Taking the winning risk now is worth cashing a future master.
	a.hand = (uint64(1) << heartAce) | (uint64(1) << discard)
	a.played &^= uint64(1) << heartAce
	a.pts[1], a.risks[1] = 44, 3
	if got := chooseASTRSLocal(a, a.hand, 0); got != heartAce {
		t.Fatalf("failed to feed for the match: %s", astrsCardAt(got))
	}
}

func TestASTRSDrawsMasterTrumpWithMajority(t *testing.T) {
	ace, _ := astrsCard("AS")
	seven, _ := astrsCard("7S")
	clubLow, _ := astrsCard("2C")
	clubAce, _ := astrsCard("AC")
	two, _ := astrsCard("2S")
	three, _ := astrsCard("3S")
	four, _ := astrsCard("4S")
	five, _ := astrsCard("5S")
	six, _ := astrsCard("6S")
	a := astrsActor{seat: 0, dealer: 1, trump: ace / 10, turned: two,
		hand: (uint64(1) << ace) | (uint64(1) << seven) | (uint64(1) << three) | (uint64(1) << four) | (uint64(1) << five) | (uint64(1) << six) | (uint64(1) << clubLow)}
	if got := chooseASTRSLocal(a, a.hand, 0); got != ace {
		t.Fatalf("failed to draw with master and majority with turned card outstanding: %s", astrsCardAt(got))
	}
	// Do not automatically spend the trump ace before a safe side master.
	withSideMaster := a
	withSideMaster.hand &^= uint64(1) << clubLow
	withSideMaster.hand |= uint64(1) << clubAce
	if got := chooseASTRSLocal(withSideMaster, withSideMaster.hand, 0); got != clubAce {
		t.Fatalf("ignored safe side master: %s", astrsCardAt(got))
	}
	// Drawing should still work after the turned card has been played.
	afterTurned := a
	afterTurned.turned = 40
	afterTurned.played |= uint64(1) << two
	if got := chooseASTRSLocal(afterTurned, afterTurned.hand, 0); got != ace {
		t.Fatalf("failed to draw after the turned card was played: %s", astrsCardAt(got))
	}
	// There is no reason to draw if both opponents are known void in trump.
	afterTurned.void[1], afterTurned.void[3] = 1<<a.trump, 1<<a.trump
	if got := chooseASTRSLocal(afterTurned, afterTurned.hand, 0); got == ace {
		t.Fatalf("drew trumps held only by partner: %s", astrsCardAt(got))
	}
	// Protect partner's exposed seven instead of drawing it into the ace.
	partnerSeven := a
	partnerSeven.dealer, partnerSeven.turned = 2, seven
	partnerSeven.hand &^= uint64(1) << seven
	partnerSeven.hand |= uint64(1) << two
	if got := chooseASTRSLocal(partnerSeven, partnerSeven.hand, 0); got == ace {
		t.Fatalf("drew partner's exposed seven: %s", astrsCardAt(got))
	}
	// Equal numbers out, or an unseen master, do not justify drawing.
	a.hand &^= uint64(1) << six
	if got := chooseASTRSLocal(a, a.hand, 0); got == ace {
		t.Fatalf("drew without strict majority: %s", astrsCardAt(got))
	}
	a.hand |= uint64(1) << six
	a.hand &^= uint64(1) << ace
	if got := chooseASTRSLocal(a, a.hand, 0); got == seven {
		t.Fatalf("drew without master: %s", astrsCardAt(got))
	}
}

func TestASTRSFinalTrickFeedsSideMaster(t *testing.T) {
	clubAce, _ := astrsCard("AC")
	clubLow, _ := astrsCard("2C")
	heartAce, _ := astrsCard("AH")
	heartSeven, _ := astrsCard("7H")
	diamondKing, _ := astrsCard("KD")
	for _, master := range []uint8{heartAce, heartSeven} {
		a := astrsActor{seat: 1, lead: 3, n: 2, best: 0, trump: 3, turned: 40,
			pot: 11, pts: [2]uint8{33, 33}, won: [2]uint8{3, 4},
			hand:   (uint64(1) << master) | (uint64(1) << diamondKing),
			played: (uint64(1) << clubAce) | (uint64(1) << clubLow)}
		if master == heartSeven {
			a.played |= uint64(1) << heartAce
		}
		a.table[0], a.table[1] = clubAce, clubLow
		if got := chooseASTRSLocal(a, a.hand, 0); got != diamondKing {
			t.Fatalf("failed to preserve early side master %s: %s", astrsCardAt(master), astrsCardAt(got))
		}
		for _, won := range [][2]uint8{{4, 4}, {4, 5}} {
			a.won = won
			if got := chooseASTRSLocal(a, a.hand, 0); got != master {
				t.Fatalf("failed to feed side master %s after %v tricks: %s", astrsCardAt(master), won, astrsCardAt(got))
			}
		}
		// A known fourth-seat ruff makes the same trick unsafe to smear.
		a.won = [2]uint8{4, 4}
		a.void[0] = 1 << (clubAce / 10)
		if got := chooseASTRSLocal(a, a.hand, 0); got == master {
			t.Fatalf("fed side master %s to a threatened trick", astrsCardAt(master))
		}
	}
}

func TestASTRSDoesNotRuffSafePartner(t *testing.T) {
	ace, _ := astrsCard("AC")
	club, _ := astrsCard("2C")
	trump, _ := astrsCard("AS")
	discard, _ := astrsCard("2D")
	a := astrsActor{seat: 1, lead: 3, n: 2, best: 0, trump: trump / 10, turned: 40,
		hand: (uint64(1) << trump) | (uint64(1) << discard), played: (uint64(1) << ace) | (uint64(1) << club)}
	a.table[0], a.table[1] = ace, club
	if astrsThreat(a, ace, 3) {
		t.Fatal("unproved void must not threaten partner's ace")
	}
	if got := chooseASTRSLocal(a, legalMask(a.hand, ace/10), 0); got != discard {
		t.Fatalf("ruffed partner's safe ace: %s", astrsCardAt(got))
	}
}

func TestASTRSLeadAndLosingDiscard(t *testing.T) {
	seven, _ := astrsCard("7C")
	low, _ := astrsCard("2C")
	a := astrsActor{seat: 0, trump: 3, turned: 40, hand: (uint64(1) << seven) | (uint64(1) << low)}
	if got := chooseASTRSLocal(a, a.hand, 0); got != low {
		t.Fatalf("led an unguarded seven: %s", astrsCardAt(got))
	}
	// The last player cannot win this non-trump trick. Keep the point card.
	ace, _ := astrsCard("AH")
	h2, _ := astrsCard("2H")
	h4, _ := astrsCard("4H")
	a = astrsActor{seat: 0, lead: 3, n: 3, best: 0, trump: 3, turned: 40,
		hand:   (uint64(1) << seven) | (uint64(1) << low),
		played: (uint64(1) << ace) | (uint64(1) << h2) | (uint64(1) << h4)}
	a.table[0], a.table[1], a.table[2] = ace, h2, h4
	if got := chooseASTRSLocal(a, a.hand, 0); got != low {
		t.Fatalf("discarded a seven on a lost trick: %s", astrsCardAt(got))
	}
}

func TestASTRSWinWithCheapestSafeCard(t *testing.T) {
	two, _ := astrsCard("2C")
	three, _ := astrsCard("3C")
	four, _ := astrsCard("4C")
	king, _ := astrsCard("KC")
	ace, _ := astrsCard("AC")
	a := astrsActor{seat: 0, lead: 3, n: 3, best: 2, trump: 3, turned: 40,
		pts: [2]uint8{30, 30}, won: [2]uint8{1, 1},
		hand:   (uint64(1) << king) | (uint64(1) << ace),
		played: (uint64(1) << two) | (uint64(1) << three) | (uint64(1) << four)}
	a.table[0], a.table[1], a.table[2] = two, three, four
	// The fourth player can safely win with the king and keep the ace.
	if got := chooseASTRSLocal(a, a.hand, 0); got != king {
		t.Fatalf("used master when a cheaper card wins: %s", astrsCardAt(got))
	}
	// If the extra points clinch the match, take them immediately.
	a.pts[0], a.risks[0] = 52, 3
	if got := chooseASTRSLocal(a, a.hand, 0); got != ace {
		t.Fatalf("failed to win the match: %s", astrsCardAt(got))
	}
	// Before the last seat, the unseen seven can still beat the king.
	a.seat, a.n, a.best, a.pts[0], a.risks[0] = 2, 1, 0, 30, 0
	a.played = uint64(1) << two
	if got := chooseASTRSLocal(a, a.hand, 0); got != ace {
		t.Fatalf("used a threatened cheaper winner: %s", astrsCardAt(got))
	}
}

func TestASTRSLosingDiscardPreservesTrumpControl(t *testing.T) {
	heartTwo, _ := astrsCard("2H")
	heartFour, _ := astrsCard("4H")
	trumpAce, _ := astrsCard("AS")
	trumpLow, _ := astrsCard("2S")
	clubJack, _ := astrsCard("JC")
	clubSeven, _ := astrsCard("7C")
	clubLow, _ := astrsCard("2C")
	a := astrsActor{seat: 0, lead: 3, n: 3, best: 2, trump: 3, turned: 40, pot: 11,
		played: (uint64(1) << heartTwo) | (uint64(1) << heartFour) | (uint64(1) << trumpAce)}
	a.table[0], a.table[1], a.table[2] = heartTwo, heartFour, trumpAce
	a.hand = (uint64(1) << trumpLow) | (uint64(1) << clubJack)
	if got := chooseASTRSLocal(a, a.hand, 0); got != clubJack {
		t.Fatalf("discarded a useful trump instead of an exposed jack: %s", astrsCardAt(got))
	}
	a.hand = (uint64(1) << trumpLow) | (uint64(1) << clubSeven) | (uint64(1) << clubLow)
	if got := chooseASTRSLocal(a, a.hand, 0); got != clubLow {
		t.Fatalf("failed to preserve trump and guarded seven: %s", astrsCardAt(got))
	}
}

func TestASTRSLosingDiscardHigherCardIsNotLowerGuard(t *testing.T) {
	ace, _ := astrsCard("AH")
	h2, _ := astrsCard("2H")
	h4, _ := astrsCard("4H")
	jc, _ := astrsCard("JC")
	jd, _ := astrsCard("JD")
	kc, _ := astrsCard("KC")
	a := astrsActor{seat: 0, lead: 3, n: 3, best: 0, trump: 3, turned: 40,
		hand:   (uint64(1) << jc) | (uint64(1) << jd) | (uint64(1) << kc),
		played: (uint64(1) << ace) | (uint64(1) << h2) | (uint64(1) << h4)}
	a.table[0], a.table[1], a.table[2] = ace, h2, h4
	// KC cannot be led before JC to protect it: both jacks are exposed.
	// Equal scores use canonical card order, rather than favoring JD.
	if got := chooseASTRSLocal(a, legalMask(a.hand, ace/10), 0); got != jc {
		t.Fatalf("higher card incorrectly protected JC: %s", astrsCardAt(got))
	}
}

func TestASTRSFourthSeatRuff(t *testing.T) {
	// Partner's club ace is vulnerable to a known fourth-seat club void.
	ac, _ := astrsCard("AC")
	two, _ := astrsCard("2C")
	seven, _ := astrsCard("7C")
	low, _ := astrsCard("3C")
	a := astrsActor{seat: 1, lead: 3, n: 2, best: 0, trump: 3, turned: 40, hand: (uint64(1) << seven) | (uint64(1) << low), played: (uint64(1) << ac) | (uint64(1) << two)}
	a.table[0], a.table[1] = ac, two
	a.void[0] = 1 << (ac / 10)
	if !astrsThreat(a, ac, 3) {
		t.Fatal("missed fourth seat ruff")
	}
	got := chooseASTRSLocal(a, a.hand, 0)
	if got != low {
		t.Fatalf("fed vulnerable ace: %s", astrsCardAt(got))
	}
}

func TestASTRSRolloutPointMargin(t *testing.T) {
	low := suecaState{pts: [2]uint8{62, 58}, won: [2]uint8{5, 5}}
	high := low
	high.pts = [2]uint8{85, 35}
	if astrsHandEquity(&low) != astrsHandEquity(&high) {
		t.Fatal("fixture must stay in the same risk tier")
	}
	lowEq, l, err := astrsRollout(low, 0)
	if err != nil {
		t.Fatal(err)
	}
	highEq, h, err := astrsRollout(high, 0)
	if err != nil {
		t.Fatal(err)
	}
	if lowEq != highEq || highEq != astrsHandEquity(&high) {
		t.Fatalf("rollout equities differ from solver scale: %d, %d", lowEq, highEq)
	}
	if h-l != 46*250 {
		t.Fatalf("rollout margin = %d, want %d", h-l, 46*250)
	}
	var work astrsWork
	work.limit = 10
	if exact, ok := solve(high, -astrsWindow, astrsWindow, &work); !ok || exact != astrsHandEquity(&high) {
		t.Fatalf("solver must retain pure equity: %d, %v", exact, ok)
	}

	// The margin is signed team-zero equity; team one's larger win is negative.
	low.pts, high.pts = [2]uint8{58, 62}, [2]uint8{35, 85}
	if astrsHandEquity(&low) != astrsHandEquity(&high) {
		t.Fatal("team-one fixture must stay in the same risk tier")
	}
	lowEq, l, err = astrsRollout(low, 0)
	if err != nil {
		t.Fatal(err)
	}
	highEq, h, err = astrsRollout(high, 0)
	if err != nil {
		t.Fatal(err)
	}
	if h-l != -46*250 {
		t.Fatalf("team-one rollout margin = %d, want %d", h-l, -46*250)
	}
}

func TestASTRSBehaviorWeightsUseOnlyPublicTrickAndActorHand(t *testing.T) {
	clubTwo, _ := astrsCard("2C")
	clubThree, _ := astrsCard("3C")
	clubAce, _ := astrsCard("AC")
	diamondTwo, _ := astrsCard("2D")
	diamondThree, _ := astrsCard("3D")
	heartThree, _ := astrsCard("3H")
	o := astrsObs{lead: 3, n: 1, trump: 3, turned: 40, played: uint64(1) << clubTwo}
	o.table[0] = clubTwo
	var hands [4]uint64
	hands[3] = uint64(1) << diamondTwo
	beforeObs, beforeHands := o, hands
	if got := astrsBehaviorWeight(&o, hands); got != 72 {
		t.Fatalf("matching play weight = %d, want 72", got)
	}
	if o != beforeObs || hands != beforeHands {
		t.Fatal("weighting mutated public observation or sampled hands")
	}
	// A different, unseen player's hand must not change the actor's prediction.
	hands[0] = uint64(1) << clubAce
	if got := astrsBehaviorWeight(&o, hands); got != 72 {
		t.Fatalf("unobserved hand changed weight: %d", got)
	}
	// This actor would lead the ace instead, so the observation is not boosted.
	hands[0] = 0
	hands[3] = uint64(1) << clubAce
	if got := astrsBehaviorWeight(&o, hands); got != 64 {
		t.Fatalf("mismatching play weight = %d, want 64", got)
	}
	// Equivalent zero-point ranks are deliberately grouped by suit and points.
	o.table[0], o.played = clubThree, uint64(1)<<clubThree
	hands[3] = uint64(1) << clubTwo
	if got := astrsBehaviorWeight(&o, hands); got != 72 {
		t.Fatalf("equivalent zero-point play weight = %d, want 72", got)
	}
	// Reconstruct both plays, including a void inferred by the second play.
	o.n, o.table[0], o.table[1] = 2, clubTwo, diamondTwo
	o.played = (uint64(1) << clubTwo) | (uint64(1) << diamondTwo)
	o.void[2] = 1 << (clubTwo / 10)
	hands = [4]uint64{2: uint64(1) << diamondThree, 3: uint64(1) << heartThree}
	if got := astrsBehaviorWeight(&o, hands); got != 81 {
		t.Fatalf("two matching plays weight = %d, want 81", got)
	}
}

func TestASTRSBehaviorWeightsFollowSampledWorlds(t *testing.T) {
	const seed = 211
	table, _ := NewTable(0)
	if err := table.StartHand(ShuffledDeck(rand.New(rand.NewSource(seed)))); err != nil {
		t.Fatal(err)
	}
	moves, err := table.LegalMoves(table.Turn)
	if err != nil {
		t.Fatal(err)
	}
	if err := table.Play(table.Turn, moves[0]); err != nil {
		t.Fatal(err)
	}
	view, err := BotView(table, table.Turn, "playing")
	if err != nil {
		t.Fatal(err)
	}
	o, err := parseASTRS(view, astrsTestLegal(t, table))
	if err != nil {
		t.Fatal(err)
	}
	if o.n != 1 || bits.OnesCount64(o.menu) < 2 {
		t.Fatal("fixture needs a public play and multiple choices")
	}
	var belief astrsBelief
	if err := buildASTRSBelief(&o, &belief); err != nil {
		t.Fatal(err)
	}
	var automatic, manual astrsWork
	manual.softWeights = true
	rng := astrsRNG(astrsDecisionSeed(&o, seed))
	var varied bool
	for i := 0; i < 256; i++ {
		hands := belief.unrank(rng.below(belief.count))
		rng.Uint64() // rollout style advances the same stream
		manual.weights[i] = astrsBehaviorWeight(&o, hands)
		if manual.weights[i] != manual.weights[0] {
			varied = true
		}
	}
	if !varied || !astrsWeightGuard(manual.weights[:]) {
		t.Fatal("fixture needs varied, nonconcentrated weights")
	}
	want, err := chooseASTRS(&o, &belief, &manual, seed)
	if err != nil {
		t.Fatal(err)
	}
	got, err := chooseASTRS(&o, &belief, &automatic, seed)
	if err != nil {
		t.Fatal(err)
	}
	if got != want || automatic.policyRows != manual.policyRows || automatic.ddComplete != manual.ddComplete {
		t.Fatalf("automatic weights are not paired with the sampled worlds: got %s, want %s", astrsCardAt(got), astrsCardAt(want))
	}
}

func TestASTRSCorrectionKeepsPointTieBreak(t *testing.T) {
	clubTwo, _ := astrsCard("2C")
	clubAce, _ := astrsCard("AC")
	clubThree, _ := astrsCard("3C")
	heartAce, _ := astrsCard("AH")
	diamondTwo, _ := astrsCard("2D")
	heartFour, _ := astrsCard("4H")
	heartFive, _ := astrsCard("5H")
	trumpTwo, _ := astrsCard("2S")
	hands := [4]uint64{(uint64(1) << heartAce) | (uint64(1) << diamondTwo), uint64(1) << heartFive, uint64(1) << heartFour, uint64(1) << trumpTwo}
	o := astrsObs{you: 0, turn: 0, lead: 3, n: 3, best: 1, pot: 11, trump: trumpTwo / 10, turned: 40,
		hand: hands[0], menu: hands[0], table: [4]uint8{clubTwo, clubAce, clubThree}, pts: [2]uint8{60, 38}, won: [2]uint8{4, 4}}
	o.played = ((uint64(1) << 40) - 1) &^ (hands[0] | hands[1] | hands[2] | hands[3])
	b := astrsBelief{fixed: hands, count: 1}
	var work astrsWork
	got, err := chooseASTRS(&o, &b, &work, 211)
	if err != nil {
		t.Fatal(err)
	}
	if !work.ddComplete || got != heartAce {
		t.Fatalf("DD correction erased the point-margin tie break: got %s, complete=%v", astrsCardAt(got), work.ddComplete)
	}
}

func TestASTRSMidgameIncompleteDDFallsBackToPairedRollouts(t *testing.T) {
	const seed = 213
	table, _ := NewTable(0)
	if err := table.StartHand(ShuffledDeck(rand.New(rand.NewSource(seed)))); err != nil {
		t.Fatal(err)
	}
	for table.HandResult() == nil && (table.Turn != 1 || len(table.Hands[1]) != 4) {
		moves, err := table.LegalMoves(table.Turn)
		if err != nil {
			t.Fatal(err)
		}
		if err := table.Play(table.Turn, moves[0]); err != nil {
			t.Fatal(err)
		}
	}
	if table.HandResult() != nil {
		t.Fatal("missing four-card fixture")
	}
	view, err := BotView(table, table.Turn, "playing")
	if err != nil {
		t.Fatal(err)
	}
	o, err := parseASTRS(view, astrsTestLegal(t, table))
	if err != nil {
		t.Fatal(err)
	}
	var belief astrsBelief
	if err := buildASTRSBelief(&o, &belief); err != nil {
		t.Fatal(err)
	}
	if bits.OnesCount64(o.menu) < 2 {
		t.Fatal("fixture must offer multiple actions")
	}
	// Use uniform weights so the expected rollout-only score is independent
	// of the behavioral model. This fixture exhausts the midgame DD quota.
	var work astrsWork
	work.softWeights = true
	for i := range work.weights {
		work.weights[i] = 1
	}
	got, err := chooseASTRS(&o, &belief, &work, seed)
	if err != nil {
		t.Fatal(err)
	}
	if work.ddComplete {
		t.Fatal("fixture no longer exhausts the midgame DD quota")
	}
	var totals [40]int64
	rng := astrsRNG(astrsDecisionSeed(&o, seed))
	for world := 0; world < 256; world++ {
		hands := belief.unrank(rng.below(belief.count))
		style := rng.Uint64()
		state := suecaState{hand: hands, played: o.played, table: o.table, void: o.void, pts: o.pts, won: o.won, risks: o.risks,
			dealer: o.dealer, trump: o.trump, turned: o.turned, lead: o.lead, turn: o.turn, n: o.n, best: o.best, pot: o.pot}
		for menu := o.menu; menu != 0; menu &= menu - 1 {
			id := uint8(bits.TrailingZeros64(menu))
			child := state
			child.play(id)
			eq, tie, err := astrsRollout(child, style)
			if err != nil {
				t.Fatal(err)
			}
			totals[id] += int64(eq + tie)
		}
	}
	best := uint8(40)
	var bestScore int64
	for menu := o.menu; menu != 0; menu &= menu - 1 {
		id := uint8(bits.TrailingZeros64(menu))
		score := totals[id]
		if o.you&1 != 0 {
			score = -score
		}
		if best == 40 || score > bestScore {
			best, bestScore = id, score
		}
		if work.policyRows[id] != 256 {
			t.Fatalf("card %s covered %d worlds", astrsCardAt(id), work.policyRows[id])
		}
	}
	if got != best {
		t.Fatalf("incomplete DD changed rollout-only choice: got %s, want %s", astrsCardAt(got), astrsCardAt(best))
	}
}

func TestASTRSRolloutMarginAfterForcedTrick(t *testing.T) {
	ace, _ := astrsCard("AC")
	seven, _ := astrsCard("7C")
	two, _ := astrsCard("2C")
	four, _ := astrsCard("4C")
	s := suecaState{pts: [2]uint8{41, 58}, won: [2]uint8{5, 4}, trump: 3, turned: 40}
	s.hand = [4]uint64{uint64(1) << ace, uint64(1) << four, uint64(1) << two, uint64(1) << seven}
	s.played = ((uint64(1) << 40) - 1) &^ (s.hand[0] | s.hand[1] | s.hand[2] | s.hand[3])
	terminal := s
	for _, id := range []uint8{ace, seven, two, four} {
		terminal.play(id)
	}
	if terminal.pts != [2]uint8{62, 58} || terminal.won != [2]uint8{6, 4} {
		t.Fatalf("bad forced-trick fixture: pts=%v won=%v", terminal.pts, terminal.won)
	}
	eq, tie, err := astrsRollout(s, 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := astrsHandEquity(&terminal); eq != want || tie != 4*250 {
		t.Fatalf("rollout = (%d, %d), want (%d, %d)", eq, tie, want, 4*250)
	}
	var work astrsWork
	work.limit = 1000
	if exact, ok := solve(s, -astrsWindow, astrsWindow, &work); !ok || exact-eq != 0 {
		t.Fatalf("forced rollout correction should be zero (tie retained): %d - %d, complete=%v", exact, eq, ok)
	}
}

func TestASTRSPlayAllocs(t *testing.T) {
	table := astrsLowRuffTable(t)
	view, _ := BotView(table, table.Turn, "playing")
	o, err := parseASTRS(view, astrsTestLegal(t, table))
	if err != nil {
		t.Fatal(err)
	}
	var b astrsBelief
	if err = buildASTRSBelief(&o, &b); err != nil {
		t.Fatal(err)
	}
	var w astrsWork
	n := testing.AllocsPerRun(10, func() {
		_, e := chooseASTRS(&o, &b, &w, 211)
		if e != nil {
			panic(e)
		}
	})
	if n != 0 {
		t.Fatalf("%v allocations", n)
	}
	if bits.OnesCount64(o.menu) != 2 {
		t.Fatal("fixture must have two choices")
	}
}

func BenchmarkASTRSPlay(b *testing.B) {
	// The allocation benchmark uses the real decision fixture in TestASTRSPlayAllocs.
	var a astrsActor
	a.hand = 0x3ff
	a.turned = 40
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		chooseASTRSLocal(a, a.hand, uint64(i))
	}
}
