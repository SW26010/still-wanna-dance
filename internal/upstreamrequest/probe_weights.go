package upstreamrequest

// ProbeSpeeds contains one operation's measured speeds by IP. Only ratios
// within the same operation matter.
type ProbeSpeeds map[string]float64

// ProbeWeights redistributes only the unknown candidates' unit weights.
// Each matching observation adds one vote on average, scaled by its speed
// relative to that operation's mean. A lone observation gets just one vote.
func ProbeWeights(unknown []string, sources ...ProbeSpeeds) map[string]float64 {
	if len(unknown) < 2 {
		return nil
	}
	var weights map[string]float64
	var votes int
	for _, speeds := range sources {
		var total float64
		var matches int
		for _, ip := range unknown {
			if speed := speeds[ip]; speed > 0 {
				total += speed
				matches++
			}
		}
		if matches == 0 {
			continue
		}
		if weights == nil {
			weights = make(map[string]float64, len(unknown))
		}
		votes += matches
		mean := total / float64(matches)
		for _, ip := range unknown {
			weights[ip] += max(0, speeds[ip]) / mean
		}
	}
	// Preserve the total weight of unknown IPs relative to known ones.
	for ip, bonus := range weights {
		weights[ip] = (1 + bonus) * float64(len(unknown)) / float64(len(unknown)+votes)
	}
	return weights
}
