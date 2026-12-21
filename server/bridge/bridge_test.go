package bridge

import (
	"errors"
	"testing"
)

func TestCardEncodingPinned(t *testing.T) {
	cases := []struct {
		c    Card
		want uint8
		str  string
	}{
		{NewCard(Clubs, Two), 0, "2C"},
		{NewCard(Clubs, Ace), 12, "AC"},
		{NewCard(Diamonds, Two), 13, "2D"},
		{NewCard(Hearts, Ten), 26 + 8, "TH"},
		{NewCard(Spades, Ace), 51, "AS"},
	}
	for _, tc := range cases {
		if uint8(tc.c) != tc.want || tc.c.String() != tc.str {
			t.Errorf("%v: got byte %d str %s, want %d %s", tc.c, uint8(tc.c), tc.c.String(), tc.want, tc.str)
		}
	}
	for i := 0; i < 52; i++ {
		c := Card(i)
		if NewCard(c.Suit(), c.Rank()) != c {
			t.Errorf("roundtrip %d", i)
		}
	}
	if Card(52).Valid() {
		t.Error("52 must be invalid")
	}
}

func TestSeatsAndVul(t *testing.T) {
	if North.Next() != East || West.Next() != North || North.Partner() != South || East.Partner() != West {
		t.Error("seat arithmetic")
	}
	if !VulNS.Vulnerable(South) || VulNS.Vulnerable(East) || !VulEW.Vulnerable(West) || !VulAll.Vulnerable(North) || VulNone.Vulnerable(North) {
		t.Error("vulnerability")
	}
}

func TestBoardCycle(t *testing.T) {
	wantVul := []Vul{VulNone, VulNS, VulEW, VulAll, VulNS, VulEW, VulAll, VulNone,
		VulEW, VulAll, VulNone, VulNS, VulAll, VulNone, VulNS, VulEW}
	for i := 0; i < 32; i++ {
		if VulFor(i) != wantVul[i%16] {
			t.Errorf("board %d vul %v", i+1, VulFor(i))
		}
		if DealerFor(i) != Player(i%4) {
			t.Errorf("board %d dealer", i+1)
		}
	}
}

func TestDealIsValidAndDeterministic(t *testing.T) {
	for bi := 0; bi < 50; bi++ {
		b := Deal(42, bi)
		seen := map[Card]bool{}
		for p := 0; p < 4; p++ {
			for _, c := range b.Hands[p] {
				if !c.Valid() || seen[c] {
					t.Fatalf("board %d: bad/duplicate card %v", bi, c)
				}
				seen[c] = true
			}
		}
		if len(seen) != 52 {
			t.Fatalf("board %d: %d cards", bi, len(seen))
		}
		if b != Deal(42, bi) {
			t.Fatalf("board %d not reproducible", bi)
		}
		if b.Number != bi+1 || b.Dealer != DealerFor(bi) || b.Vul != VulFor(bi) {
			t.Fatalf("board %d metadata", bi)
		}
	}
	if Deal(1, 0) == Deal(2, 0) || Deal(1, 0).Hands == Deal(1, 1).Hands {
		t.Error("different seed/board must differ")
	}
}

// TestDealGolden pins the RNG: a change here breaks replay of old boards.
func TestDealGolden(t *testing.T) {
	var got string
	for _, c := range Deal(1, 0).Hands[North] {
		got += c.String() + " "
	}
	const want = "2C 8C 3D 5D 9D AD 3H 4H 6H 9H TH KH 3S "
	if got != want {
		t.Fatalf("Deal(1,0) North = %q, want %q", got, want)
	}
}

func TestDealUniform(t *testing.T) {
	// Each card should land in each hand ~25% of the time.
	const n = 4000
	var cnt [52][4]int
	for i := 0; i < n; i++ {
		b := Deal(7, i)
		for p := 0; p < 4; p++ {
			for _, c := range b.Hands[p] {
				cnt[c][p]++
			}
		}
	}
	for c := 0; c < 52; c++ {
		for p := 0; p < 4; p++ {
			if cnt[c][p] < n/4-200 || cnt[c][p] > n/4+200 { // ~7 sigma
				t.Fatalf("card %d hand %d count %d", c, p, cnt[c][p])
			}
		}
	}
}

func parse(t *testing.T, s string) Call {
	t.Helper()
	switch s {
	case "P":
		return PassCall
	case "X":
		return DoubleCall
	case "XX":
		return RedoubleCall
	}
	var su Suit
	switch s[1:] {
	case "C":
		su = Clubs
	case "D":
		su = Diamonds
	case "H":
		su = Hearts
	case "S":
		su = Spades
	case "NT":
		su = NoTrump
	default:
		t.Fatalf("bad call %q", s)
	}
	return BidCall(int(s[0]-'0'), su)
}

func TestLegality(t *testing.T) {
	cases := []struct {
		name  string
		seq   []string // legal prefix; dealer is North
		next  string
		legal bool
	}{
		{"open 1C", nil, "1C", true},
		{"open 7NT", nil, "7NT", true},
		{"level 0", nil, "0C", false},
		{"level 8", nil, "8C", false},
		{"double nothing", nil, "X", false},
		{"redouble nothing", nil, "XX", false},
		{"insufficient same", []string{"1H"}, "1H", false},
		{"insufficient lower suit", []string{"1H"}, "1D", false},
		{"sufficient higher suit", []string{"1H"}, "1S", true},
		{"sufficient higher level", []string{"1NT"}, "2C", true},
		{"NT beats suits at level", []string{"1S"}, "1NT", true},
		{"nothing outranks 7NT", []string{"7NT"}, "7NT", false},
		{"double opp bid", []string{"1C"}, "X", true},
		{"double partner bid", []string{"1C", "P"}, "X", false},
		{"double opp bid after two passes", []string{"1C", "P", "P"}, "X", true},
		{"double after partner of dealer opens", []string{"P", "1C"}, "X", true},
		{"redouble undoubled", []string{"1C"}, "XX", false},
		{"redouble by bidder's partner", []string{"1C", "X"}, "XX", true},
		{"redouble by bidder after pass", []string{"1C", "X", "P", "P"}, "XX", true},
		{"redouble by doubler's partner", []string{"1C", "X", "P"}, "XX", false},
		{"double a double", []string{"1C", "X"}, "X", false},
		{"double a redouble", []string{"1C", "X", "XX"}, "X", false},
		{"redouble a redouble", []string{"1C", "X", "XX"}, "XX", false},
		{"bid after double", []string{"1C", "X"}, "1D", true},
		{"double new opp bid after double", []string{"1C", "X", "1D"}, "X", true},
		{"call after close", []string{"1C", "P", "P", "P"}, "1D", false},
		{"call after pass-out", []string{"P", "P", "P", "P"}, "1C", false},
		{"bid after three opening passes", []string{"P", "P", "P"}, "1C", true},
	}
	for _, tc := range cases {
		a := NewAuction(North)
		for _, s := range tc.seq {
			if err := a.Make(parse(t, s)); err != nil {
				t.Fatalf("%s: prefix %q rejected: %v", tc.name, s, err)
			}
		}
		err := a.Make(parse(t, tc.next))
		if (err == nil) != tc.legal {
			t.Errorf("%s: %v then %s: err=%v, want legal=%v", tc.name, tc.seq, tc.next, err, tc.legal)
		}
		if err != nil {
			var ib *ErrorInvalidBid
			if !errors.As(err, &ib) {
				t.Errorf("%s: error not *ErrorInvalidBid", tc.name)
			} else if !a.Closed() && len(ib.Legal) == 0 {
				t.Errorf("%s: empty legal set", tc.name)
			}
		}
	}
}

func TestLegalCallsSet(t *testing.T) {
	a := NewAuction(North)
	if got := len(a.LegalCalls()); got != 1+35 {
		t.Errorf("opening: %d legal calls, want 36", got)
	}
	a.Bid(7, NoTrump)
	got := a.LegalCalls()
	if len(got) != 2 || got[0] != PassCall || got[1] != DoubleCall {
		t.Errorf("after 7NT: %v", got)
	}
	var ib *ErrorInvalidBid
	err := a.Bid(1, Clubs)
	if !errors.As(err, &ib) || len(ib.Legal) != 2 || ib.Player != East {
		t.Errorf("typed error: %v", err)
	}
	for _, c := range got {
		b := NewAuction(North)
		b.Bid(7, NoTrump)
		if err := b.Make(c); err != nil {
			t.Errorf("listed legal call %s rejected", c)
		}
	}
}

func TestPassOut(t *testing.T) {
	a := NewAuction(West)
	for i := 0; i < 4; i++ {
		if a.Closed() {
			t.Fatalf("closed early at %d", i)
		}
		a.Pass()
	}
	if !a.Closed() || !a.PassedOut() {
		t.Fatal("must be passed out")
	}
	if _, ok := a.Contract(); ok {
		t.Fatal("pass-out has no contract")
	}
	if len(a.LegalCalls()) != 0 {
		t.Fatal("no legal calls after close")
	}
}

func TestThreePassesCloseOnlyAfterBid(t *testing.T) {
	a := NewAuction(North)
	a.Pass()
	a.Pass()
	a.Pass()
	if a.Closed() {
		t.Fatal("three opening passes must not close")
	}
	a.Bid(1, Clubs) // by West
	a.Pass()
	a.Pass()
	if a.Closed() {
		t.Fatal("two passes must not close")
	}
	a.Pass()
	if !a.Closed() {
		t.Fatal("bid + three passes closes")
	}
	if _, ok := a.Contract(); !ok {
		t.Fatal("contract expected")
	}
}

func TestContractDeclarer(t *testing.T) {
	cases := []struct {
		name     string
		dealer   Player
		calls    string // space separated
		level    int
		suit     Suit
		doubled  Doubled
		declarer Player
	}{
		{"rulebook 1C by S, 4H by N", South, "1C P 4H P P P", 4, Hearts, Undoubled, North},
		{"simple", North, "1H P 4H P P P", 4, Hearts, Undoubled, North},
		{"partner first named suit", North, "1H P 2C P 2H P 4H P P P", 4, Hearts, Undoubled, North},
		{"responder first named: opener other suit", North, "1C P 1H P 2H P 4H P P P", 4, Hearts, Undoubled, South},
		{"overcalled, contract suit not named by them", North, "1H 2S 3H P P P", 3, Hearts, Undoubled, North},
		{"opps bid other suit", North, "1S 2H 2S 3H 3S P P P", 3, Spades, Undoubled, North},
		{"EW first to name S", North, "1H 1S 2H 2S 3H 3S P P P", 3, Spades, Undoubled, East},
		{"first named by partner of final bidder", East, "1H 1S 2H P P P", 2, Hearts, Undoubled, East},
		{"suit named at lower level by partner", North, "1D P 2S P 2NT P 3D P P P", 3, Diamonds, Undoubled, North},
		{"partner named NT first", North, "1NT P 2C P 2NT P 3NT P P P", 3, NoTrump, Undoubled, North},
		{"responder names NT first", North, "1C P 1NT P 2C P 3NT P P P", 3, NoTrump, Undoubled, South},
		{"doubled keeps declarer", North, "1H X P P P", 1, Hearts, DoubledX, North},
		{"doubled by partner of bidder side", North, "1C P 1H X 2H P P P", 2, Hearts, Undoubled, South},
		{"redoubled", South, "1S X XX P P P", 1, Spades, RedoubledXX, South},
		{"double then bid over", North, "1H X 2H P P P", 2, Hearts, Undoubled, North},
		{"doubled final by opp", East, "1S 2H 2S 3H X P P P", 3, Hearts, DoubledX, South},
		{"7NT", West, "7NT P P P", 7, NoTrump, Undoubled, West},
	}
	for _, tc := range cases {
		a := NewAuction(tc.dealer)
		for _, s := range splitFields(tc.calls) {
			if err := a.Make(parse(t, s)); err != nil {
				t.Fatalf("%s: %q rejected: %v", tc.name, s, err)
			}
		}
		c, ok := a.Contract()
		if !ok {
			t.Fatalf("%s: no contract (closed=%v)", tc.name, a.Closed())
		}
		if c.Level != tc.level || c.Suit != tc.suit || c.Doubled != tc.doubled || c.Declarer != tc.declarer || c.Dummy != tc.declarer.Partner() {
			t.Errorf("%s: got %+v, want level %d %v %v declarer %v", tc.name, c, tc.level, tc.suit, tc.doubled, tc.declarer)
		}
	}
}

func splitFields(s string) []string {
	var out []string
	cur := ""
	for _, r := range s + " " {
		if r == ' ' {
			if cur != "" {
				out = append(out, cur)
				cur = ""
			}
			continue
		}
		cur += string(r)
	}
	return out
}

func TestContractOpenAuction(t *testing.T) {
	a := NewAuction(North)
	a.Bid(1, Clubs)
	if _, ok := a.Contract(); ok {
		t.Fatal("open auction has no contract")
	}
}

func TestAuctionTerminates(t *testing.T) {
	// The cheapest-legal-bid strategy terminates within the 319-call legal
	// maximum: 3 opening passes + 35*(bid P P X P P XX P P) + 1 final pass.
	a := NewAuction(North)
	for n := 0; !a.Closed(); n++ {
		if n >= 319 {
			t.Fatal("did not terminate")
		}
		var next Call
		for _, c := range a.LegalCalls() {
			if c.Kind == CallBid {
				next = c
				break
			}
		}
		if next.Kind != CallBid {
			next = PassCall
		}
		if err := a.Make(next); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := a.Contract(); !ok {
		t.Fatal("expected contract")
	}
}

// ---- BR2: play and Law 77 scoring ----

func cards(t *testing.T, s string) []Card {
	t.Helper()
	var out []Card
	for _, f := range splitFields(s) {
		var su Suit
		switch f[len(f)-1] {
		case 'C':
			su = Clubs
		case 'D':
			su = Diamonds
		case 'H':
			su = Hearts
		case 'S':
			su = Spades
		default:
			t.Fatalf("bad card %q", f)
		}
		r := Rank(0)
		switch f[:len(f)-1] {
		case "A":
			r = Ace
		case "K":
			r = King
		case "Q":
			r = Queen
		case "J":
			r = Jack
		case "T":
			r = Ten
		default:
			r = Rank(f[0] - '0')
		}
		out = append(out, NewCard(su, r))
	}
	return out
}

func TestScoreTable(t *testing.T) {
	type row struct {
		name   string
		level  int
		suit   Suit
		d      Doubled
		vul    bool
		tricks int
		kind   RowKind
		want   int
	}
	cases := []row{
		// contract trick score
		{"1C", 1, Clubs, Undoubled, false, 7, RowContract, 20},
		{"1D", 1, Diamonds, Undoubled, false, 7, RowContract, 20},
		{"2H", 2, Hearts, Undoubled, false, 8, RowContract, 60},
		{"4S", 4, Spades, Undoubled, false, 10, RowContract, 120},
		{"1NT", 1, NoTrump, Undoubled, false, 7, RowContract, 40},
		{"3NT", 3, NoTrump, Undoubled, false, 9, RowContract, 100},
		{"7NT", 7, NoTrump, Undoubled, false, 13, RowContract, 220},
		{"2CX", 2, Clubs, DoubledX, false, 8, RowContract, 80},
		{"2HX", 2, Hearts, DoubledX, false, 8, RowContract, 120},
		{"1NTX", 1, NoTrump, DoubledX, false, 7, RowContract, 80},
		{"2CXX", 2, Clubs, RedoubledXX, false, 8, RowContract, 160},
		{"4HXX", 4, Hearts, RedoubledXX, true, 10, RowContract, 480},
		// overtricks
		{"over 1 minor", 3, Clubs, Undoubled, false, 10, RowOvertricks, 20},
		{"over 2 major", 4, Hearts, Undoubled, false, 12, RowOvertricks, 60},
		{"over 1 NT", 3, NoTrump, Undoubled, true, 10, RowOvertricks, 30},
		{"over X nv", 2, Hearts, DoubledX, false, 10, RowOvertricks, 200},
		{"over X vul", 2, Hearts, DoubledX, true, 10, RowOvertricks, 400},
		{"over XX nv", 2, Hearts, RedoubledXX, false, 9, RowOvertricks, 200},
		{"over XX vul", 2, Hearts, RedoubledXX, true, 9, RowOvertricks, 400},
		{"over X NT", 3, NoTrump, DoubledX, false, 10, RowOvertricks, 100},
		{"over X minor", 3, Clubs, DoubledX, true, 11, RowOvertricks, 400},
		// part-score / game
		{"part nv", 2, Spades, Undoubled, false, 8, RowPartScore, 50},
		{"part 2CX", 2, Clubs, DoubledX, true, 8, RowPartScore, 50},
		{"game nv 3NT", 3, NoTrump, Undoubled, false, 9, RowGame, 300},
		{"game vul 3NT", 3, NoTrump, Undoubled, true, 9, RowGame, 500},
		{"game nv 4H", 4, Hearts, Undoubled, false, 10, RowGame, 300},
		{"game nv 5C", 5, Clubs, Undoubled, false, 11, RowGame, 300},
		{"game vul 5D", 5, Diamonds, Undoubled, true, 11, RowGame, 500},
		{"game 2HX", 2, Hearts, DoubledX, false, 8, RowGame, 300},
		{"no game 4C", 4, Clubs, Undoubled, false, 10, RowPartScore, 50},
		// slams
		{"small nv", 6, Spades, Undoubled, false, 12, RowSmallSlam, 500},
		{"small vul", 6, Clubs, Undoubled, true, 12, RowSmallSlam, 750},
		{"grand nv", 7, Hearts, Undoubled, false, 13, RowGrandSlam, 1000},
		{"grand vul", 7, NoTrump, Undoubled, true, 13, RowGrandSlam, 1500},
		{"no slam on 5", 5, Spades, Undoubled, false, 12, RowSmallSlam, 0},
		{"no slam missed", 6, Spades, Undoubled, false, 11, RowSmallSlam, 0},
		// insult
		{"insult X", 3, Hearts, DoubledX, false, 9, RowInsult, 50},
		{"insult XX nv", 3, Hearts, RedoubledXX, false, 9, RowInsult, 100},
		{"insult XX vul", 3, Hearts, RedoubledXX, true, 9, RowInsult, 100},
		{"no insult", 3, Hearts, Undoubled, false, 9, RowInsult, 0},
		// undertricks undoubled
		{"down1 nv", 3, NoTrump, Undoubled, false, 8, RowUndertricks, -50},
		{"down1 vul", 3, NoTrump, Undoubled, true, 8, RowUndertricks, -100},
		{"down3 nv", 4, Hearts, Undoubled, false, 7, RowUndertricks, -150},
		{"down13 vul", 7, Spades, Undoubled, true, 0, RowUndertricks, -1300},
		// undertricks doubled
		{"X down1 nv", 4, Hearts, DoubledX, false, 9, RowUndertricks, -100},
		{"X down2 nv", 4, Hearts, DoubledX, false, 8, RowUndertricks, -300},
		{"X down3 nv", 4, Hearts, DoubledX, false, 7, RowUndertricks, -500},
		{"X down4 nv", 4, Hearts, DoubledX, false, 6, RowUndertricks, -800},
		{"X down1 vul", 4, Hearts, DoubledX, true, 9, RowUndertricks, -200},
		{"X down2 vul", 4, Hearts, DoubledX, true, 8, RowUndertricks, -500},
		{"X down4 vul", 4, Hearts, DoubledX, true, 6, RowUndertricks, -1100},
		// undertricks redoubled
		{"XX down1 nv", 4, Hearts, RedoubledXX, false, 9, RowUndertricks, -200},
		{"XX down3 nv", 4, Hearts, RedoubledXX, false, 7, RowUndertricks, -1000},
		{"XX down1 vul", 4, Hearts, RedoubledXX, true, 9, RowUndertricks, -400},
		{"XX down2 vul", 4, Hearts, RedoubledXX, true, 8, RowUndertricks, -1000},
	}
	for _, tc := range cases {
		c := Contract{Level: tc.level, Suit: tc.suit, Doubled: tc.d, Declarer: South, Dummy: North}
		v := VulNone
		if tc.vul {
			v = VulNS
		}
		got := Score(Board{Number: 1}, c, tc.d, v, tc.tricks)
		if g := got.Row(tc.kind); g != tc.want {
			t.Errorf("%s: %s row = %d, want %d (%+v)", tc.name, tc.kind, g, tc.want, got.Rows)
		}
	}
}

func TestScoreTotals(t *testing.T) {
	cases := []struct {
		name   string
		level  int
		suit   Suit
		d      Doubled
		vul    Vul
		decl   Player
		tricks int
		want   int // declarer side total
	}{
		{"3NT=", 3, NoTrump, Undoubled, VulNone, South, 9, 400},
		{"3NT= vul", 3, NoTrump, Undoubled, VulNS, South, 9, 600},
		{"4S+1", 4, Spades, Undoubled, VulNone, North, 11, 450},
		{"1NT=", 1, NoTrump, Undoubled, VulNone, East, 7, 90},
		{"2H=", 2, Hearts, Undoubled, VulNone, West, 8, 110},
		{"6S=", 6, Spades, Undoubled, VulNone, South, 12, 980},
		{"6NT= vul", 6, NoTrump, Undoubled, VulAll, South, 12, 1440},
		{"7NT= vul", 7, NoTrump, Undoubled, VulNS, South, 13, 2220},
		{"4HX=", 4, Hearts, DoubledX, VulNone, South, 10, 590},
		{"4HX+1 vul", 4, Hearts, DoubledX, VulNS, South, 11, 990},
		{"3NT-1", 3, NoTrump, Undoubled, VulNone, South, 8, -50},
		{"4HX-3 vul", 4, Hearts, DoubledX, VulNS, South, 7, -800},
		{"vul other side", 3, NoTrump, Undoubled, VulEW, South, 9, 400},
		// Law 77 premium: 50 doubled, 100 redoubled (golden sums, row by row).
		{"4DX= nv", 4, Diamonds, DoubledX, VulNone, South, 10, 160 + 300 + 50},
		{"4DXX= nv", 4, Diamonds, RedoubledXX, VulNone, South, 10, 320 + 300 + 100},
		{"3NTX+1 nv", 3, NoTrump, DoubledX, VulNone, South, 10, 200 + 100 + 300 + 50},
		{"4HXX= vul", 4, Hearts, RedoubledXX, VulNS, South, 10, 480 + 500 + 100},
		{"1DXX= part", 1, Diamonds, RedoubledXX, VulNone, South, 7, 80 + 50 + 100},
	}
	for _, tc := range cases {
		c := Contract{Level: tc.level, Suit: tc.suit, Doubled: tc.d, Declarer: tc.decl, Dummy: tc.decl.Partner()}
		got := Score(Board{Number: 3}, c, tc.d, tc.vul, tc.tricks)
		if got.Declarer != tc.want {
			t.Errorf("%s: declarer total %d, want %d (%+v)", tc.name, got.Declarer, tc.want, got.Rows)
		}
		wantNS := tc.want
		if !tc.decl.NS() {
			wantNS = -tc.want
		}
		if got.NS != wantNS || got.Made != (tc.want > 0) {
			t.Errorf("%s: NS %d made %v", tc.name, got.NS, got.Made)
		}
	}
	if b := Score(Board{}, Contract{Level: 1, Suit: Clubs, Declarer: North}, Undoubled, VulNone, 99); b.Tricks != 13 {
		t.Errorf("tricks not clamped: %d", b.Tricks)
	}
}

// rigged board: each seat holds one full suit at most; N=clubs, E=diamonds,
// S=hearts, W=spades.
func suitBoard() Board {
	var b Board
	b.Number, b.Vul = 1, VulNone
	for p := 0; p < 4; p++ {
		for i := 0; i < 13; i++ {
			b.Hands[p][i] = Card(p*13 + i)
		}
	}
	return b
}

func TestPlayTrickRules(t *testing.T) {
	b := suitBoard()
	// Declarer S in 3H (trump hearts): opening leader is W.
	c := Contract{Level: 3, Suit: Hearts, Declarer: South, Dummy: North}
	r := NewRound(b, c)
	if r.Turn() != West {
		t.Fatalf("opening leader %s, want W", r.Turn())
	}
	if _, ok := r.DummyReveal(); ok {
		t.Error("dummy revealed before the opening lead")
	}
	if err := r.Play(NewCard(Spades, Two)); err != nil {
		t.Fatal(err)
	}
	d, ok := r.DummyReveal()
	if !ok || d.Dummy != North || len(d.Hand) != 13 {
		t.Fatalf("dummy reveal %v %+v", ok, d)
	}
	// N is void in spades: any card legal; Controller is declarer.
	if r.Turn() != North || r.Controller() != South || len(r.Legal()) != 13 {
		t.Errorf("turn %s ctrl %s legal %d", r.Turn(), r.Controller(), len(r.Legal()))
	}
	r.Play(NewCard(Clubs, Ace))
	r.Play(NewCard(Diamonds, Two)) // E void in spades
	// S ruffs with a heart: wins the trick.
	if err := r.Play(NewCard(Hearts, Two)); err != nil {
		t.Fatal(err)
	}
	ct := r.CompletedTricks()
	if len(ct) != 1 || ct[0].Winner != South || r.Turn() != South || r.Tricks() != 1 {
		t.Fatalf("trick 1: %+v turn %s tricks %d", ct, r.Turn(), r.Tricks())
	}
}

func TestPlayFollowSuitError(t *testing.T) {
	// W holds spades only; make a board where a hand has two suits.
	b := suitBoard()
	b.Hands[East][0] = NewCard(Spades, Ace) // E: spade A, plus diamonds 3..K
	b.Hands[West][0] = NewCard(Diamonds, Two)
	for p := range b.Hands {
		h := b.Hands[p][:]
		for i := range h {
			for j := i + 1; j < len(h); j++ {
				if h[j] < h[i] {
					h[i], h[j] = h[j], h[i]
				}
			}
		}
	}
	c := Contract{Level: 1, Suit: NoTrump, Declarer: South, Dummy: North}
	r := NewRound(b, c) // W leads
	if err := r.Play(NewCard(Spades, Three())); err != nil {
		t.Fatal(err)
	}
	r.Play(NewCard(Clubs, Two)) // N void in spades
	// E holds AS: must follow with it, not a diamond.
	err := r.Play(NewCard(Diamonds, Three()))
	var ip *ErrorIllegalPlay
	if !errors.As(err, &ip) {
		t.Fatalf("want ErrorIllegalPlay, got %v", err)
	}
	if len(ip.Legal) != 1 || ip.Legal[0] != NewCard(Spades, Ace) {
		t.Errorf("legal %v", ip.Legal)
	}
	if err := r.Play(NewCard(Hearts, Two)); err == nil {
		t.Error("card not in hand accepted")
	}
	if err := r.Play(NewCard(Spades, Ace)); err != nil {
		t.Fatal(err)
	}
}

// Three is a rank helper kept local to the tests.
func Three() Rank { return 3 }

func TestTrickWinner(t *testing.T) {
	cases := []struct {
		name  string
		trump Suit
		cards string // in play order from leader N
		want  Player
	}{
		{"high led suit", NoTrump, "2H KH 3H AH", West},
		{"off-suit loses", NoTrump, "3H AS AD 2H", North},
		{"trump wins", Spades, "AH 2S KH QH", East},
		{"high trump", Spades, "AH 2S 3S QH", South},
		{"discard loses", Hearts, "2C AD AS 3C", West},
	}
	for _, tc := range cases {
		r := NewRound(Board{}, Contract{Level: 1, Suit: tc.trump, Declarer: West, Dummy: East})
		tr := Trick{Leader: North, Cards: cards(t, tc.cards)}
		if got := r.trickWinner(tr); got != tc.want {
			t.Errorf("%s: winner %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestFullRoundLegalPlay plays 13 tricks of always-first-legal on real deals:
// 13 winners, hand sizes consistent, tricks sum to 13, Result matches Score.
func TestFullRoundLegalPlay(t *testing.T) {
	for seed := int64(1); seed <= 40; seed++ {
		b := Deal(seed, int(seed))
		c := Contract{Level: 3, Suit: Suit(seed % 5), Declarer: Player(seed % 4)}
		c.Dummy = c.Declarer.Partner()
		r := NewRound(b, c)
		if r.Turn() != c.Declarer.LeftHand() {
			t.Fatalf("seed %d: opener %s", seed, r.Turn())
		}
		for n := 0; n < 52; n++ {
			if _, ok := r.Result(); ok {
				t.Fatal("result before the end")
			}
			if err := r.Play(r.Legal()[0]); err != nil {
				t.Fatalf("seed %d card %d: %v", seed, n, err)
			}
			if want := 13 - (n+1)/4; n%4 == 3 && len(r.Hand(North)) != want {
				t.Fatalf("hand size %d want %d", len(r.Hand(North)), want)
			}
		}
		if !r.Finished() || len(r.CompletedTricks()) != 13 || r.Legal() != nil {
			t.Fatalf("seed %d: not finished", seed)
		}
		if r.TricksWon(North)+r.TricksWon(East) != 13 {
			t.Fatalf("seed %d: tricks do not sum to 13", seed)
		}
		var ip *ErrorIllegalPlay
		if err := r.Play(0); !errors.As(err, &ip) {
			t.Fatalf("play after the end: %v", err)
		}
		res, ok := r.Result()
		if !ok || res.Tricks != r.Tricks() ||
			res.Declarer != Score(b, c, c.Doubled, b.Vul, r.Tricks()).Declarer {
			t.Fatalf("seed %d: result %+v", seed, res)
		}
	}
}
