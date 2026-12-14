package graph

import (
	"context"
	"testing"

	"github.com/sukanemoero/booeluo/internal/core/knowledge"
	"github.com/sukanemoero/booeluo/internal/core/vectors"
)

type similarityTestStore struct {
	Store
	space vectors.Space
	limit *float64
	saved knowledge.SimilarityGeneration
}

func (s *similarityTestStore) Space(context.Context, string) (vectors.Space, [32]byte, error) {
	return s.space, s.space.Fingerprint(), nil
}
func (s *similarityTestStore) SimilarityLimit(context.Context, string) (*float64, error) { return s.limit, nil }
func (s *similarityTestStore) SpaceVectors(context.Context, string, []vectors.InputScope, int) ([]knowledge.SpaceVector, error) {
	return []knowledge.SpaceVector{{AssetID: "a", EmbeddingID: "ea", Vector: []float32{1, 0}}}, nil
}
func (s *similarityTestStore) NearestVisible(_ context.Context, q vectors.Query, _ knowledge.Viewer, fetch int) ([]vectors.Hit, error) {
	return []vectors.Hit{{AssetID: "b", EmbeddingID: "eb", Distance: 0.05}, {AssetID: "c", EmbeddingID: "ec", Distance: 0.30}, {AssetID: "d", EmbeddingID: "ed", Distance: 0.80}}[:fetch], nil
}
func (s *similarityTestStore) SaveSimilarityGeneration(_ context.Context, g knowledge.SimilarityGeneration) (string, error) {
	s.saved = g
	s.limit = g.Params["max_distance"].(*float64)
	return "generation", nil
}
func TestThresholdedTopKPreservesSpacePolicy(t *testing.T) {
	s := &similarityTestStore{space: vectors.Space{ID:"test", Dimension:2, Metric:vectors.Cosine, Normalization:vectors.NormNone}}
	g := New(s, Options{})
	ctx := context.Background()
	if _, n, err := g.BuildSimilarity(ctx, "test", 3); err != nil || n != 2 || len(s.saved.Edges) != 2 {
		t.Fatalf("default: %d %v", n, err)
	}
	if _, n, err := g.BuildSimilarity(ctx, "test", 1); err != nil || n != 1 {
		t.Fatalf("top-k bound: %d %v", n, err)
	}
	limit := 0.10
	if _, n, err := g.BuildSimilarityWithDistance(ctx, "test", 3, &limit); err != nil || n != 1 {
		t.Fatalf("override: %d %v", n, err)
	}
	if _, n, err := g.BuildSimilarity(ctx, "test", 3); err != nil || n != 1 || !s.saved.PreserveLimit {
		t.Fatalf("automatic rebuild must preserve override: %d %v", n, err)
	}
	limit = 0.01
	if _, n, err := g.BuildSimilarityWithDistance(ctx, "test", 3, &limit); err != nil || n != 0 {
		t.Fatalf("no forced neighbors: %d %v", n, err)
	}
}
