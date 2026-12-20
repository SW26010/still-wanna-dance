package measure

// ShareLink provides max-min allocation on one shared egress. Idle and individually capped
// streams return their unused share. Rates are in MiB/s.
func ShareLink(rates []float64, capacity float64) {
	pending := len(rates)
	for pending > 0 {
		share := capacity / float64(pending)
		freed := 0
		for i, v := range rates {
			if v >= 0 && v <= share {
				capacity -= v
				rates[i] = -v - 1
				freed++
			}
		}
		pending -= freed
		if freed == 0 {
			for i, v := range rates {
				if v >= 0 {
					rates[i] = share
				}
			}
			break
		}
	}
	for i, v := range rates {
		if v < 0 {
			rates[i] = -v - 1
		}
	}
}
