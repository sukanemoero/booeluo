package scoring

import (
	"math"
	"testing"
)

func closeTo(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
func TestTransforms(t *testing.T) {
	for _, tc := range []struct {
		m       MetricTransform
		d, want float64
	}{{"cosine", 0, 1}, {"cosine", 1, .5}, {"cosine", 2, 0}, {"l2", 3, .25}, {"inner_product", 0, .5}} {
		got, e := tc.m.Score(tc.d)
		if e != nil || !closeTo(got, tc.want) {
			t.Fatalf("%+v got %v %v", tc, got, e)
		}
	}
	for _, d := range []float64{-1, 3, math.NaN(), math.Inf(1)} {
		if _, e := MetricTransform("cosine").Score(d); e == nil {
			t.Fatalf("accepted %v", d)
		}
	}
	l := Logistic{Slope: 8, Midpoint: .5}
	a, _ := l.Score(.2)
	b, _ := l.Score(.8)
	if !(a > b && a < 1 && b > 0) {
		t.Fatal(a, b)
	}
	if _, e := (Logistic{Slope: -1}).Score(0); e == nil {
		t.Fatal("negative slope")
	}
}
func TestFusionIntervals(t *testing.T) {
	for _, name := range []string{"rrf", "weighted_rrf", "weighted_score", "product_distance"} {
		t.Run(name, func(t *testing.T) {
			f, _ := NewFusion(name)
			a, e := f.Combine([]Signal{{Weight: 1, Measured: true, Score: .9, Rank: 1}, {Weight: 1}})
			if e != nil || a.Coverage != .5 || a.Lower >= a.Upper || a.Lower < 0 || a.Upper > 1 {
				t.Fatal(a, e)
			}
			b, e := f.Combine([]Signal{{Weight: 1, Measured: true, Score: .9, Rank: 1}, {Weight: 1, Measured: true, Score: .8, Rank: 2}})
			if e != nil || b.Coverage != 1 || !closeTo(b.Lower, b.Upper) || b.Lower < a.Lower || b.Upper > a.Upper+1e-9 {
				t.Fatal(b, e)
			}
			z, _ := f.Combine([]Signal{{Weight: 1}, {Weight: 2}})
			if z.Lower != 0 || z.Upper != 1 || z.Coverage != 0 {
				t.Fatal(z)
			}
		})
	}
	f, _ := NewFusion("weighted_score")
	a, _ := f.Combine([]Signal{{Weight: 1, Measured: true, Score: .1, Rank: 2}, {Weight: 9, Measured: true, Score: .9, Rank: 1}})
	if !closeTo(a.Lower, .82) {
		t.Fatal(a)
	}
	p, _ := NewFusion("product_distance")
	b, _ := p.Combine([]Signal{{Weight: 1, Measured: true, Score: 1, Rank: 1}, {Weight: 1, Measured: true, Score: 0, Rank: 2}})
	if !closeTo(b.Lower, 1-math.Sqrt(.5)) {
		t.Fatal(b)
	}
	if _, e := f.Combine([]Signal{{Weight: math.NaN()}}); e == nil {
		t.Fatal("NaN weight")
	}
}
func TestEvaluation(t *testing.T) {
	m, e := Evaluate([]string{"miss", "yes"}, map[string]int{"yes": 2, "other": 1}, 2)
	if e != nil || m.Precision != .5 || m.Recall != .5 || m.MRR != .5 || !(m.NDCG > 0 && m.NDCG < 1) {
		t.Fatal(m, e)
	}
	if _, e := Evaluate([]string{"yes", "yes"}, map[string]int{"yes": 1}, 2); e == nil {
		t.Fatal("duplicate")
	}
}
func BenchmarkFusion(b *testing.B) {
	f, _ := NewFusion("weighted_score")
	x := []Signal{{1, true, .7, 1}, {2, true, .9, 2}, {1, false, 0, 0}, {3, true, .6, 8}, {1, true, .4, 3}, {1, true, .5, 7}}
	for i := 0; i < b.N; i++ {
		_, _ = f.Combine(x)
	}
}
