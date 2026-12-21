package sueca

// astrsWeightGuard rejects concentrated or unbounded optional behavioral
// weights. Uniform weights are used unless an evidence model is enabled.
// The effective sample size must be at least half the batch size.
func astrsWeightGuard(weights []uint16) bool {
	if len(weights) == 0 {
		return false
	}
	var sum, squares uint64
	for _, w := range weights {
		if w > 1024 {
			return false
		}
		sum += uint64(w)
		squares += uint64(w) * uint64(w)
	}
	return squares > 0 && 2*sum*sum >= uint64(len(weights))*squares
}
