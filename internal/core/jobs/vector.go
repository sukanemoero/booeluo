package jobs

import (
	"fmt"
	"math"
)

// MaxVectorDimension is the largest embedding dimension accepted. It matches
// the pgvector `vector` type limit.
const MaxVectorDimension = 16000

// minNormalFloat32 is the smallest positive normal float32 (2^-126).
const minNormalFloat32 = 0x1p-126

// ValidateVector checks that v is a usable embedding for a profile with the
// given dimension: the length matches, every component is finite and either
// zero or a normal float32 (no subnormals), and the vector is not all zeros.
// Errors wrap ErrInvalidVector.
//
// Subnormal components are rejected because pgvector parses its text input
// with the platform strtof: depending on the C library and pgvector version,
// an underflowing value is reported as a range error (SQLSTATE 22003) or
// flushed, so it cannot be relied on to round-trip. pgvector 0.8.7 on glibc
// accepts them, but they carry no useful signal in an embedding. Every
// finite normal float32 formatted by the postgres adapter round-trips.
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
			if math.Abs(f) < minNormalFloat32 {
				return fmt.Errorf("%w: component %d is subnormal", ErrInvalidVector, i)
			}
			nonZero = true
		}
	}
	if !nonZero {
		return fmt.Errorf("%w: zero vector", ErrInvalidVector)
	}
	return nil
}
