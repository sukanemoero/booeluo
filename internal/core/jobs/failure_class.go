package jobs

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// FailureClass is the typed failure class (S1) recorded with an attempt
// failure, next to the coarse ErrorCategory that drives the existing retry
// decision. Each class has exactly one category and a default next action,
// so adapters never have to guess a retry policy. An inconclusive
// interpretation (e.g. "cannot tell whether these are the same character")
// is a valid result, never a failure class.
type FailureClass string

// Failure classes.
const (
	// ClassInvalidInput: the input violates a contract (format, limits,
	// schema, invalid model output). Reject; no downstream call.
	ClassInvalidInput FailureClass = "invalid_input"
	// ClassSecurityRejected: the security gate rejected the input (scan
	// positive, policy). Reject; no downstream mutation or external call.
	ClassSecurityRejected FailureClass = "security_rejected"
	// ClassTransient: network/timeout/429/5xx or a lost dependency;
	// bounded durable backoff.
	ClassTransient FailureClass = "transient"
	// ClassBlockedAuthPaymentConfig: authentication, payment/budget or
	// configuration problem. Block the affected profile/backend; never
	// repeat identical paid attempts.
	ClassBlockedAuthPaymentConfig FailureClass = "blocked_auth_payment_config"
	// ClassUnsupportedCapability: the provider/profile cannot do what the
	// step needs (modality, endpoint). A capability block, never an
	// automatic substitution.
	ClassUnsupportedCapability FailureClass = "unsupported_capability"
	// ClassDataIntegrity: stored data does not match its recorded identity
	// (hash mismatch, inconsistent manifest). Stop and review.
	ClassDataIntegrity FailureClass = "data_integrity"
	// ClassResourcePressure: a bounded local resource (capacity, quota,
	// memory/pixels, disk) is exhausted; backpressure and retry later,
	// accepted work preserved.
	ClassResourcePressure FailureClass = "resource_pressure"
	// ClassAmbiguousExternalMutation: an external mutation (Booru upload,
	// tag write) may or may not have happened. Reconcile; never blindly
	// repeat.
	ClassAmbiguousExternalMutation FailureClass = "ambiguous_external_mutation"
)

// FailureClasses lists every class in a stable order.
var FailureClasses = []FailureClass{
	ClassInvalidInput, ClassSecurityRejected, ClassTransient, ClassBlockedAuthPaymentConfig,
	ClassUnsupportedCapability, ClassDataIntegrity, ClassResourcePressure, ClassAmbiguousExternalMutation,
}

// Valid reports whether c is a known class.
func (c FailureClass) Valid() bool {
	for _, k := range FailureClasses {
		if c == k {
			return true
		}
	}
	return false
}

// Category is the retry category of the class: transient and
// resource_pressure are transient, every other class is permanent (an
// ambiguous mutation is resolved by reconciliation, not by a retry).
func (c FailureClass) Category() ErrorCategory {
	if c == ClassTransient || c == ClassResourcePressure {
		return CategoryTransient
	}
	return CategoryPermanent
}

// NextAction is the safe, public hint of what happens next.
type NextAction string

// Next actions.
const (
	NextNone           NextAction = "none"
	NextRetryScheduled NextAction = "retry_scheduled"
	NextReconcile      NextAction = "reconcile"
	NextOperatorAction NextAction = "operator_action"
	NextRescan         NextAction = "rescan"
	NextReview         NextAction = "review"
)

// Valid reports whether a is known.
func (a NextAction) Valid() bool {
	switch a {
	case NextNone, NextRetryScheduled, NextReconcile, NextOperatorAction, NextRescan, NextReview:
		return true
	}
	return false
}

// DefaultNextAction is the class's next action when no retry is scheduled.
func (c FailureClass) DefaultNextAction() NextAction {
	switch c {
	case ClassAmbiguousExternalMutation:
		return NextReconcile
	case ClassBlockedAuthPaymentConfig, ClassUnsupportedCapability:
		return NextOperatorAction
	case ClassDataIntegrity:
		return NextReview
	}
	return NextNone
}

// MaxSafeMessageLen bounds the public message of a SafeError.
const MaxSafeMessageLen = 512

var (
	safeSourceRe = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)
	// unsafeMessageRe matches content that must never reach a public error
	// view: URLs, absolute or home paths, Windows drive paths and
	// key/token/password assignments.
	unsafeMessageRe = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://|(^|[\s"'=(])[/~]|[a-z]:\\|\b(api[_-]?key|token|secret|password|authorization|bearer)\b)`)
)

// SafeError is the public, safe error envelope of an attempt failure
// (persisted in job_step_failures and exposed by the API). It never carries
// private payloads, internal paths, credentials or upstream error bodies.
type SafeError struct {
	Code  string
	Class FailureClass
	// Source is the module or capability that failed, e.g. "ingestion",
	// "provider.vision", "scanner".
	Source string
	// Retryable reports whether the runtime scheduled or will schedule
	// another attempt.
	Retryable bool
	Attempt   int
	// RequestRef optionally references a provider request or external
	// operation record (an opaque ID, never a URL).
	RequestRef  string
	OccurredAt  time.Time
	NextAction  NextAction
	NextRetryAt *time.Time
	TraceID     string
	Message     string
}

// Validate checks the envelope, including that the message is safe to
// show (see SafeMessage).
func (e SafeError) Validate() error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: safe error: %s", ErrInvalidArgument, fmt.Sprintf(format, a...))
	}
	if !validCode(e.Code) {
		return bad("code must match [a-z0-9_.]{1,%d}", MaxErrorCodeLen)
	}
	if !e.Class.Valid() {
		return bad("unknown class %q", e.Class)
	}
	if !safeSourceRe.MatchString(e.Source) {
		return bad("source %q is invalid", e.Source)
	}
	if e.Attempt < 0 {
		return bad("attempt must not be negative")
	}
	if e.RequestRef != "" && !identityRe.MatchString(e.RequestRef) {
		return bad("request reference must be printable ASCII without spaces")
	}
	if !e.NextAction.Valid() {
		return bad("unknown next action %q", e.NextAction)
	}
	if (e.NextAction == NextRetryScheduled) != (e.NextRetryAt != nil) {
		return bad("next retry time is set exactly when a retry is scheduled")
	}
	if e.Retryable && e.Class.Category() != CategoryTransient {
		return bad("class %q is not retryable", e.Class)
	}
	if e.TraceID != "" && !ValidTraceID(e.TraceID) {
		return bad("trace id must be a lowercase UUID")
	}
	if SafeMessage(e.Message) != e.Message {
		return bad("message is not safe to expose")
	}
	return nil
}

// SafeMessage returns msg when it is safe to expose (bounded, valid UTF-8,
// no control characters, no URL/path/credential-like content), otherwise a
// generic replacement. Adapters pass every upstream-derived text through it.
func SafeMessage(msg string) string {
	const generic = "details withheld"
	if len(msg) > MaxSafeMessageLen || !utf8.ValidString(msg) {
		return generic
	}
	if strings.IndexFunc(msg, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return generic
	}
	if unsafeMessageRe.MatchString(msg) {
		return generic
	}
	return msg
}
