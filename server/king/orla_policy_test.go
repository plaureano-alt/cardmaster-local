package king

import "testing"

func orlaTestCard(t *testing.T, token string) uint8 {
	t.Helper()
	card, err := ParseCard(token)
	if err != nil {
		t.Fatal(err)
	}
	return uint8(astraIndex(card))
}

func TestOrlaPolicyPublicPlayEvidence(t *testing.T) {
	club, diamond := orlaTestCard(t, "AC"), orlaTestCard(t, "2D")
	s := orlaState{kind: NoHearts, trump: 4}
	s.hands[0], s.hands[1], s.hands[2] = 1<<club, 1<<diamond, 1<<orlaTestCard(t, "3C")
	s = s.after(club).after(diamond)
	view := s.actorView()
	if view.played != 1<<club|1<<diamond || view.voids[1] != 1 {
		t.Fatalf("missing public play/void evidence: %+v", view)
	}
	// The rollout actor cannot distinguish completions that change only an
	// opponent's remaining hand; public evidence and its own hand are equal.
	s.hands[3] = 1 << orlaTestCard(t, "4D")
	if other := s.actorView(); other != view {
		t.Fatalf("actor view leaked an opponent hand: %+v / %+v", view, other)
	}
}

func TestOrlaPolicyLastTwoTricksBoundary(t *testing.T) {
	for _, tc := range []struct {
		name      string
		completed uint8
		want      string
	}{
		{"trick 10 sheds winner", 9, "AC"},
		{"trick 11 ducks", 10, "2C"},
		{"trick 12 ducks", 11, "2C"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := orlaActorView{kind: LastTwoTricks, trump: 4, completed: tc.completed}
			v.hand = 1<<orlaTestCard(t, "2C") | 1<<orlaTestCard(t, "AC")
			if tc.completed < 11 {
				v.hand |= 1 << orlaTestCard(t, "2D")
			}
			v.trick = [4]uint8{orlaTestCard(t, "7C"), orlaTestCard(t, "3C"), orlaTestCard(t, "4C")}
			for v.length = 1; v.length <= 3; v.length++ {
				for style := 0; style < 4; style++ {
					if got := orlaPolicy(v, style); got != orlaTestCard(t, tc.want) {
						t.Fatalf("trick length %d, style %d: got %s, want %s", v.length, style, astraDeck[got], tc.want)
					}
				}
			}
		})
	}
}

func TestOrlaPolicyLastTwoTricksLeadBoundary(t *testing.T) {
	v := orlaActorView{kind: LastTwoTricks, trump: 4}
	for _, tc := range []struct {
		completed uint8
		hand      []string
		want      string
	}{
		{9, []string{"AC", "2C", "2D", "3H"}, "AC"},
		{10, []string{"AC", "2C", "2D"}, "2D"},
		{11, []string{"AC", "2D"}, "2D"},
	} {
		v.completed, v.hand = tc.completed, 0
		for _, card := range tc.hand {
			v.hand |= 1 << orlaTestCard(t, card)
		}
		for style := 0; style < 4; style++ {
			if got := orlaPolicy(v, style); got != orlaTestCard(t, tc.want) {
				t.Fatalf("completed %d, style %d: got %s, want %s", tc.completed, style, astraDeck[got], tc.want)
			}
		}
	}
}

// Winning the unscored eleventh trick can force the winner to lead a
// scoring trick from an exhausted suit. Ducking gives the lead to another seat.
func TestOrlaPolicyLastTwoTricksLeadTrap(t *testing.T) {
	s := orlaState{kind: LastTwoTricks, trump: 4, completed: 10}
	for seat, cards := range [4][]string{
		{"7C", "5D", "6H"}, {"AC", "2C", "2D"},
		{"3C", "3D", "4H"}, {"4C", "4D", "5H"},
	} {
		for _, card := range cards {
			s.hands[seat] |= 1 << orlaTestCard(t, card)
		}
	}
	s = s.after(orlaTestCard(t, "7C"))
	for style := 0; style < 4; style++ {
		duck := orlaPolicy(s.actorView(), style)
		if duck != orlaTestCard(t, "2C") {
			t.Fatalf("style %d won the eleventh trick with %s", style, astraDeck[duck])
		}
	}
	styles := [4]uint8{1, 1, 1, 1}
	safe := orlaRollout(s.after(orlaTestCard(t, "2C")), styles)
	forced := orlaRollout(s.after(orlaTestCard(t, "AC")), styles)
	if safe[1] != 0 || forced[1] != -90 {
		t.Fatalf("duck/forced-win outcomes = %v / %v, want 0 / -90 for seat 1", safe, forced)
	}
}

func TestOrlaPolicyForcedAndSafeDiscards(t *testing.T) {
	for _, tc := range []struct {
		name  string
		kind  Contract
		hand  []string
		trick []string
		want  string
	}{
		{"duck KH", NoKingOfHearts, []string{"AC", "2C"}, []string{"7C", "KH", "QC"}, "2C"},
		{"duck with heart", NoKingOfHearts, []string{"KH", "2H"}, []string{"3H"}, "2H"},
		{"shed KH under ace", NoKingOfHearts, []string{"KH", "2H"}, []string{"AH"}, "KH"},
		{"compulsory KH when void", NoKingOfHearts, []string{"KH", "2H"}, []string{"3C"}, "KH"},
		{"queen under ace", NoQueens, []string{"QC", "2C"}, []string{"AC"}, "QC"},
		{"jack under queen", NoKingsJacks, []string{"JC", "2C"}, []string{"QC"}, "JC"},
		{"fourth avoids queen", NoQueens, []string{"AC", "QC"}, []string{"2C", "3C", "4C"}, "AC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := orlaActorView{kind: tc.kind, trump: 4, length: uint8(len(tc.trick))}
			for _, c := range tc.hand {
				v.hand |= uint64(1) << orlaTestCard(t, c)
			}
			for i, c := range tc.trick {
				v.trick[i] = orlaTestCard(t, c)
			}
			if got := orlaPolicy(v, 1); got != orlaTestCard(t, tc.want) {
				t.Fatalf("got %s, want %s", astraDeck[got], tc.want)
			}
		})
	}
}
