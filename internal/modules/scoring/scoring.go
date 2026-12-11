// Package scoring implements pure numerical transformations and fusion.
// It knows nothing about providers, HTTP, jobs or persistence. All scores
// are bounded ranking utilities, NOT certified probabilities or identity.
package scoring

import (
	"errors"
	"math"
)

const RankConstant = 60

// Transform is replaceable independently of the fusion policy.
type Transform interface {
	Name() string
	Score(distance float64) (float64, error)
}

type MetricTransform string

func (m MetricTransform) Name() string { return "metric_" + string(m) + ".v1" }
func (m MetricTransform) Score(d float64) (float64, error) {
	if !finite(d) {
		return 0, errors.New("non-finite distance")
	}
	switch m {
	case "cosine":
		// Accept tiny numerical roundoff only. pgvector cosine is 0..2.
		if d < -1e-6 || d > 2+1e-6 {
			return 0, errors.New("cosine distance outside range")
		}
		return clamp(1 - d/2), nil
	case "l2":
		if d < 0 {
			return 0, errors.New("negative L2 distance")
		}
		return 1 / (1 + d), nil
	case "inner_product":
		// pgvector <#> returns NEGATIVE inner product.
		return sigmoid(-d), nil
	default:
		return 0, errors.New("unsupported metric")
	}
}

// Logistic is a monotone transformation with externally fitted parameters.
// Fitting/evaluation is offline. Caller must bind parameters to exact space
// and query profile; a sample ID is not proof of good calibration.
type Logistic struct{ Slope, Midpoint float64 }

func (l Logistic) Name() string { return "logistic_supplied.v1" }
func (l Logistic) Validate() error {
	if !finite(l.Slope) || l.Slope <= 0 || l.Slope > 1e6 || !finite(l.Midpoint) || math.Abs(l.Midpoint) > 1e9 {
		return errors.New("invalid logistic parameters")
	}
	return nil
}
func (l Logistic) Score(d float64) (float64, error) {
	if err := l.Validate(); err != nil {
		return 0, err
	}
	if !finite(d) {
		return 0, errors.New("non-finite distance")
	}
	return sigmoid(l.Slope * (l.Midpoint - d)), nil
}

func sigmoid(x float64) float64 {
	if x >= 0 {
		return 1 / (1 + math.Exp(-x))
	}
	e := math.Exp(x)
	return e / (1 + e)
}
func finite(x float64) bool   { return !math.IsNaN(x) && !math.IsInf(x, 0) }
func clamp(x float64) float64 { return math.Max(0, math.Min(1, x)) }

// Signal holds one view's evidence. Missing is explicit; no score is read
// when Measured is false. A measured zero lexical match has rank zero and
// contributes zero in rank fusion. Other measured ranks start at one.
type Signal struct {
	Weight   float64
	Measured bool
	Score    float64
	Rank     int
}

type Interval struct{ Lower, Upper, Coverage float64 }

// Fusion is statically selected at composition time/request planning.
// Every implementation uses all selected weights as denominator, reports
// a pessimistic lower bound and optimistic upper bound for missing views.
type Fusion interface {
	Name() string
	Combine([]Signal) (Interval, error)
}

type strategy string

func (s strategy) Name() string { return string(s) }
func NewFusion(name string) (Fusion, error) {
	switch name {
	case "rrf", "weighted_rrf", "weighted_score", "product_distance":
		return strategy(name), nil
	default:
		return nil, errors.New("unknown fusion strategy")
	}
}
func (s strategy) Combine(xs []Signal) (Interval, error) {
	var total, measured, low, high float64
	if len(xs) == 0 || len(xs) > 8 {
		return Interval{}, errors.New("invalid number of signals")
	}
	for _, x := range xs {
		if !finite(x.Weight) || x.Weight <= 0 || x.Weight > 1e6 {
			return Interval{}, errors.New("invalid signal weight")
		}
		w := x.Weight
		if s == "rrf" {
			w = 1
		}
		total += w
		if !x.Measured {
			if s == "product_distance" {
				low += w
			} else {
				high += w
			}
			continue
		}
		if !finite(x.Score) || x.Score < 0 || x.Score > 1 || x.Rank < 0 {
			return Interval{}, errors.New("invalid measured signal")
		}
		measured += w
		v := x.Score
		switch s {
		case "rrf", "weighted_rrf":
			v = 0
			if x.Rank > 0 {
				v = float64(RankConstant+1) / (float64(RankConstant) + float64(x.Rank))
			}
		case "product_distance":
			v = (1 - v) * (1 - v)
		}
		low += w * v
		high += w * v
	}
	if s == "product_distance" {
		return Interval{clamp(1 - math.Sqrt(low/total)), clamp(1 - math.Sqrt(high/total)), clamp(measured / total)}, nil
	}
	return Interval{clamp(low / total), clamp(high / total), clamp(measured / total)}, nil
}
