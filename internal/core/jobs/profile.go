package jobs

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
)

// Capability is what a provider profile produces.
type Capability string

// Capabilities. P0 knew only embedding; the others (S1) are capability
// contracts a provider profile can bind. Binding a capability does not
// claim that a provider supports it: adapters verify that by probes.
const (
	CapabilityEmbedding  Capability = "embedding"
	CapabilityVision     Capability = "vision"
	CapabilityRerank     Capability = "rerank"
	CapabilityComparison Capability = "comparison"
	CapabilityDetection  Capability = "detection"
	CapabilityOCR        Capability = "ocr"
	CapabilityTagger     Capability = "tagger"
)

// Valid reports whether c is a known capability.
func (c Capability) Valid() bool {
	switch c {
	case CapabilityEmbedding, CapabilityVision, CapabilityRerank, CapabilityComparison,
		CapabilityDetection, CapabilityOCR, CapabilityTagger:
		return true
	}
	return false
}

// MaxProfileParamsBytes bounds Profile.Params.
const MaxProfileParamsBytes = 8 << 10

var connectionNameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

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
	ID            string
	Capability    Capability
	Provider      string
	Model         string
	ModelRevision string
	// Dimension is the vector dimension of an embedding profile; it must
	// be 0 for every other capability.
	Dimension                int
	PreprocessingFingerprint string

	// Extension fields (S1). All empty keeps the P0 identity (and the
	// profile.v1 fingerprint) unchanged.

	// Connection names the administrator-configured provider connection
	// (endpoint, auth, TLS live in configuration, never in the profile).
	Connection string
	// ContractVersion names the request/response contract (dialect,
	// prompt/schema version) the adapter uses.
	ContractVersion string
	// Params is the canonical JSON object (CanonicalParams) of bounded
	// request parameters that change results, e.g. output dimension,
	// reasoning off, max output tokens. Never credentials.
	Params string
}

// Validate checks every field.
func (p Profile) Validate() error {
	if !profileIDRe.MatchString(p.ID) {
		return fmt.Errorf("%w: profile id %q must match %s", ErrInvalidArgument, p.ID, profileIDRe)
	}
	if !p.Capability.Valid() {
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
	if p.Capability == CapabilityEmbedding {
		if p.Dimension < 1 || p.Dimension > MaxVectorDimension {
			return fmt.Errorf("%w: profile dimension %d out of range 1..%d", ErrInvalidArgument, p.Dimension, MaxVectorDimension)
		}
	} else if p.Dimension != 0 {
		return fmt.Errorf("%w: only embedding profiles have a dimension", ErrInvalidArgument)
	}
	if p.Connection != "" && !connectionNameRe.MatchString(p.Connection) {
		return fmt.Errorf("%w: profile connection %q must match %s", ErrInvalidArgument, p.Connection, connectionNameRe)
	}
	if p.ContractVersion != "" && !profileTextRe.MatchString(p.ContractVersion) {
		return fmt.Errorf("%w: profile contract version must be 1..128 printable ASCII characters without spaces", ErrInvalidArgument)
	}
	if p.Params != "" {
		if len(p.Params) > MaxProfileParamsBytes {
			return fmt.Errorf("%w: profile params exceed %d bytes", ErrInvalidArgument, MaxProfileParamsBytes)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(p.Params), &m); err != nil || m == nil {
			return fmt.Errorf("%w: profile params must be a JSON object", ErrInvalidArgument)
		}
		if c, err := CanonicalParams(m); err != nil || c != p.Params {
			return fmt.Errorf("%w: profile params must be canonical (CanonicalParams)", ErrInvalidArgument)
		}
	}
	return nil
}

// CanonicalParams returns the canonical JSON form of profile parameters:
// compact, keys sorted (encoding/json map order).
func CanonicalParams(m map[string]any) (string, error) {
	if m == nil {
		return "", fmt.Errorf("%w: profile params must be an object", ErrInvalidArgument)
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", fmt.Errorf("%w: profile params: %v", ErrInvalidArgument, err)
	}
	return string(b), nil
}

// legacyShape reports whether p uses only the P0 identity fields.
func (p Profile) legacyShape() bool {
	return p.Capability == CapabilityEmbedding && p.Connection == "" && p.ContractVersion == "" && p.Params == ""
}

// Fingerprint is a canonical hash of the profile's full immutable identity.
// Re-registering a profile is idempotent only when fingerprints match.
//
// Profiles with only the P0 fields keep the profile.v1 encoding, so the
// fingerprints already stored for them stay valid; any other profile uses
// profile.v2, which also covers the extension fields.
func (p Profile) Fingerprint() [32]byte {
	if p.legacyShape() {
		return RequestHash("profile.v1", p.ID, string(p.Capability), p.Provider, p.Model,
			p.ModelRevision, strconv.Itoa(p.Dimension), p.PreprocessingFingerprint)
	}
	return RequestHash("profile.v2", p.ID, string(p.Capability), p.Provider, p.Model,
		p.ModelRevision, strconv.Itoa(p.Dimension), p.PreprocessingFingerprint,
		p.Connection, p.ContractVersion, p.Params)
}

// ValidProfileID reports whether s is a valid provider profile ID.
func ValidProfileID(s string) bool { return profileIDRe.MatchString(s) }
