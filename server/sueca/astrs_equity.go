package sueca

import "math"

type astrsValue struct{ match, gap float64 }

// Bootstrap continuation distribution: tie .04, each single .35, each
// double .125, each sweep .005. Ties rotate the dealer without scoring.
var astrsEquity = func() [8][8][2]int32 {
	var v [8][8][2]astrsValue
	for a := 0; a < 8; a++ {
		for b := 0; b < 8; b++ {
			if a >= 4 || b >= 4 {
				sign := 1.0
				if b > a {
					sign = -1
				}
				if a == b {
					sign = 0
				}
				for d := 0; d < 2; d++ {
					v[a][b][d] = astrsValue{sign, float64(a - b)}
				}
			}
		}
	}
	swings := [...]int{-4, -2, -1, 1, 2, 4}
	weights := [...]float64{.005, .125, .35, .35, .125, .005}
	for sum := 6; sum >= 0; sum-- {
		for a := 0; a < 4; a++ {
			b := sum - a
			if b < 0 || b >= 4 {
				continue
			}
			var base [2]astrsValue
			for d := 0; d < 2; d++ {
				for i, swing := range swings {
					na, nb := a, b
					if swing > 0 {
						na += swing
					} else {
						nb -= swing
					}
					next := v[na][nb][1-d]
					base[d].match += weights[i] * next.match
					base[d].gap += weights[i] * next.gap
				}
			}
			for d := 0; d < 2; d++ {
				v[a][b][d] = astrsValue{(base[d].match + .04*base[1-d].match) / (1 - .04*.04), (base[d].gap + .04*base[1-d].gap) / (1 - .04*.04)}
			}
		}
	}
	var u [8][8][2]int32
	for a := range u {
		for b := range u[a] {
			for d := range u[a][b] {
				x := v[a][b][d]
				u[a][b][d] = int32(math.Round(1e6 * (.8*x.match + .2*x.gap/7)))
			}
		}
	}
	return u
}()

func astrsHandEquity(s *suecaState) int32 {
	pts := [2]int{int(s.pts[0]), int(s.pts[1])}
	won := [2]int{int(s.won[0]), int(s.won[1])}
	r := handRisks(pts, won)
	return astrsEquity[int(s.risks[0])+r[0]][int(s.risks[1])+r[1]][1-(s.dealer&1)]
}
