// SPDX-License-Identifier: AGPL-3.0-only

package stats

import (
	"math"
	"math/rand/v2"
	"sort"
)

// BootstrapMean returns the mean of the values in clusters and a 95% percentile
// bootstrap interval for it.
//
// It resamples whole CLUSTERS with replacement, not single values. Values in
// one cluster (two questions about one subject, say) rise and fall together, so
// treating them as independent would report an interval that is too narrow, and
// a gate that reads the interval's lower end would pass on evidence it does not
// have. With one value per cluster this is the ordinary bootstrap.
//
// The seed is fixed by the caller, so that the same data gives the same
// interval. Returns NaN for all three when there are no values: no evidence is
// not a mean of zero.
func BootstrapMean(clusters [][]float64, resamples int, seed uint64) (mean, lo, hi float64) {
	type part struct {
		sum float64
		n   int
	}
	var parts []part
	var all part
	for _, c := range clusters {
		if len(c) == 0 {
			continue
		}
		p := part{n: len(c)}
		for _, v := range c {
			p.sum += v
		}
		parts = append(parts, p)
		all.sum += p.sum
		all.n += p.n
	}
	if all.n == 0 || resamples <= 0 {
		return math.NaN(), math.NaN(), math.NaN()
	}
	rng := rand.New(rand.NewPCG(seed, 0)) //nolint:gosec // resampling, not a secret
	means := make([]float64, resamples)
	for i := range means {
		var s part
		for range parts {
			p := parts[rng.IntN(len(parts))]
			s.sum += p.sum
			s.n += p.n
		}
		means[i] = s.sum / float64(s.n)
	}
	sort.Float64s(means)
	at := func(q float64) float64 { return means[int(math.Round(q*float64(resamples-1)))] }
	return all.sum / float64(all.n), at(0.025), at(0.975)
}
