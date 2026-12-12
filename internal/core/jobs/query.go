package jobs

import (
	"fmt"
	"time"
)

// MaxJobListLimit bounds one job listing page.
const MaxJobListLimit = 500

// JobCursor is a keyset position in a job listing ordered by creation time
// then ID, both descending (newest first).
type JobCursor struct {
	CreatedAt time.Time
	ID        string
}

// JobListQuery selects one page of jobs, newest first.
type JobListQuery struct {
	// Principal restricts the listing to one principal's jobs; empty lists
	// every principal (administrators only).
	Principal string
	// State optionally filters by aggregate state.
	State State
	// AssetID restricts history to an asset; Revision optionally selects a
	// particular revision. Zero revision includes all revisions.
	AssetID string
	Revision int
	// After continues after a cursor (exclusive); nil starts at the newest
	// job.
	After *JobCursor
	// Limit is 1..MaxJobListLimit.
	Limit int
}

// Validate checks the query bounds.
func (q JobListQuery) Validate() error {
	if q.Limit < 1 || q.Limit > MaxJobListLimit {
		return fmt.Errorf("%w: limit must be 1..%d", ErrInvalidArgument, MaxJobListLimit)
	}
	if q.State != "" && !q.State.Valid() {
		return fmt.Errorf("%w: unknown state %q", ErrInvalidArgument, q.State)
	}
	if q.Principal != "" && !identityRe.MatchString(q.Principal) {
		return fmt.Errorf("%w: invalid principal", ErrInvalidArgument)
	}
	if q.AssetID != "" && !ValidTraceID(q.AssetID) {
		return fmt.Errorf("%w: invalid asset id", ErrInvalidArgument)
	}
	if q.Revision < 0 || q.Revision > 1<<31-1 || (q.Revision != 0 && q.AssetID == "") {
		return fmt.Errorf("%w: revision requires an asset id and a positive 32-bit integer", ErrInvalidArgument)
	}
	if q.After != nil && (q.After.ID == "" || q.After.CreatedAt.IsZero()) {
		return fmt.Errorf("%w: incomplete cursor", ErrInvalidArgument)
	}
	return nil
}

// EmbeddingRecord describes a stored effective embedding without its
// vector.
type EmbeddingRecord struct {
	ID            string
	AssetID       string
	AssetRevision int
	ProfileID     string
	Dimension     int
	// JobID and StepID are the provenance of the attempt that produced the
	// effective result (possibly another job for the same revision and
	// profile).
	JobID     string
	StepID    string
	CreatedAt time.Time
}

// WorkerLease summarizes the active step leases held by one lease owner
// (worker process). There is no heartbeat table in P0: an idle worker holds
// no lease and is therefore not visible here.
type WorkerLease struct {
	Owner       string
	ActiveSteps int
	// OldestStartedAt is the start of the owner's oldest active attempt.
	OldestStartedAt time.Time
	// LeaseExpiresAt is the latest lease expiry among its attempts
	// (database time).
	LeaseExpiresAt time.Time
}

// Stats is a point-in-time summary of durable processing state for
// metrics. Counts are exact at the time of the query.
type Stats struct {
	Jobs  map[State]int64
	Steps map[State]int64
	// OutboxPending and OutboxDead count outbox rows by status.
	OutboxPending int64
	OutboxDead    int64
	// OldestOutboxPendingAge is the age of the oldest pending outbox row
	// (0 when none); a growing value means publishing lags.
	OldestOutboxPendingAge time.Duration
	// OldestQueuedStepAge is the time the oldest queued step has waited
	// since its dispatch (0 when none).
	OldestQueuedStepAge time.Duration
	// ActiveLeaseOwners counts distinct owners holding a step lease.
	ActiveLeaseOwners int64
}
