package scoring

import (
	"errors"
	"math"
	"sort"
)

// Metrics evaluates graded judgments on one ranked list. Missing judgments
// are excluded only by the caller's dataset policy; here they score zero.
// Repeated IDs cannot gain additional credit. Recall denominator counts
// ALL judged positive IDs, not only the returned list. No external calls.
type Metrics struct {
	Precision float64 `json:"precision_at_k"`
	Recall    float64 `json:"recall_at_k"`
	MRR       float64 `json:"mrr_at_k"`
	NDCG      float64 `json:"ndcg_at_k"`
}

func Evaluate(ranked []string, grades map[string]int, k int) (Metrics, error) {
	if k < 1 || k > 10000 {
		return Metrics{}, errors.New("invalid k")
	}
	ideal := make([]int, 0, len(grades))
	positive := 0
	for _, g := range grades {
		if g < 0 || g > 4 {
			return Metrics{}, errors.New("invalid relevance grade")
		}
		if g > 0 {
			positive++
		}
		ideal = append(ideal, g)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(ideal)))
	gain := func(g, i int) float64 { return (math.Exp2(float64(g)) - 1) / math.Log2(float64(i)+2) }
	var dcg, idcg float64
	hits := 0
	out := Metrics{}
	seen := map[string]bool{}
	for i, id := range ranked {
		if i >= k {
			break
		}
		if seen[id] {
			return Metrics{}, errors.New("duplicate ranked id")
		}
		seen[id] = true
		g := grades[id]
		dcg += gain(g, i)
		if g > 0 {
			hits++
			if out.MRR == 0 {
				out.MRR = 1 / float64(i+1)
			}
		}
	}
	for i, g := range ideal {
		if i >= k {
			break
		}
		idcg += gain(g, i)
	}
	out.Precision = float64(hits) / float64(k)
	if positive > 0 {
		out.Recall = float64(hits) / float64(positive)
	}
	if idcg > 0 {
		out.NDCG = dcg / idcg
	}
	return out, nil
}
