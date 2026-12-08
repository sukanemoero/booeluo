// Package writeback is the Booru tag writeback domain: it turns adopted
// technical, semantic and identity results into tag proposals, keeps a
// durable intent ledger, and — only when explicitly enabled and safe —
// applies approved proposals to the Booru as additive, tag-only updates.
//
// Safety model (reports/writeback-spike.md, reports/writeback-s5.md):
//
//   - The pinned Moebooru offers additive and three-way-merge updates but no
//     compare-and-set, and its merge is unlocked: overlapping writers can
//     silently erase each other's tags, including a native manual edit. A
//     Go per-post lock cannot prevent that. Automatic writeback is therefore
//     blocked by default (ModeOff) and in production; ModeGuardedAuto only
//     runs against a Booru whose conditional-update capability (the
//     deployment-local writeback guard) was actively verified.
//   - Every intent is persisted before any Booru call; every send is an
//     attempt persisted with its token before the request.
//   - Tags are plain names only (SanitizeTag); metatags and type prefixes
//     are refused. Adds are sent with old_tags="" (pure additive);
//     removals only target tags booeluo itself added (origin ledger), never
//     manual or unknown-origin tags.
//   - Suppressed tags (owner-rejected, user-removed) are never proposed again.
//   - Generation, lifecycle, held/deleted, permission and incident gates are
//     checked before each send; the post's tag set must still equal the
//     expected snapshot recorded with the proposal (otherwise: stale).
//   - Outcomes that may hide an applied mutation are ambiguous and are
//     reconciled by readback, never resent blindly. A readback that shows a
//     tag disappearing that no intent removed opens an incident and freezes
//     writeback for that post; lost tags are presented, not auto-restored.
package writeback

import (
	"errors"
	"fmt"
	"time"
)

// Mode is the writeback operating mode.
type Mode string

// Modes. ModeOff is the default.
const (
	// ModeOff: no planning, no sending. Read endpoints still work.
	ModeOff Mode = "off"
	// ModeDryRun: planning computes proposals and returns them; nothing is
	// persisted or sent.
	ModeDryRun Mode = "dry_run"
	// ModeExport: proposals are persisted and can be exported (JSON/CSV);
	// nothing is sent and nothing can be approved for sending.
	ModeExport Mode = "export"
	// ModeReview: proposals are persisted and approved or rejected by an
	// administrator. Approved proposals are sent only when the Booru's
	// conditional-update capability is verified, or when
	// Options.AllowUnguardedReviewedSend is set (not in production).
	ModeReview Mode = "review"
	// ModeGuardedAuto: like review, but proposals of domains whose policy
	// sets Auto are approved by policy. Refuses to send unless the Booru's
	// conditional-update capability is verified; refused in production.
	ModeGuardedAuto Mode = "guarded_auto"
)

// Valid reports whether m is a known mode.
func (m Mode) Valid() bool {
	switch m {
	case ModeOff, ModeDryRun, ModeExport, ModeReview, ModeGuardedAuto:
		return true
	}
	return false
}

// Persists reports whether planning persists proposals in this mode.
func (m Mode) Persists() bool { return m == ModeExport || m == ModeReview || m == ModeGuardedAuto }

// Domain is the origin domain of a proposal.
type Domain string

// Domains. They share the mechanism but have independent eligibility.
const (
	DomainTechnical Domain = "technical"
	DomainSemantic  Domain = "semantic"
	DomainIdentity  Domain = "identity"
)

// Valid reports whether d is a known domain.
func (d Domain) Valid() bool {
	return d == DomainTechnical || d == DomainSemantic || d == DomainIdentity
}

// Op is a tag operation.
type Op string

// Operations.
const (
	OpAdd    Op = "add"
	OpRemove Op = "remove"
)

// State is a proposal state.
type State string

// Proposal states. Open states hold the per-(post, tag, op) open slot.
const (
	StateProposed   State = "proposed"
	StateApproved   State = "approved"
	StateSending    State = "sending"
	StateAmbiguous  State = "ambiguous"
	StateApplied    State = "applied"
	StateRejected   State = "rejected"
	StateSuperseded State = "superseded"
	StateStale      State = "stale"
	StateFailed     State = "failed"
	StateBlocked    State = "blocked"
)

// Open reports whether s occupies the open slot of its (post, tag, op).
func (s State) Open() bool {
	return s == StateProposed || s == StateApproved || s == StateSending || s == StateAmbiguous
}

// Valid reports whether s is a known state.
func (s State) Valid() bool {
	switch s {
	case StateProposed, StateApproved, StateSending, StateAmbiguous, StateApplied, StateRejected,
		StateSuperseded, StateStale, StateFailed, StateBlocked:
		return true
	}
	return false
}

// PostKey identifies a Booru post.
type PostKey struct {
	Instance string
	PostID   int64
}

func (k PostKey) String() string { return fmt.Sprintf("%s/%d", k.Instance, k.PostID) }

// Proposal is one persisted intent.
type Proposal struct {
	RequestID       string
	ID              string
	Post            PostKey
	AssetID         string
	AssetRevision   int
	AssetGeneration int64
	SnapshotID      string
	Domain          Domain
	Op              Op
	Tag             string
	PolicyVersion   string
	State           State
	ExpectedTags    []string
	ExpectedChange  int64
	HasChange       bool
	Evidence        []byte
	Attempt         int
	AttemptToken    string
	ErrorCode       string
	DecidedBy       string
	DecidedAt       *time.Time
	DecisionNote    string
	AppliedAt       *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// NewProposal is a proposal to persist.
type NewProposal struct {
	RequestID       string
	Post            PostKey
	AssetID         string
	AssetRevision   int
	AssetGeneration int64
	SnapshotID      string
	Domain          Domain
	Op              Op
	Tag             string
	PolicyVersion   string
	ExpectedTags    []string
	ExpectedChange  int64
	HasChange       bool
	Evidence        []byte
	// AutoApprove marks the proposal approved by policy (guarded_auto).
	AutoApprove bool
}

// Attempt is one persisted send.
type Attempt struct {
	Automatic    bool
	Token        string
	Post         PostKey
	ProposalIDs  []string
	Mode         Mode
	Guarded      bool
	Op           Op
	Tags         []string
	ExpectedTags []string
	Outcome      string
	HTTPStatus   int
	ErrorCode    string
	ReadbackTags []string
	SentAt       time.Time
}

// Attempt outcomes.
const (
	OutcomeApplied            = "applied"
	OutcomePreconditionFailed = "precondition_failed"
	OutcomeAmbiguous          = "ambiguous"
	OutcomeRejected           = "rejected"
	OutcomeUnauthorized       = "unauthorized"
	OutcomeReconciled         = "reconciled"
)

// Incident kinds.
const (
	IncidentUnexpectedRemoval  = "unexpected_removal"
	IncidentIntendedTagMissing = "intended_tag_missing"
)

// Incident is a detected integrity problem around a send.
type Incident struct {
	ID           string
	Post         PostKey
	Kind         string
	AttemptToken string
	Tags         []string
	State        string
	ResolvedBy   string
	Note         string
	CreatedAt    time.Time
	ResolvedAt   *time.Time
}

// Suppression reasons.
const (
	SuppressOwnerRejected = "owner_rejected"
	SuppressUserRemoved   = "user_removed"
)

// Origin states of a tag booeluo added.
const (
	OriginPresent           = "present"
	OriginRemovedByBooeluo  = "removed_by_booeluo"
	OriginRemovedExternally = "removed_externally"
)

// Origin records a tag booeluo added to a post.
type Origin struct {
	Tag        string
	ProposalID string
	Domain     Domain
	State      string
}

// Capability is the verified conditional-update capability of an instance.
type Capability struct {
	Instance     string
	GuardVersion int
	Verified     bool
	Detail       string
	CheckedAt    time.Time
}

// PostState is a Booru readback of one post.
type PostState struct {
	PostID int64
	Tags   []string
	// Change is the Booru change marker of the post (moves whenever its
	// tags, rating or status change).
	Change int64
	Status string
	Held   bool
}

// Errors.
var (
	// ErrDisabled: the mode does not allow the operation.
	ErrDisabled = errors.New("writeback: disabled in this mode")
	// ErrNotFound: unknown proposal, incident or subject.
	ErrNotFound = errors.New("writeback: not found")
	// ErrConflict: the record is not in a state that allows the operation.
	ErrConflict = errors.New("writeback: conflict")
	// ErrUnsafeTag: the tag is not a plain tag name.
	ErrUnsafeTag = errors.New("writeback: unsafe tag")
	// ErrNotEligible: the subject is not eligible (lifecycle, storage,
	// integrity, no post binding).
	ErrNotEligible = errors.New("writeback: subject not eligible")
	// ErrCapabilityUnverified: sending requires a verified conditional
	// update capability that is not present.
	ErrCapabilityUnverified = errors.New("writeback: booru conditional-update capability not verified")
	// ErrFenced: the asset generation or lifecycle moved since planning.
	ErrFenced = errors.New("writeback: fenced by asset generation or lifecycle")
	// ErrInvalidArgument: bad input.
	ErrInvalidArgument = errors.New("writeback: invalid argument")
)

// Booru port errors (returned by Booru implementations).
var (
	// ErrPreconditionFailed: the Booru refused the update because the
	// post's tags no longer equal the expected set (nothing was applied).
	ErrPreconditionFailed = errors.New("writeback: booru precondition failed")
	// ErrAmbiguous: the update may or may not have been applied.
	ErrAmbiguous = errors.New("writeback: booru outcome ambiguous")
	// ErrUnauthorized: the Booru refused the credentials or permission
	// (nothing applied).
	ErrUnauthorized = errors.New("writeback: booru unauthorized")
	// ErrRejected: the Booru refused the request (nothing applied).
	ErrRejected = errors.New("writeback: booru rejected the request")
	// ErrPostNotFound: the post does not exist (or is not visible).
	ErrPostNotFound = errors.New("writeback: booru post not found")
	// ErrUnavailable: the Booru could not be reached or read; for a write,
	// the request was not sent.
	ErrUnavailable = errors.New("writeback: booru unavailable")
)
