package jobs

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// RequestHash returns a canonical SHA-256 over the ordered fields. Each field
// is length-prefixed and the field count is bound, so field boundaries are
// unambiguous: ("ab", "c") and ("a", "bc") hash differently.
//
// It is the low-level primitive. Job submissions must build their hash with
// JobRequest.Hash, which fixes the set of covered fields so callers cannot
// omit one.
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

// JobRequest is the request content an idempotency key is bound to
// (NewJob.RequestHash). A replay with the same principal, scope, key and
// hash returns the existing job; the same key with a different hash is
// jobs.ErrConflict. The hash must therefore cover every input that changes
// what the job does, and nothing else:
//
//   - AssetID and AssetRevision: the bound input revision.
//   - PlanVersion: the fixed execution plan.
//   - ProfileBindings: the provider profile pinned for each step that uses
//     one (step name -> profile ID).
//   - Options: any further request option that changes the outcome (for
//     example a future "force rerun" flag). P0 has none; nil and empty are
//     equivalent.
//
// Principal, scope and idempotency key are not hashed: they form the key the
// hash is bound to. Map order does not matter: entries are hashed sorted by
// key.
type JobRequest struct {
	AssetID         string
	AssetRevision   int
	PlanVersion     string
	ProfileBindings map[string]string
	Options         map[string]string
}

// requestHashVersion versions the canonical encoding of JobRequest.Hash.
const requestHashVersion = "job_request.v1"

// ProfileBindings returns the step name -> profile ID bindings of steps, for
// JobRequest.ProfileBindings. Steps without a profile are omitted.
func ProfileBindings(steps []StepSpec) map[string]string {
	out := make(map[string]string, len(steps))
	for _, s := range steps {
		if s.ProfileID != "" {
			out[s.Name] = s.ProfileID
		}
		// A fan-out child template's profile is part of what the job does.
		// The key "<parent>/<child>" cannot collide with a step name ('/'
		// is not allowed in step names); plans without fan-out keep their
		// bindings (and request hashes) unchanged.
		if f := s.FanOut; f != nil && f.Child.ProfileID != "" {
			out[s.Name+"/"+f.Child.Name] = f.Child.ProfileID
		}
	}
	return out
}

// Hash validates r and returns its canonical request hash.
func (r JobRequest) Hash() ([32]byte, error) {
	if r.AssetID == "" {
		return [32]byte{}, fmt.Errorf("%w: request hash: asset id is required", ErrInvalidArgument)
	}
	if r.AssetRevision < 1 {
		return [32]byte{}, fmt.Errorf("%w: request hash: asset revision must be positive", ErrInvalidArgument)
	}
	if !planVersionRe.MatchString(r.PlanVersion) {
		return [32]byte{}, fmt.Errorf("%w: request hash: plan version %q is invalid", ErrInvalidArgument, r.PlanVersion)
	}
	for step, profile := range r.ProfileBindings {
		if !validBindingKey(step) || !profileIDRe.MatchString(profile) {
			return [32]byte{}, fmt.Errorf("%w: request hash: invalid profile binding %q -> %q", ErrInvalidArgument, step, profile)
		}
	}
	for k := range r.Options {
		if k == "" {
			return [32]byte{}, fmt.Errorf("%w: request hash: empty option name", ErrInvalidArgument)
		}
	}
	fields := []string{requestHashVersion, r.AssetID, strconv.Itoa(r.AssetRevision), r.PlanVersion}
	fields = appendSorted(fields, "profile_bindings", r.ProfileBindings)
	fields = appendSorted(fields, "options", r.Options)
	return RequestHash(fields...), nil
}

// appendSorted appends a section label, the entry count and the entries
// sorted by key.
func appendSorted(fields []string, label string, m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	fields = append(fields, label, strconv.Itoa(len(keys)))
	for _, k := range keys {
		fields = append(fields, k, m[k])
	}
	return fields
}

// UploadRequest is the request content an idempotency key of a staged
// upload (POST /v1/uploads) is bound to. Unlike JobRequest it does not name
// an asset: every accepted upload registers a new asset, so the content
// identity stands in for it:
//
//   - SHA256 and Size: the verified uploaded bytes.
//   - Format: the detected image format.
//   - PlanVersion and ProfileBindings: the fixed execution plan.
//   - Options: further outcome-changing request options (none in P0).
type UploadRequest struct {
	SHA256          [32]byte
	Size            int64
	Format          string
	PlanVersion     string
	ProfileBindings map[string]string
	Options         map[string]string
}

// uploadHashVersion versions the canonical encoding of UploadRequest.Hash.
const uploadHashVersion = "upload_request.v1"

// Hash validates r and returns its canonical request hash.
func (r UploadRequest) Hash() ([32]byte, error) {
	if r.SHA256 == ([32]byte{}) {
		return [32]byte{}, fmt.Errorf("%w: upload hash: content digest is missing", ErrInvalidArgument)
	}
	if r.Size < 1 {
		return [32]byte{}, fmt.Errorf("%w: upload hash: size must be positive", ErrInvalidArgument)
	}
	if r.Format == "" {
		return [32]byte{}, fmt.Errorf("%w: upload hash: format is required", ErrInvalidArgument)
	}
	if !planVersionRe.MatchString(r.PlanVersion) {
		return [32]byte{}, fmt.Errorf("%w: upload hash: plan version %q is invalid", ErrInvalidArgument, r.PlanVersion)
	}
	for step, profile := range r.ProfileBindings {
		if !validBindingKey(step) || !profileIDRe.MatchString(profile) {
			return [32]byte{}, fmt.Errorf("%w: upload hash: invalid profile binding %q -> %q", ErrInvalidArgument, step, profile)
		}
	}
	for k := range r.Options {
		if k == "" {
			return [32]byte{}, fmt.Errorf("%w: upload hash: empty option name", ErrInvalidArgument)
		}
	}
	fields := []string{uploadHashVersion, hex.EncodeToString(r.SHA256[:]), strconv.FormatInt(r.Size, 10), r.Format, r.PlanVersion}
	fields = appendSorted(fields, "profile_bindings", r.ProfileBindings)
	fields = appendSorted(fields, "options", r.Options)
	return RequestHash(fields...), nil
}

// validBindingKey accepts a step name or "<parent>/<child>" (a fan-out
// child template binding, see ProfileBindings).
func validBindingKey(k string) bool {
	if parent, child, ok := strings.Cut(k, "/"); ok {
		return stepNameRe.MatchString(parent) && stepNameRe.MatchString(child)
	}
	return stepNameRe.MatchString(k)
}
