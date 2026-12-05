package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
)

// Event types written by this package.
const (
	EventJobAccepted         = "job.accepted"
	EventJobStateChanged     = "job.state_changed"
	EventJobCancelRequested  = "job.cancel_requested"
	EventStepQueued          = "step.queued"
	EventStepRunning         = "step.running"
	EventStepSucceeded       = "step.succeeded"
	EventStepRetryScheduled  = "step.retry_scheduled"
	EventStepAttemptFailed   = "step.attempt_failed"
	EventStepFailed          = "step.failed"
	EventStepCancelRequested = "step.cancel_requested"
	EventStepCanceled        = "step.canceled"
	EventStepLeaseExpired    = "step.lease_expired"
)

// Event listing bounds.
const (
	MaxEventPage     = 1000
	MaxEventPayload  = 16 << 10
	defaultEventPage = 100
)

var eventTypeRe = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,63}$`)

// JobStore persists jobs, their steps at creation, cancellation and events.
type JobStore struct {
	pool *pgxpool.Pool
}

// NewJobStore returns a JobStore using pool.
func NewJobStore(pool *pgxpool.Pool) *JobStore { return &JobStore{pool: pool} }

// Create atomically inserts an accepted job, its pending steps and the
// initial job.accepted event.
//
// Request idempotency: (principal, scope, idempotency key) is unique. A
// replay with the same request hash returns the existing job with
// created=false (even if the asset was invalidated since); a different hash
// returns jobs.ErrConflict. Concurrent identical requests create one job.
// A new job requires an active asset revision; otherwise
// jobs.ErrInputInvalidated (or jobs.ErrNotFound) is returned.
func (s *JobStore) Create(ctx context.Context, nj jobs.NewJob) (job jobs.Job, created bool, err error) {
	if err := nj.Validate(); err != nil {
		return jobs.Job{}, false, err
	}
	err = WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		existing, found, err := findJobByKey(ctx, tx, nj)
		if err != nil || found {
			job = existing
			return err
		}

		var gen int64
		var assetLC, revLC string
		err = tx.QueryRow(ctx, `
			SELECT a.generation, a.lifecycle, r.lifecycle
			FROM assets a JOIN asset_revisions r ON r.asset_id = a.id
			WHERE a.id = $1 AND r.revision = $2
			FOR SHARE OF a, r`, nj.AssetID, nj.AssetRevision).Scan(&gen, &assetLC, &revLC)
		if err != nil {
			return mapErr(wrapNotFound(err, "asset revision"))
		}
		if assetLC != string(jobs.AssetActive) || revLC != string(jobs.RevisionActive) {
			return fmt.Errorf("%w: asset revision is not active", jobs.ErrInputInvalidated)
		}

		var id string
		err = tx.QueryRow(ctx, `
			INSERT INTO jobs (principal, scope, idempotency_key, request_hash, asset_id, asset_revision,
			                  asset_generation, plan_version, plan)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (principal, scope, idempotency_key) DO NOTHING
			RETURNING id`,
			nj.Principal, nj.Scope, nj.IdempotencyKey, nj.RequestHash[:], nj.AssetID, nj.AssetRevision,
			gen, nj.PlanVersion, []byte(nj.Plan)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			// A concurrent request with the same key committed first.
			existing, found, err := findJobByKey(ctx, tx, nj)
			if err == nil && !found {
				err = fmt.Errorf("%w: idempotency key race", jobs.ErrConflict)
			}
			job = existing
			return err
		}
		if err != nil {
			return mapErr(fmt.Errorf("postgres: insert job: %w", err))
		}
		for _, st := range nj.Steps {
			deps := st.DependsOn
			if deps == nil {
				deps = []string{}
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO job_steps (job_id, name, depends_on, profile_id, max_attempts)
				VALUES ($1, $2, $3, NULLIF($4, ''), $5)`,
				id, st.Name, deps, st.ProfileID, st.MaxAttempts); err != nil {
				return mapErr(fmt.Errorf("postgres: insert step %q: %w", st.Name, err))
			}
		}
		if _, err := appendEvent(ctx, tx, id, EventJobAccepted, map[string]any{"plan_version": nj.PlanVersion}); err != nil {
			return err
		}
		created = true
		job, err = getJob(ctx, tx, id, false)
		return err
	})
	if err != nil {
		return jobs.Job{}, false, err
	}
	return job, created, nil
}

func findJobByKey(ctx context.Context, tx pgx.Tx, nj jobs.NewJob) (jobs.Job, bool, error) {
	j, err := scanJob(tx.QueryRow(ctx, jobSelect+" WHERE principal = $1 AND scope = $2 AND idempotency_key = $3",
		nj.Principal, nj.Scope, nj.IdempotencyKey))
	if errors.Is(err, jobs.ErrNotFound) {
		return jobs.Job{}, false, nil
	}
	if err != nil {
		return jobs.Job{}, false, err
	}
	if j.RequestHash != nj.RequestHash {
		return jobs.Job{}, true, fmt.Errorf("%w: idempotency key was used for a different request", jobs.ErrConflict)
	}
	return j, true, nil
}

// Get returns a job.
func (s *JobStore) Get(ctx context.Context, id string) (jobs.Job, error) {
	j, err := scanJob(s.pool.QueryRow(ctx, jobSelect+" WHERE id = $1", id))
	return j, mapErr(err)
}

// Steps returns a job's steps ordered by creation.
func (s *JobStore) Steps(ctx context.Context, jobID string) ([]jobs.Step, error) {
	rows, err := s.pool.Query(ctx, stepSelect+" WHERE job_id = $1 ORDER BY created_at, name", jobID)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (jobs.Step, error) { return scanStep(r) })
}

// RequestCancel cancels a job: pending, queued and retry_wait steps become
// canceled; running steps become cancel_requested (their owner acknowledges,
// or lease reclaim finishes the cancellation). Results are no longer
// accepted for cancel_requested steps. A job whose steps are all terminal is
// returned unchanged. The operation is idempotent.
func (s *JobStore) RequestCancel(ctx context.Context, jobID string) (jobs.Job, error) {
	var job jobs.Job
	err := WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		j, err := getJob(ctx, tx, jobID, true)
		if err != nil {
			return err
		}
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM job_steps WHERE job_id = $1
			AND state NOT IN ('succeeded', 'failed', 'canceled', 'superseded'))`, jobID).Scan(&active); err != nil {
			return err
		}
		if !active {
			job = j
			return nil
		}
		if j.CancelRequestedAt == nil {
			if _, err := tx.Exec(ctx, `UPDATE jobs SET cancel_requested_at = now(), updated_at = now() WHERE id = $1`, jobID); err != nil {
				return err
			}
			if _, err := appendEvent(ctx, tx, jobID, EventJobCancelRequested, nil); err != nil {
				return err
			}
		}
		if err := transitionSteps(ctx, tx, jobID, `
			UPDATE job_steps SET state = 'canceled', due_at = NULL, finished_at = now(), updated_at = now()
			WHERE job_id = $1 AND state IN ('pending', 'queued', 'retry_wait')
			RETURNING id, name`, EventStepCanceled); err != nil {
			return err
		}
		if err := transitionSteps(ctx, tx, jobID, `
			UPDATE job_steps SET state = 'cancel_requested', updated_at = now()
			WHERE job_id = $1 AND state = 'running'
			RETURNING id, name`, EventStepCancelRequested); err != nil {
			return err
		}
		if _, err := refreshJobState(ctx, tx, jobID, j.State); err != nil {
			return err
		}
		job, err = getJob(ctx, tx, jobID, false)
		return err
	})
	return job, mapErr(err)
}

func transitionSteps(ctx context.Context, tx pgx.Tx, jobID, sql, event string) error {
	rows, err := tx.Query(ctx, sql, jobID)
	if err != nil {
		return err
	}
	type idName struct{ id, name string }
	changed, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (idName, error) {
		var x idName
		err := r.Scan(&x.id, &x.name)
		return x, err
	})
	if err != nil {
		return err
	}
	for _, c := range changed {
		if _, err := appendEvent(ctx, tx, jobID, event, map[string]any{"step_id": c.id, "step": c.name}); err != nil {
			return err
		}
	}
	return nil
}

// AppendEvent appends an event to a job and returns its cursor.
func (s *JobStore) AppendEvent(ctx context.Context, jobID, typ string, payload any) (int64, error) {
	var seq int64
	err := WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		seq, err = appendEvent(ctx, tx, jobID, typ, payload)
		return err
	})
	return seq, mapErr(err)
}

// ListEvents returns up to limit events of a job with seq > after, in cursor
// order. Because cursors are assigned under the job row lock, a reader never
// observes seq n+1 committed before seq n.
func (s *JobStore) ListEvents(ctx context.Context, jobID string, after int64, limit int) ([]jobs.Event, error) {
	if limit <= 0 {
		limit = defaultEventPage
	}
	if limit > MaxEventPage {
		limit = MaxEventPage
	}
	rows, err := s.pool.Query(ctx, `
		SELECT job_id, seq, type, payload, created_at FROM job_events
		WHERE job_id = $1 AND seq > $2 ORDER BY seq LIMIT $3`, jobID, after, limit)
	if err != nil {
		return nil, mapErr(err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (jobs.Event, error) {
		var e jobs.Event
		var p []byte
		err := r.Scan(&e.JobID, &e.Seq, &e.Type, &p, &e.CreatedAt)
		e.Payload = p
		return e, err
	})
}

// appendEvent allocates the next per-job cursor by incrementing
// jobs.last_event_seq. The UPDATE takes the job row lock until commit, so
// cursors are gapless and become visible in cursor order.
func appendEvent(ctx context.Context, tx pgx.Tx, jobID, typ string, payload any) (int64, error) {
	if !eventTypeRe.MatchString(typ) {
		return 0, fmt.Errorf("%w: event type %q", jobs.ErrInvalidArgument, typ)
	}
	if payload == nil {
		payload = map[string]any{}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return 0, fmt.Errorf("%w: event payload: %v", jobs.ErrInvalidArgument, err)
	}
	if len(b) > MaxEventPayload {
		return 0, fmt.Errorf("%w: event payload exceeds %d bytes", jobs.ErrInvalidArgument, MaxEventPayload)
	}
	var seq int64
	err = tx.QueryRow(ctx, `UPDATE jobs SET last_event_seq = last_event_seq + 1 WHERE id = $1 RETURNING last_event_seq`, jobID).Scan(&seq)
	if err != nil {
		return 0, mapErr(wrapNotFound(err, "job"))
	}
	if _, err := tx.Exec(ctx, `INSERT INTO job_events (job_id, seq, type, payload) VALUES ($1, $2, $3, $4)`, jobID, seq, typ, b); err != nil {
		return 0, fmt.Errorf("postgres: insert event: %w", err)
	}
	return seq, nil
}

// refreshJobState recomputes the aggregate state from the steps and records
// a job.state_changed event when it changed. prev is the state read under
// the job lock at the start of the transaction.
func refreshJobState(ctx context.Context, tx pgx.Tx, jobID string, prev jobs.State) (jobs.State, error) {
	rows, err := tx.Query(ctx, `SELECT state FROM job_steps WHERE job_id = $1`, jobID)
	if err != nil {
		return "", err
	}
	states, err := pgx.CollectRows(rows, pgx.RowTo[jobs.State])
	if err != nil {
		return "", err
	}
	agg := jobs.Aggregate(states)
	allTerminal := len(states) > 0
	for _, s := range states {
		if !s.Terminal() {
			allTerminal = false
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE jobs SET state = $2, updated_at = now(),
		       finished_at = CASE WHEN $3 THEN coalesce(finished_at, now()) ELSE NULL END
		WHERE id = $1`, jobID, agg, allTerminal); err != nil {
		return "", err
	}
	if agg != prev {
		if _, err := appendEvent(ctx, tx, jobID, EventJobStateChanged, map[string]any{"from": prev, "to": agg}); err != nil {
			return "", err
		}
	}
	return agg, nil
}

const jobSelect = `
	SELECT id, principal, scope, idempotency_key, request_hash, asset_id, asset_revision, asset_generation,
	       plan_version, plan, state, last_event_seq, created_at, updated_at, cancel_requested_at, finished_at
	FROM jobs`

// getJob reads a job, optionally locking its row (FOR UPDATE). Every
// transaction that changes a job's steps locks the job first.
func getJob(ctx context.Context, tx pgx.Tx, id string, lock bool) (jobs.Job, error) {
	q := jobSelect + " WHERE id = $1"
	if lock {
		q += " FOR UPDATE"
	}
	return scanJob(tx.QueryRow(ctx, q, id))
}

func scanJob(row pgx.Row) (jobs.Job, error) {
	var j jobs.Job
	var hash, plan []byte
	err := row.Scan(&j.ID, &j.Principal, &j.Scope, &j.IdempotencyKey, &hash, &j.AssetID, &j.AssetRevision,
		&j.AssetGeneration, &j.PlanVersion, &plan, &j.State, &j.LastEventSeq, &j.CreatedAt, &j.UpdatedAt,
		&j.CancelRequestedAt, &j.FinishedAt)
	if err != nil {
		return jobs.Job{}, wrapNotFound(err, "job")
	}
	copy(j.RequestHash[:], hash)
	j.Plan = plan
	return j, nil
}

// mapErr converts PostgreSQL constraint and input errors into domain errors.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	switch pgCode(err) {
	case pgUniqueViolation:
		return fmt.Errorf("%w: %v", jobs.ErrConflict, err)
	case pgForeignKeyViolation:
		return fmt.Errorf("%w: referenced record: %v", jobs.ErrNotFound, err)
	case pgCheckViolation, pgInvalidTextRepresentation:
		return fmt.Errorf("%w: %v", jobs.ErrInvalidArgument, err)
	case pgIntegrityViolation:
		return fmt.Errorf("%w: %v", jobs.ErrConflict, err)
	}
	return err
}
