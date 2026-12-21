package bridge

// RowKind labels one line of a score breakdown.
type RowKind uint8

// Breakdown row kinds, in the order Score emits them.
const (
	RowContract    RowKind = iota // contract tricks (trick score)
	RowOvertricks                 // tricks over the contract
	RowUndertricks                // penalty for tricks short (negative)
	RowPartScore                  // part-score bonus (trick score < 100)
	RowGame                       // game bonus (trick score >= 100)
	RowSmallSlam                  // small slam bonus
	RowGrandSlam                  // grand slam bonus
	RowInsult                     // doubled/redoubled contract made
)

// String names the row kind.
func (k RowKind) String() string {
	switch k {
	case RowContract:
		return "contract"
	case RowOvertricks:
		return "overtricks"
	case RowUndertricks:
		return "undertricks"
	case RowPartScore:
		return "part-score"
	case RowGame:
		return "game"
	case RowSmallSlam:
		return "small-slam"
	case RowGrandSlam:
		return "grand-slam"
	case RowInsult:
		return "insult"
	}
	return "row?"
}

// ScoreRow is one line of the breakdown. Points is from the declaring side's
// point of view (negative for undertrick penalties); Count is the number of
// tricks the row covers (contract, over and under rows), else 0.
type ScoreRow struct {
	Kind   RowKind
	Count  int
	Points int
}

// Breakdown is the Law 77 score of one board.
type Breakdown struct {
	Board    int
	Contract Contract
	Doubled  Doubled
	Vul      bool // declaring side vulnerable
	Tricks   int  // tricks won by the declaring side (0..13)
	Made     bool
	Rows     []ScoreRow
	Declarer int // total for the declaring side (negative when set)
	NS       int // total from the N-S point of view
}

// Row returns the points of the row of the given kind (0 if absent).
func (b Breakdown) Row(k RowKind) int {
	for _, r := range b.Rows {
		if r.Kind == k {
			return r.Points
		}
	}
	return 0
}

// mult is the double multiplier: 1, 2 or 4.
func mult(d Doubled) int {
	switch d {
	case DoubledX:
		return 2
	case RedoubledXX:
		return 4
	}
	return 1
}

// perTrick is the undoubled value of each contract trick beyond the book, and
// of each overtrick: 20 minors, 30 majors and 30 per NT trick (the NT first
// trick bonus of +10 is added by trickScore).
func perTrick(s Suit) int {
	if s == Clubs || s == Diamonds {
		return 20
	}
	return 30
}

// trickScore is the (multiplied) trick score of a made contract.
func trickScore(level int, s Suit, d Doubled) int {
	base := level * perTrick(s)
	if s == NoTrump {
		base += 10 // first NT trick is worth 40
	}
	return base * mult(d)
}

// overtrickValue is the value of ONE overtrick.
func overtrickValue(s Suit, d Doubled, vul bool) int {
	if d == Undoubled {
		return perTrick(s)
	}
	v := 100
	if vul {
		v = 200
	}
	return v * (mult(d) / 2)
}

// undertrickPenalty is the total penalty for n >= 1 undertricks (positive).
// Undoubled 50 (vul 100) each. Doubled: non-vul 100, 200, 200, then 300 each;
// vul 200 then 300 each. Redoubled is the doubled value times two.
func undertrickPenalty(n int, d Doubled, vul bool) int {
	total := 0
	for i := 1; i <= n; i++ {
		var p int
		switch {
		case d == Undoubled && vul:
			p = 100
		case d == Undoubled:
			p = 50
		case vul && i == 1:
			p = 200
		case vul:
			p = 300
		case i == 1:
			p = 100
		case i <= 3:
			p = 200
		default:
			p = 300
		}
		if d == RedoubledXX {
			p *= 2
		}
		total += p
	}
	return total
}

// Score computes the Law 77 trick score of a board (rules-bridge-v0 §7).
//
// tricks is the number of tricks won by the declaring side (0..13, clamped);
// doubled and vul are the double state and declaring-side vulnerability to
// apply. Made contracts score the contract trick score (book not scored),
// overtricks, a part-score (50) or game (300 / 500 vul) bonus, the small
// (500 / 750) or grand (1000 / 1500) slam bonus and the insult (50 doubled,
// 100 redoubled). Failed contracts score the undertrick penalty, negative for
// declarer. Rubber bonuses and IMP/MP conversion are out of scope.
//
// Doubled undertricks follow Law 77: 100, 200, 200, then 300 each non-vul
// (the "fourth and each subsequent undertrick" row); vul 200, then 300 each.
// NT is 40 for the first trick, 30 for each later one.
func Score(b Board, c Contract, doubled Doubled, vul Vul, tricks int) Breakdown {
	out := scoreContract(c, doubled, vul, tricks)
	out.Board = b.Number
	return out
}

// scoreContract is Score's board-independent core. Public-view simulations
// can price a proposed contract without constructing or accessing a Board.
func scoreContract(c Contract, doubled Doubled, vul Vul, tricks int) Breakdown {
	if tricks < 0 {
		tricks = 0
	}
	if tricks > 13 {
		tricks = 13
	}
	v := vul.Vulnerable(c.Declarer)
	out := Breakdown{Contract: c, Doubled: doubled, Vul: v, Tricks: tricks}
	need := c.Level + 6
	if tricks < need {
		down := need - tricks
		pen := undertrickPenalty(down, doubled, v)
		out.Rows = []ScoreRow{{Kind: RowUndertricks, Count: down, Points: -pen}}
		out.Declarer = -pen
	} else {
		out.Made = true
		ts := trickScore(c.Level, c.Suit, doubled)
		out.Rows = append(out.Rows, ScoreRow{Kind: RowContract, Count: c.Level, Points: ts})
		if over := tricks - need; over > 0 {
			out.Rows = append(out.Rows, ScoreRow{Kind: RowOvertricks, Count: over,
				Points: over * overtrickValue(c.Suit, doubled, v)})
		}
		switch {
		case ts < 100:
			out.Rows = append(out.Rows, ScoreRow{Kind: RowPartScore, Points: 50})
		case v:
			out.Rows = append(out.Rows, ScoreRow{Kind: RowGame, Points: 500})
		default:
			out.Rows = append(out.Rows, ScoreRow{Kind: RowGame, Points: 300})
		}
		switch c.Level {
		case 6:
			out.Rows = append(out.Rows, ScoreRow{Kind: RowSmallSlam, Points: pick(v, 750, 500)})
		case 7:
			out.Rows = append(out.Rows, ScoreRow{Kind: RowGrandSlam, Points: pick(v, 1500, 1000)})
		}
		switch doubled {
		case DoubledX:
			out.Rows = append(out.Rows, ScoreRow{Kind: RowInsult, Points: 50})
		case RedoubledXX:
			out.Rows = append(out.Rows, ScoreRow{Kind: RowInsult, Points: 100})
		}
		for _, r := range out.Rows {
			out.Declarer += r.Points
		}
	}
	out.NS = out.Declarer
	if !c.Declarer.NS() {
		out.NS = -out.Declarer
	}
	return out
}

func pick(cond bool, a, b int) int {
	if cond {
		return a
	}
	return b
}
