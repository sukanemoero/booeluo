// Package mock is an offline QueryEmbedder for tests: fixed vectors per
// query text, or a deterministic digest-derived vector of the configured
// dimension. Its vectors carry no semantics.
package mock

import (
	"context"
	"crypto/sha256"
	"errors"
)

// Embedder is the mock query embedder.
type Embedder struct {
	// Fixed maps a query text to its vector.
	Fixed map[string][]float32
	// Dimension of digest-derived vectors for other texts (0: error).
	Dimension int
	Err       error
}

// EmbedQuery implements retrieval.QueryEmbedder.
func (m *Embedder) EmbedQuery(_ context.Context, profileID, text string) ([]float32, error) {
	if m.Err != nil {
		return nil, m.Err
	}
	if v, ok := m.Fixed[text]; ok {
		return append([]float32(nil), v...), nil
	}
	if m.Dimension < 1 {
		return nil, errors.New("mock embedder: unknown query")
	}
	h := sha256.Sum256([]byte(profileID + "\x00" + text))
	v := make([]float32, m.Dimension)
	for i := range v {
		v[i] = float32(int(h[i%32])-127) / 128
	}
	v[0] += 0.01
	return v, nil
}
