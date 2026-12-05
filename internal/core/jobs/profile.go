package jobs

import (
	"fmt"
	"regexp"
	"strconv"
)

// Capability is what a provider profile produces.
type Capability string

// Capabilities known in P0.
const (
	CapabilityEmbedding Capability = "embedding"
)

var (
	profileIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	// profileTextRe bounds free-form identity fields (provider, model,
	// revision, preprocessing fingerprint): printable ASCII without spaces.
	profileTextRe = regexp.MustCompile(`^[\x21-\x7e]{1,128}$`)
)

// Profile is an immutable provider profile. Every accepted job binds the
// profiles its plan uses, so a profile is never updated in place: a changed
// model, revision, dimension or preprocessing requires a new profile ID.
// Profiles never carry credentials or endpoints with secrets.
type Profile struct {
	ID                       string
	Capability               Capability
	Provider                 string
	Model                    string
	ModelRevision            string
	Dimension                int
	PreprocessingFingerprint string
}

// Validate checks every field.
func (p Profile) Validate() error {
	if !profileIDRe.MatchString(p.ID) {
		return fmt.Errorf("%w: profile id %q must match %s", ErrInvalidArgument, p.ID, profileIDRe)
	}
	if p.Capability != CapabilityEmbedding {
		return fmt.Errorf("%w: profile capability %q is not supported", ErrInvalidArgument, p.Capability)
	}
	for name, v := range map[string]string{
		"provider": p.Provider, "model": p.Model, "model revision": p.ModelRevision,
		"preprocessing fingerprint": p.PreprocessingFingerprint,
	} {
		if !profileTextRe.MatchString(v) {
			return fmt.Errorf("%w: profile %s must be 1..128 printable ASCII characters without spaces", ErrInvalidArgument, name)
		}
	}
	if p.Dimension < 1 || p.Dimension > MaxVectorDimension {
		return fmt.Errorf("%w: profile dimension %d out of range 1..%d", ErrInvalidArgument, p.Dimension, MaxVectorDimension)
	}
	return nil
}

// Fingerprint is a canonical hash of the profile's full immutable identity.
// Re-registering a profile is idempotent only when fingerprints match.
func (p Profile) Fingerprint() [32]byte {
	return RequestHash("profile.v1", p.ID, string(p.Capability), p.Provider, p.Model,
		p.ModelRevision, strconv.Itoa(p.Dimension), p.PreprocessingFingerprint)
}

// ValidProfileID reports whether s is a valid provider profile ID.
func ValidProfileID(s string) bool { return profileIDRe.MatchString(s) }
