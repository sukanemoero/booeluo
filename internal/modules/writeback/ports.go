package writeback

import (
	"context"
	"encoding/json"
	"time"
)

// Booru is the tag-only Booru port. Implementations never send any field
// other than tags (no rating, source, parent or status), never omit the
// additive marker (Moebooru: post[old_tags]) and never retry a write.
type Booru interface {
	// Instance is the stable Booru instance identity.
	Instance() string
	// ReadPost reads the post's current tags, change marker, status and
	// held flag. ErrPostNotFound when absent; ErrUnauthorized,
	// ErrUnavailable otherwise.
	ReadPost(ctx context.Context, postID int64) (PostState, error)
	// AddTags adds tags without touching any other tag (Moebooru:
	// old_tags="" tags=<tags>). expected, when non-nil, is sent as the
	// conditional-update precondition (verified capability only).
	// Outcomes: nil (applied as far as the Booru reports),
	// ErrPreconditionFailed, ErrUnauthorized, ErrRejected,
	// ErrPostNotFound (nothing applied), ErrAmbiguous (maybe applied).
	AddTags(ctx context.Context, postID int64, tags []string, expected []string) error
	// RemoveTags removes exactly tags (Moebooru: old_tags=<tags> tags="").
	// Same outcomes as AddTags.
	RemoveTags(ctx context.Context, postID int64, tags []string, expected []string) error
	// GuardCapability reads the advertised conditional-update capability
	// (version 0: none advertised). No side effects.
	GuardCapability(ctx context.Context) (version int, err error)
	// VerifyPrecondition actively checks the advertised capability on
	// postID: an update with a deliberately mismatching expected set must
	// be refused with ErrPreconditionFailed and change nothing. Callers
	// only invoke it after GuardCapability reported a version (on a Booru
	// without the guard the probe would be an unconditional no-op write).
	VerifyPrecondition(ctx context.Context, postID int64) error
}

// Subject is the writeback view of one asset.
type Subject struct {
	AssetID        string
	Revision       int
	Generation     int64
	Lifecycle      string // assets.lifecycle
	StorageState   string // asset_storage.state of the current revision
	Integrity      string // lifecycle watchdog status ("" when never scanned)
	Post           PostKey
	HasPost        bool
	SnapshotID     string
	SnapshotPolicy string
	// SnapshotContent is the latest semantic snapshot content of the
	// current revision (semantic.Content JSON), nil when none.
	SnapshotContent json.RawMessage
	// TechnicalTags are the technical tag proposals of the latest image
	// classification of the current revision.
	TechnicalTags   []string
	TechnicalPolicy string
}

// Eligible reports whether the subject may receive tag proposals.
func (s Subject) Eligible() bool {
	return s.Lifecycle == "active" && s.StorageState == "stored" && s.HasPost &&
		(s.Integrity == "" || s.Integrity == "active")
}

// PostLedger is the per-post writeback state.
type PostLedger struct {
	Origins      map[string]Origin // by tag
	Suppressed   map[string]string // tag -> reason
	OpenIncident bool
	Open         []Proposal
}

// ProposalFilter selects proposals.
type ProposalFilter struct {
	States  []State
	AssetID string
	Post    *PostKey
	// After is a keyset cursor (proposal ID of the last row seen).
	After string
	Limit int
}

// AttemptResult is the outcome of one send (or of its reconciliation),
// applied atomically by the store.
type AttemptResult struct {
	Token          string
	Outcome        string
	HTTPStatus     int
	ErrorCode      string
	ReadbackTags   []string
	ReadbackChange int64
	HasReadback    bool
	// States maps proposal ID to its new state and error code.
	States map[string]ProposalUpdate
	// Origins to record (applied adds) and to close (applied removes).
	AddedOrigins   []Origin
	RemovedOrigins []string
	Incidents      []Incident
}

// ProposalUpdate is a proposal's new state.
type ProposalUpdate struct {
	State     State
	ErrorCode string
}

// Stats summarizes the ledger.
type Stats struct {
	ByState       map[State]int
	OpenIncidents int
	Suppressions  int
	Origins       int
}

// Store is the writeback persistence port (PostgreSQL:
// internal/infrastructure/postgres WritebackStore).
type Store interface {
	// Subject reads the asset's writeback view (ErrNotFound when unknown).
	Subject(ctx context.Context, assetID string) (Subject, error)
	// Ledger reads origins, suppressions, open incident flag and open
	// proposals of a post.
	Ledger(ctx context.Context, post PostKey) (PostLedger, error)
	// InsertProposals persists proposals; one whose open slot is taken is
	// skipped. Returns the inserted proposals.
	InsertProposals(ctx context.Context, ps []NewProposal) ([]Proposal, error)
	Proposal(ctx context.Context, id string) (Proposal, error)
	Proposals(ctx context.Context, f ProposalFilter) ([]Proposal, error)
	// Decide approves or rejects a proposed proposal (ErrConflict
	// otherwise). Rejecting an add also suppresses the tag for the post.
	Decide(ctx context.Context, id string, approve bool, by, note string) (Proposal, error)
	// SetStates moves proposals that are still in one of from to a new
	// state (no-op for others); returns the number moved.
	SetStates(ctx context.Context, ids []string, from []State, to ProposalUpdate) (int, error)
	// RefreshExpectation stores a re-validated expected snapshot.
	RefreshExpectation(ctx context.Context, ids []string, tags []string, change int64) error
	// BeginAttempt persists the attempt and moves its proposals from
	// approved to sending with the attempt token, in one transaction, after
	// re-checking: every proposal approved, the asset generation unchanged
	// and lifecycle active, no open incident on the post. ErrFenced or
	// ErrConflict otherwise.
	BeginAttempt(ctx context.Context, a Attempt) error
	// FinishAttempt applies an attempt result atomically.
	FinishAttempt(ctx context.Context, r AttemptResult) error
	// Unfinished lists attempts with proposals still sending or ambiguous
	// (sending ones only when older than olderThan: a crashed sender).
	Unfinished(ctx context.Context, olderThan time.Duration, limit int) ([]Attempt, error)
	// PostsWithOrigins lists posts that have present origins, after the
	// given post key (keyset), for periodic readback.
	PostsWithOrigins(ctx context.Context, after PostKey, limit int) ([]PostKey, error)
	// ObserveExternalRemovals marks present origins as removed externally
	// and suppresses them (reason user_removed).
	ObserveExternalRemovals(ctx context.Context, post PostKey, tags []string) error
	// SetCapability records a capability verification.
	SetCapability(ctx context.Context, c Capability) error
	Capability(ctx context.Context, instance string) (Capability, error)
	Stats(ctx context.Context) (Stats, error)
	Incidents(ctx context.Context, openOnly bool, limit int) ([]Incident, error)
	ResolveIncident(ctx context.Context, id, by, note string) (Incident, error)
}
