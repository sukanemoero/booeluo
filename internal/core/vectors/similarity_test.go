package vectors

import (
	"math"
	"testing"
)

func TestSimilarityLimitByMetric(t *testing.T) {
	for _, tc := range []struct {
		space Space
		near, far float64
	}{
		{Space{Metric: Cosine, Normalization: NormNone}, 0.30, 0.301},
		{Space{Metric: L2, Normalization: NormL2}, 0.7, 0.8},
		{Space{Metric: InnerProduct, Normalization: NormL2}, -0.8, -0.6},
	} {
		limit := DefaultSimilarityLimit(tc.space)
		if !SimilarityEligible(tc.space, limit, tc.near) || SimilarityEligible(tc.space, limit, tc.far) {
			t.Fatalf("metric %s: cutoff %v", tc.space.Metric, limit)
		}
		for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			if SimilarityEligible(tc.space, limit, bad) || ValidSimilarityLimit(tc.space, bad) {
				t.Fatal("non-finite distance accepted")
			}
		}
	}
	for _, metric := range []Metric{L2, InnerProduct} {
		s := Space{Metric: metric, Normalization: NormNone}
		if DefaultSimilarityLimit(s) != nil || SimilarityEligible(s, nil, 0) {
			t.Fatal("unconfigured metric must not publish neighbors")
		}
		d := 0.1
		if !SimilarityEligible(s, &d, 0.05) || SimilarityEligible(s, &d, 0.2) {
			t.Fatal("explicit threshold ignored")
		}
	}
}
