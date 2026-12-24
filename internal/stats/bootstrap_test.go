// SPDX-License-Identifier: AGPL-3.0-only

package stats

import (
	"math"
	"testing"
)

func TestBootstrapMean(t *testing.T) {
	t.Run("no values is no evidence, not zero", func(t *testing.T) {
		for _, c := range [][][]float64{nil, {{}, {}}} {
			if m, lo, hi := BootstrapMean(c, 100, 1); !math.IsNaN(m) || !math.IsNaN(lo) || !math.IsNaN(hi) {
				t.Errorf("BootstrapMean(%v) = %v [%v, %v], want NaN", c, m, lo, hi)
			}
		}
	})

	t.Run("close to the normal interval on independent values", func(t *testing.T) {
		// 200 of 400 successes: the textbook interval is 0.5 +/- 0.049.
		var c [][]float64
		for i := range 400 {
			c = append(c, []float64{float64(i % 2)})
		}
		m, lo, hi := BootstrapMean(c, 4000, 1)
		if m != 0.5 || math.Abs(lo-0.451) > 0.006 || math.Abs(hi-0.549) > 0.006 {
			t.Errorf("got %v [%v, %v], want 0.5 [0.451, 0.549]", m, lo, hi)
		}
	})

	t.Run("values that move together widen the interval", func(t *testing.T) {
		// The same 40 values, once as independent ones and once in 4 clusters of
		// ten equal values. Only 4 things were observed the second time.
		var single, clustered [][]float64
		for i := range 4 {
			var c []float64
			for range 10 {
				single = append(single, []float64{float64(i % 2)})
				c = append(c, float64(i%2))
			}
			clustered = append(clustered, c)
		}
		_, lo1, hi1 := BootstrapMean(single, 2000, 1)
		_, lo2, hi2 := BootstrapMean(clustered, 2000, 1)
		if hi2-lo2 < 2*(hi1-lo1) {
			t.Errorf("clustered interval %v is not much wider than the independent one %v", hi2-lo2, hi1-lo1)
		}
	})

	t.Run("the same seed gives the same interval", func(t *testing.T) {
		c := [][]float64{{0.1, 0.4}, {0.9}, {0.3, 0.2, 0.8}}
		m1, lo1, hi1 := BootstrapMean(c, 500, 7)
		m2, lo2, hi2 := BootstrapMean(c, 500, 7)
		if m1 != m2 || lo1 != lo2 || hi1 != hi2 {
			t.Error("not deterministic")
		}
	})
}
