package king

// orlaUtility keeps points primary and uses the public running totals as the
// deterministic projection for the late-hand zero-crossing and first-place bonuses.
func orlaUtility(o *orlaObservation, outcome orlaOutcome, seat int) float64 {
	value := float64(outcome[seat])
	if !o.hasContext || o.handIndex < 6 || o.handIndex > 9 {
		return value
	}
	positiveBonus := [...]float64{0, 5, 12, 25}[o.handIndex-6]
	firstBonus := [...]float64{0, 0, 3, 5}[o.handIndex-6]
	var total [4]int
	best := -int(^uint(0)>>1) - 1
	for i := range total {
		total[i] = o.priorTotals[i] + int(outcome[i])
		if total[i] > best {
			best = total[i]
		}
	}
	if total[seat] > 0 {
		value += positiveBonus
	}
	if total[seat] == best {
		ties := 0
		for _, n := range total {
			if n == best {
				ties++
			}
		}
		value += firstBonus / float64(ties)
	}
	return value
}
