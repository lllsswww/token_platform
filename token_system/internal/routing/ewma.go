package routing

import "math"

const ewmaAlpha = 0.2

func blendEWMA(prev int64, hasPrev bool, sample int64) int64 {
	if sample < 0 {
		sample = 0
	}
	if !hasPrev || prev < 0 {
		return sample
	}
	v := ewmaAlpha*float64(sample) + (1-ewmaAlpha)*float64(prev)
	if v < 0 {
		return 0
	}
	return int64(math.Round(v))
}
