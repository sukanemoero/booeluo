package jobs

import (
	"fmt"
	"math"
)

// MaxVectorDimension is the largest embedding dimension accepted. It matches
// the pgvector `vector` type limit.
const MaxVectorDimension = 16000

// ValidateVector checks that v is a usable embedding for a profile with the
// given dimension: the length matches, every component is finite, and the
// vector is not all zeros. Errors wrap ErrInvalidVector.
func ValidateVector(v []float32, dimension int) error {
	if dimension < 1 || dimension > MaxVectorDimension {
		return fmt.Errorf("%w: profile dimension %d out of range 1..%d", ErrInvalidVector, dimension, MaxVectorDimension)
	}
	if len(v) != dimension {
		return fmt.Errorf("%w: length %d does not match profile dimension %d", ErrInvalidVector, len(v), dimension)
	}
	nonZero := false
	for i, x := range v {
		f := float64(x)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return fmt.Errorf("%w: component %d is not finite", ErrInvalidVector, i)
		}
		if x != 0 {
			nonZero = true
		}
	}
	if !nonZero {
		return fmt.Errorf("%w: zero vector", ErrInvalidVector)
	}
	return nil
}
