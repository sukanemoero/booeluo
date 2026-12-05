package jobs

import (
	"crypto/sha256"
	"encoding/binary"
)

// RequestHash returns a canonical SHA-256 over the ordered request identity
// fields (for example asset ID, asset revision, plan version and profile
// IDs). Each field is length-prefixed, so field boundaries are unambiguous:
// ("ab", "c") and ("a", "bc") hash differently.
//
// The hash binds an idempotency key to the request content: a replay with the
// same principal, scope, key and hash returns the existing job; the same key
// with a different hash is a conflict.
func RequestHash(fields ...string) [32]byte {
	h := sha256.New()
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(fields)))
	h.Write(n[:])
	for _, f := range fields {
		binary.BigEndian.PutUint64(n[:], uint64(len(f)))
		h.Write(n[:])
		h.Write([]byte(f))
	}
	var out [32]byte
	h.Sum(out[:0])
	return out
}
