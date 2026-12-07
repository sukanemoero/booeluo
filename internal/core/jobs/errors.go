package jobs

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Sentinel errors returned (wrapped) by domain checks and persistence
// adapters. Callers match them with errors.Is.
var (
	// ErrNotFound: the referenced record does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConflict: the request conflicts with existing durable state, e.g. an
	// idempotency key replayed with a different request, or different
	// content registered under an existing key.
	ErrConflict = errors.New("conflict")
	// ErrInvalidArgument: the input violates a domain rule.
	ErrInvalidArgument = errors.New("invalid argument")
	// ErrInvalidTransition: the requested state change is not legal from the
	// current durable state.
	ErrInvalidTransition = errors.New("invalid state transition")
	// ErrFenced: the caller's attempt is no longer the lease owner (another
	// owner or a newer fencing token holds or held the step).
	ErrFenced = errors.New("attempt fenced")
	// ErrLeaseLost: the caller still holds the latest token but its lease has
	// expired; the attempt must stop and leave recovery to reclaim.
	ErrLeaseLost = errors.New("lease lost")
	// ErrStaleDispatch: the dispatch generation does not match the step's
	// current generation; the message is obsolete.
	ErrStaleDispatch = errors.New("stale dispatch")
	// ErrCanceled: the job or step was canceled; results are not accepted.
	ErrCanceled = errors.New("canceled")
	// ErrInputInvalidated: the bound asset revision or generation is no longer
	// active; results for it are not accepted.
	ErrInputInvalidated = errors.New("input invalidated")
	// ErrQuarantined: the asset's stored content no longer matches its
	// verified digest (lifecycle integrity status changed); read paths
	// exclude or deny it and nothing is processed or sent for it.
	ErrQuarantined = errors.New("asset quarantined")
	// ErrInvalidVector: an embedding vector is malformed or does not match
	// the profile's dimension.
	ErrInvalidVector = errors.New("invalid vector")
	// ErrRetryable: transient DB conflict (deadlock or serialization
	// failure); nothing was committed. Retry the whole operation.
	ErrRetryable = errors.New("transient database conflict; retry the operation")
	// ErrInputMismatch: stored input bytes do not match the size or SHA-256
	// registered for the asset revision; they must not be used.
	ErrInputMismatch = errors.New("input content does not match the registered revision")
	// ErrInputUnavailable: no input storage is configured for the content's
	// source type.
	ErrInputUnavailable = errors.New("input source not available")
	// ErrInputTooLarge: the input exceeds the reader's size bound.
	ErrInputTooLarge = errors.New("input exceeds the size bound")
	// ErrStagingQuotaExceeded: storing a staged input would exceed the
	// configured staging quota.
	ErrStagingQuotaExceeded = errors.New("staging quota exceeded")
	// ErrStagingPrincipalQuotaExceeded: storing a staged input would
	// exceed the uploading principal's share of the staging quota
	// (api.uploads.max_bytes_per_principal / max_files_per_principal).
	ErrStagingPrincipalQuotaExceeded = errors.New("staging quota of the principal exceeded")
	// ErrStagingFull: the staging file system has no space left (ENOSPC or
	// a file system quota).
	ErrStagingFull = errors.New("staging file system full")
	// ErrCommitOutcomeUnknown: COMMIT failed without a definite answer;
	// the transaction may have been committed. Callers must not assume
	// either outcome (e.g. must not delete data the transaction would
	// reference).
	ErrCommitOutcomeUnknown = errors.New("commit outcome unknown")
	// ErrPlanSourceMismatch: the plan cannot be bound to an input of this
	// source type (PlanAcceptsSource). Returned together with
	// ErrInvalidArgument.
	ErrPlanSourceMismatch = errors.New("plan does not accept the input source type")
)

// ErrorCategory classifies an attempt failure for retry decisions.
type ErrorCategory string

// Error categories.
const (
	// CategoryTransient failures may succeed on a later attempt (timeouts,
	// unavailable dependencies, lost leases).
	CategoryTransient ErrorCategory = "transient"
	// CategoryPermanent failures will not succeed by retrying (invalid input,
	// incompatible profile, schema or authorization errors).
	CategoryPermanent ErrorCategory = "permanent"
)

// Valid reports whether c is a known category.
func (c ErrorCategory) Valid() bool {
	return c == CategoryTransient || c == CategoryPermanent
}

// Error-code and message bounds persisted with a failed attempt.
const (
	MaxErrorCodeLen    = 64
	MaxErrorMessageLen = 1024
)

// Error codes assigned by the persistence layer itself.
const (
	// CodeLeaseExpired is recorded when an expired lease is reclaimed.
	CodeLeaseExpired = "lease_expired"
	// CodeRedispatchExhausted: a queued step's dispatch was lost (dead
	// outbox row, or published but never claimed) and the redispatch budget
	// is used up. Terminal failure of category transient: an explicit job
	// retry may succeed once the broker or workers recover.
	CodeRedispatchExhausted = "redispatch_exhausted"
	// CodeDependencyFailed: the step was canceled because a dependency
	// failed (directly or transitively).
	CodeDependencyFailed = "dependency_failed"
	// CodeDependencyCanceled: the step was canceled because a dependency
	// was canceled.
	CodeDependencyCanceled = "dependency_canceled"
	// CodeDispatchInvalid: the step's dispatch message could not be built or
	// failed validation (a deterministic, permanent condition, e.g. a plan
	// step the envelope schema cannot express). The step fails instead of
	// being retried every tick.
	CodeDispatchInvalid = "dispatch_invalid"
	// CodeInputInvalidated: the step was superseded because its bound input
	// revision or asset generation is no longer active (or a dependency was
	// superseded for that reason).
	CodeInputInvalidated = "input_invalidated"
)

// Failure describes a failed attempt reported by its owner.
type Failure struct {
	Category ErrorCategory
	// Code is a short machine-readable code, e.g. "input_hash_mismatch".
	Code string
	// Message is a safe, human-readable reason. It must not contain
	// secrets, file system paths or image content.
	Message string
	// Class is the typed failure class (failure_class.go). Empty means
	// unclassified (legacy callers); when set, Category must equal
	// Class.Category().
	Class FailureClass
}

// Validate checks the failure fields. The code must match
// [a-z0-9_.]{1,MaxErrorCodeLen} (so it is ASCII without NUL bytes); the
// message must be valid UTF-8 without NUL bytes and at most
// MaxErrorMessageLen bytes.
func (f Failure) Validate() error {
	if !f.Category.Valid() {
		return fmt.Errorf("%w: error category %q", ErrInvalidArgument, f.Category)
	}
	if f.Class != "" && (!f.Class.Valid() || f.Class.Category() != f.Category) {
		return fmt.Errorf("%w: failure class %q does not match category %q", ErrInvalidArgument, f.Class, f.Category)
	}
	if !validCode(f.Code) {
		return fmt.Errorf("%w: error code must match [a-z0-9_.]{1,%d}", ErrInvalidArgument, MaxErrorCodeLen)
	}
	if len(f.Message) > MaxErrorMessageLen {
		return fmt.Errorf("%w: error message exceeds %d bytes", ErrInvalidArgument, MaxErrorMessageLen)
	}
	// PostgreSQL text cannot store NUL bytes or invalid UTF-8.
	if !utf8.ValidString(f.Message) || strings.IndexByte(f.Message, 0) >= 0 {
		return fmt.Errorf("%w: error message must be valid UTF-8 without NUL bytes", ErrInvalidArgument)
	}
	return nil
}

func validCode(s string) bool {
	if len(s) == 0 || len(s) > MaxErrorCodeLen {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}
