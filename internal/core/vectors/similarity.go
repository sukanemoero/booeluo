package vectors

import "math"

// DefaultSimilarityLimit is a conservative provisional cutoff, not a
// calibrated probability. Equivalent raw distances are used only when the
// space contract guarantees unit vectors. Unnormalized L2/inner product
// need an explicit per-space threshold before similarity is published.
func DefaultSimilarityLimit(s Space) *float64 {
	var d float64
	switch {
	case s.Metric == Cosine:
		d = 0.30
	case s.Metric == L2 && s.Normalization == NormL2:
		d = math.Sqrt(0.60)
	case s.Metric == InnerProduct && s.Normalization == NormL2:
		d = -0.70
	default:
		return nil
	}
	return &d
}

func ValidSimilarityLimit(s Space, d float64) bool {
	if math.IsNaN(d) || math.IsInf(d, 0) {
		return false
	}
	switch s.Metric {
	case Cosine:
		return d >= 0 && d <= 2
	case L2:
		return d >= 0 && (s.Normalization != NormL2 || d <= 2)
	case InnerProduct:
		return s.Normalization != NormL2 || (d >= -1 && d <= 1)
	default:
		return false
	}
}

// SimilarityEligible compares the actual raw metric, never a percentage.
func SimilarityEligible(s Space, limit *float64, d float64) bool {
	if limit == nil || !ValidSimilarityLimit(s, *limit) || math.IsNaN(d) || math.IsInf(d, 0) {
		return false
	}
	if s.Metric == Cosine && (d < 0 || d > 2) || s.Metric == L2 && d < 0 {
		return false
	}
	return d <= *limit
}
