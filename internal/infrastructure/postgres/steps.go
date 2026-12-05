package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
)

// Outbox message bounds.
const (
	MaxOutboxPayload = 64 << 10
	MaxReclaimBatch  = 1000
)

var subjectRe = regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)*$`)

// OutboxMessage is a versioned message to publish after commit.
type OutboxMessage struct {
	Subject       string
	SchemaVersion int
	Payload       json.RawMessage
}

func (m OutboxMessage) validate() error {
	if !subjectRe.MatchString(m.Subject) || len(m.Subject) > 255 {
		return fmt.Errorf("%w: outbox subject %q", jobs.ErrInvalidArgument, m.Subject)
	}
	if m.SchemaVersion < 1 {
		return fmt.Errorf("%w: outbox schema version must be positive", jobs.ErrInvalidArgument)
	}
	if len(m.Payload) == 0 || len(m.Payload) > MaxOutboxPayload || !json.Valid(m.Payload) {
		return fmt.Errorf("%w: outbox payload must be valid JSON of at most %d bytes", jobs.ErrInvalidArgument, MaxOutboxPayload)
	}
	return nil
}

// StepStore implements the step execution primitives: dispatch, claim,
// lease renewal, fenced completion and failure, and expired-lease reclaim.
//
// Policy summary:
//   - Claim increments attempt and fencing token and sets
//     lease_expires_at = clock_timestamp() + lease. attempt counts claims.
//   - An expired lease counts as a used attempt: reclaim moves running to
//     retry_wait (due after the given delay) when attempt < max_attempts,
//     otherwise to failed with error lease_expired; cancel_requested becomes
//     canceled. Reclaim bumps the fencing token so the old holder is fenced
//     even before a new claim.
//   - Fail moves a transient failure to retry_wait while attempts remain and
//     to failed otherwise; permanent failures fail immediately.
//   - The retry_wait -> queued transition (Queue) bumps the dispatch
//     generation and inserts a new outbox row with a new message ID.
type StepStore struct {
	pool *pgxpool.Pool
}

// NewStepStore returns a StepStore using pool.
func NewStepStore(pool *pgxpool.Pool) *StepStore { return &StepStore{pool: pool} }

// Get returns a step.
func (s *StepStore) Get(ctx context.Context, stepID string) (jobs.Step, error) {
	st, err := scanStep(s.pool.QueryRow(ctx, stepSelect+" WHERE id = $1", stepID))
	return st, mapErr(err)
}

// Queue transitions a pending step (dependencies succeeded) or a due
// retry_wait step to queued, bumps its dispatch generation and inserts the
// dispatch outbox row in the same transaction. build receives the new
// dispatch identity (including a fresh message ID) and returns the message.
func (s *StepStore) Queue(ctx context.Context, stepID string, build func(jobs.Dispatch) (OutboxMessage, error)) (jobs.Dispatch, error) {
	if build == nil {
		return jobs.Dispatch{}, fmt.Errorf("%w: message builder is required", jobs.ErrInvalidArgument)
	}
	var d jobs.Dispatch
	err := WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		job, err := lockJobOfStep(ctx, tx, stepID)
		if err != nil {
			return err
		}
		if job.CancelRequestedAt != nil {
			return fmt.Errorf("%w: job cancellation was requested", jobs.ErrCanceled)
		}
		var profile *string
		err = tx.QueryRow(ctx, `
			UPDATE job_steps s
			SET state = 'queued', dispatch_generation = s.dispatch_generation + 1, due_at = NULL, updated_at = now()
			WHERE s.id = $1
			  AND (s.state = 'pending' OR (s.state = 'retry_wait' AND s.due_at <= clock_timestamp()))
			  AND NOT EXISTS (
			      SELECT 1 FROM job_steps d
			      WHERE d.job_id = s.job_id AND d.name = ANY (s.depends_on) AND d.state <> 'succeeded')
			RETURNING s.name, s.profile_id, s.dispatch_generation`, stepID).Scan(&d.StepName, &profile, &d.DispatchGeneration)
		if errors.Is(err, pgx.ErrNoRows) {
			st, gerr := scanStep(tx.QueryRow(ctx, stepSelect+" WHERE id = $1", stepID))
			if gerr != nil {
				return gerr
			}
			switch st.State {
			case jobs.StatePending:
				return fmt.Errorf("%w: step %s dependencies have not succeeded", jobs.ErrInvalidTransition, st.Name)
			case jobs.StateRetryWait:
				return fmt.Errorf("%w: step %s retry is not due yet", jobs.ErrInvalidTransition, st.Name)
			}
			return fmt.Errorf("%w: step %s is %s", jobs.ErrInvalidTransition, st.Name, st.State)
		}
		if err != nil {
			return err
		}
		if profile != nil {
			d.ProfileID = *profile
		}
		d.JobID, d.StepID, d.AssetID, d.AssetRevision = job.ID, stepID, job.AssetID, job.AssetRevision
		if err := tx.QueryRow(ctx, "SELECT gen_random_uuid()::text").Scan(&d.MessageID); err != nil {
			return err
		}
		msg, err := build(d)
		if err != nil {
			return fmt.Errorf("postgres: build outbox message: %w", err)
		}
		if err := msg.validate(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO outbox (message_id, subject, schema_version, payload, job_id, step_id)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			d.MessageID, msg.Subject, msg.SchemaVersion, []byte(msg.Payload), d.JobID, d.StepID); err != nil {
			return mapErr(fmt.Errorf("postgres: insert outbox: %w", err))
		}
		if _, err := appendEvent(ctx, tx, job.ID, EventStepQueued, map[string]any{
			"step_id": stepID, "step": d.StepName, "dispatch_generation": d.DispatchGeneration,
		}); err != nil {
			return err
		}
		_, err = refreshJobState(ctx, tx, job.ID, job.State)
		return err
	})
	if err != nil {
		return jobs.Dispatch{}, mapErr(err)
	}
	return d, nil
}

// ClaimRequest asks to start an attempt for a dispatched step.
type ClaimRequest struct {
	StepID             string
	DispatchGeneration int64
	Owner              string
	Lease              time.Duration
}

// Claim atomically starts an attempt: only a queued step whose dispatch
// generation matches can be claimed, so of several competing claims exactly
// one wins. Errors: jobs.ErrStaleDispatch (generation mismatch),
// jobs.ErrConflict (already owned by an attempt), jobs.ErrCanceled,
// jobs.ErrInvalidTransition (any other state, e.g. terminal).
func (s *StepStore) Claim(ctx context.Context, r ClaimRequest) (jobs.Lease, error) {
	if err := jobs.ValidateOwner(r.Owner); err != nil {
		return jobs.Lease{}, err
	}
	if err := jobs.ValidateLeaseDuration(r.Lease); err != nil {
		return jobs.Lease{}, err
	}
	if r.DispatchGeneration < 1 {
		return jobs.Lease{}, fmt.Errorf("%w: dispatch generation must be positive", jobs.ErrInvalidArgument)
	}
	l := jobs.Lease{StepID: r.StepID, Owner: r.Owner, DispatchGeneration: r.DispatchGeneration}
	err := WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		job, err := lockJobOfStep(ctx, tx, r.StepID)
		if err != nil {
			return err
		}
		l.JobID = job.ID
		var name string
		err = tx.QueryRow(ctx, `
			UPDATE job_steps
			SET state = 'running', lease_owner = $3, attempt = attempt + 1, fencing_token = fencing_token + 1,
			    lease_expires_at = clock_timestamp() + $4::interval,
			    started_at = coalesce(started_at, now()), updated_at = now()
			WHERE id = $1 AND state = 'queued' AND dispatch_generation = $2 AND attempt < max_attempts
			RETURNING name, attempt, fencing_token, lease_expires_at`,
			r.StepID, r.DispatchGeneration, r.Owner, r.Lease).Scan(&name, &l.Attempt, &l.FencingToken, &l.ExpiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			st, gerr := scanStep(tx.QueryRow(ctx, stepSelect+" WHERE id = $1", r.StepID))
			if gerr != nil {
				return gerr
			}
			switch {
			case st.DispatchGeneration != r.DispatchGeneration:
				return fmt.Errorf("%w: step generation is %d, message has %d", jobs.ErrStaleDispatch, st.DispatchGeneration, r.DispatchGeneration)
			case st.State.Leased():
				return fmt.Errorf("%w: step is already owned by an attempt", jobs.ErrConflict)
			case st.State == jobs.StateCanceled || job.CancelRequestedAt != nil:
				return fmt.Errorf("%w: step is %s", jobs.ErrCanceled, st.State)
			}
			return fmt.Errorf("%w: step is %s", jobs.ErrInvalidTransition, st.State)
		}
		if err != nil {
			return err
		}
		if _, err := appendEvent(ctx, tx, job.ID, EventStepRunning, map[string]any{
			"step_id": r.StepID, "step": name, "attempt": l.Attempt,
		}); err != nil {
			return err
		}
		_, err = refreshJobState(ctx, tx, job.ID, job.State)
		return err
	})
	if err != nil {
		return jobs.Lease{}, mapErr(err)
	}
	return l, nil
}

// Renew extends the lease of the current owner to clock_timestamp() + d.
// It only succeeds for the matching owner and fencing token while the lease
// is unexpired, and returns the renewed lease with the step's state:
// cancel_requested tells the attempt to stop.
func (s *StepStore) Renew(ctx context.Context, l jobs.Lease, d time.Duration) (jobs.Lease, jobs.State, error) {
	if err := jobs.ValidateLeaseDuration(d); err != nil {
		return jobs.Lease{}, "", err
	}
	var state jobs.State
	err := s.pool.QueryRow(ctx, `
		UPDATE job_steps SET lease_expires_at = clock_timestamp() + $5::interval, updated_at = now()
		WHERE id = $1 AND lease_owner = $2 AND fencing_token = $3 AND dispatch_generation = $4
		  AND state IN ('running', 'cancel_requested') AND lease_expires_at > clock_timestamp()
		RETURNING lease_expires_at, state`,
		l.StepID, l.Owner, l.FencingToken, l.DispatchGeneration, d).Scan(&l.ExpiresAt, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		// Diagnose without changing anything.
		var lerr error
		_ = WithTx(ctx, s.pool, func(tx pgx.Tx) error {
			_, lerr = checkLease(ctx, tx, l)
			return nil
		})
		if lerr == nil {
			lerr = fmt.Errorf("%w: lease changed concurrently", jobs.ErrFenced)
		}
		return jobs.Lease{}, "", lerr
	}
	if err != nil {
		return jobs.Lease{}, "", mapErr(err)
	}
	return l, state, nil
}

// EmbeddingResult describes a committed embedding completion.
type EmbeddingResult struct {
	EmbeddingID string
	// Reused is true when an effective embedding for the same asset
	// revision and profile already existed; it is kept unchanged (policy:
	// the first committed result is the effective one) and the step still
	// succeeds.
	Reused bool
}

// CompleteEmbedding commits an embedding result in one transaction,
// conditioned on: matching owner, fencing token and dispatch generation;
// unexpired lease; the job not being canceled; the bound asset revision
// still active with the generation the job was accepted with; and a valid
// vector of the step profile's dimension. It writes the effective embedding
// (unique per asset revision and profile), marks the step succeeded,
// refreshes the job aggregate and appends events.
//
// Stale attempts get jobs.ErrFenced, jobs.ErrLeaseLost or
// jobs.ErrStaleDispatch; invalidated input gets jobs.ErrInputInvalidated;
// an invalid vector (rejected by jobs.ValidateVector, by pgvector's input
// parser or by the profile dimension key) gets jobs.ErrInvalidVector; a
// deadlock or serialization failure gets jobs.ErrRetryable. In all these
// cases nothing changes. If cancellation was requested, cancel wins: the
// step becomes canceled, no result is written and jobs.ErrCanceled is
// returned.
func (s *StepStore) CompleteEmbedding(ctx context.Context, l jobs.Lease, vector []float32) (EmbeddingResult, error) {
	var res EmbeddingResult
	var outcome error
	err := WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		job, err := getJob(ctx, tx, l.JobID, true)
		if err != nil {
			return err
		}
		st, err := checkLease(ctx, tx, l)
		if err != nil {
			return err
		}
		if st.State == jobs.StateCancelRequested {
			outcome = fmt.Errorf("%w: result rejected", jobs.ErrCanceled)
			return finishCanceled(ctx, tx, job, st)
		}
		var gen int64
		var assetLC, revLC string
		err = tx.QueryRow(ctx, `
			SELECT a.generation, a.lifecycle, r.lifecycle
			FROM assets a JOIN asset_revisions r ON r.asset_id = a.id
			WHERE a.id = $1 AND r.revision = $2
			FOR SHARE OF a, r`, job.AssetID, job.AssetRevision).Scan(&gen, &assetLC, &revLC)
		if err != nil {
			return wrapNotFound(err, "asset revision")
		}
		if gen != job.AssetGeneration || assetLC != string(jobs.AssetActive) || revLC != string(jobs.RevisionActive) {
			return fmt.Errorf("%w: asset revision or generation changed", jobs.ErrInputInvalidated)
		}
		if st.ProfileID == "" {
			return fmt.Errorf("%w: step %s has no profile binding", jobs.ErrInvalidArgument, st.Name)
		}
		p, err := getProfile(ctx, tx, st.ProfileID)
		if err != nil {
			return err
		}
		if err := jobs.ValidateVector(vector, p.Dimension); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO embeddings (asset_id, asset_revision, profile_id, dimension, embedding,
			                        job_id, step_id, attempt, fencing_token)
			VALUES ($1, $2, $3, $4, $5::text::public.vector, $6, $7, $8, $9)
			ON CONFLICT (asset_id, asset_revision, profile_id) DO NOTHING
			RETURNING id`,
			job.AssetID, job.AssetRevision, p.ID, p.Dimension, FormatVector(vector),
			job.ID, st.ID, st.Attempt, st.FencingToken).Scan(&res.EmbeddingID)
		if errors.Is(err, pgx.ErrNoRows) {
			res.Reused = true
			err = tx.QueryRow(ctx, `SELECT id FROM embeddings WHERE asset_id = $1 AND asset_revision = $2 AND profile_id = $3`,
				job.AssetID, job.AssetRevision, p.ID).Scan(&res.EmbeddingID)
		}
		if err != nil {
			return mapVectorErr(fmt.Errorf("postgres: write embedding: %w", err))
		}
		if _, err := tx.Exec(ctx, `
			UPDATE job_steps SET state = 'succeeded', lease_owner = NULL, lease_expires_at = NULL,
			       error_category = NULL, error_code = NULL, error_message = NULL,
			       finished_at = now(), updated_at = now()
			WHERE id = $1`, st.ID); err != nil {
			return err
		}
		if _, err := appendEvent(ctx, tx, job.ID, EventStepSucceeded, map[string]any{
			"step_id": st.ID, "step": st.Name, "attempt": st.Attempt,
			"embedding_id": res.EmbeddingID, "result_reused": res.Reused,
		}); err != nil {
			return err
		}
		_, err = refreshJobState(ctx, tx, job.ID, job.State)
		return err
	})
	if err != nil {
		return EmbeddingResult{}, mapErr(err)
	}
	if outcome != nil {
		return EmbeddingResult{}, outcome
	}
	return res, nil
}

// Fail records a failed attempt reported by its owner, under the same lease
// conditions as completion. A transient failure with attempts remaining
// moves to retry_wait due at clock_timestamp() + retryDelay; otherwise the
// step fails terminally. If cancellation was requested the step becomes
// canceled. It returns the resulting step state.
func (s *StepStore) Fail(ctx context.Context, l jobs.Lease, f jobs.Failure, retryDelay time.Duration) (jobs.State, error) {
	if err := f.Validate(); err != nil {
		return "", err
	}
	if retryDelay < 0 || retryDelay > jobs.MaxRetryDelay {
		return "", fmt.Errorf("%w: retry delay must be within 0..%s", jobs.ErrInvalidArgument, jobs.MaxRetryDelay)
	}
	var result jobs.State
	err := WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		job, err := getJob(ctx, tx, l.JobID, true)
		if err != nil {
			return err
		}
		st, err := checkLease(ctx, tx, l)
		if err != nil {
			return err
		}
		if st.State == jobs.StateCancelRequested {
			result = jobs.StateCanceled
			return finishCanceled(ctx, tx, job, st)
		}
		result, err = failStep(ctx, tx, job, st, f, retryDelay, EventStepAttemptFailed)
		return err
	})
	if err != nil {
		return "", mapErr(err)
	}
	return result, nil
}

// Reclaimed reports one expired lease recovered by ReclaimExpired.
type Reclaimed struct {
	JobID   string
	StepID  string
	Attempt int
	State   jobs.State
}

// ReclaimExpired recovers up to limit steps whose lease expired (see the
// StepStore policy). retryDelay maps the expired attempt number to the
// backoff before the step is due again; nil means due immediately. Each step
// is reclaimed in its own transaction under the job lock, so concurrent
// reclaimers and late completions cannot both win.
func (s *StepStore) ReclaimExpired(ctx context.Context, limit int, retryDelay func(attempt int) time.Duration) ([]Reclaimed, error) {
	if limit < 1 || limit > MaxReclaimBatch {
		return nil, fmt.Errorf("%w: reclaim limit must be 1..%d", jobs.ErrInvalidArgument, MaxReclaimBatch)
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id FROM job_steps
		WHERE state IN ('running', 'cancel_requested') AND lease_expires_at <= clock_timestamp()
		ORDER BY lease_expires_at LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var out []Reclaimed
	for _, id := range ids {
		var rec *Reclaimed
		err := WithTx(ctx, s.pool, func(tx pgx.Tx) error {
			job, err := lockJobOfStep(ctx, tx, id)
			if err != nil {
				return err
			}
			var expired bool
			st, err := scanStep(tx.QueryRow(ctx, stepSelect+" WHERE id = $1 FOR UPDATE", id))
			if err != nil {
				return err
			}
			if !st.State.Leased() {
				return nil
			}
			if err := tx.QueryRow(ctx, `SELECT lease_expires_at <= clock_timestamp() FROM job_steps WHERE id = $1`, id).Scan(&expired); err != nil {
				return err
			}
			if !expired {
				return nil // renewed concurrently
			}
			if _, err := tx.Exec(ctx, `UPDATE job_steps SET fencing_token = fencing_token + 1 WHERE id = $1`, id); err != nil {
				return err
			}
			rec = &Reclaimed{JobID: job.ID, StepID: id, Attempt: st.Attempt}
			if st.State == jobs.StateCancelRequested {
				rec.State = jobs.StateCanceled
				return finishCanceled(ctx, tx, job, st)
			}
			var delay time.Duration
			if retryDelay != nil {
				delay = min(max(retryDelay(st.Attempt), 0), jobs.MaxRetryDelay)
			}
			rec.State, err = failStep(ctx, tx, job, st, jobs.Failure{
				Category: jobs.CategoryTransient, Code: jobs.CodeLeaseExpired,
				Message: "attempt lease expired before completion",
			}, delay, EventStepLeaseExpired)
			return err
		})
		if err != nil {
			return out, mapErr(err)
		}
		if rec != nil {
			out = append(out, *rec)
		}
	}
	return out, nil
}

// failStep moves a leased running step to retry_wait or failed. It records
// the cause event (attempt failed or lease expired) followed by the outcome
// event (retry scheduled or failed).
func failStep(ctx context.Context, tx pgx.Tx, job jobs.Job, st jobs.Step, f jobs.Failure, delay time.Duration, event string) (jobs.State, error) {
	next := jobs.StateFailed
	if jobs.ShouldRetry(f.Category, st.Attempt, st.MaxAttempts) {
		next = jobs.StateRetryWait
	}
	if err := jobs.CheckTransition(st.State, next); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE job_steps SET state = $2, lease_owner = NULL, lease_expires_at = NULL,
		       due_at = CASE WHEN $2 = 'retry_wait' THEN clock_timestamp() + $3::interval END,
		       finished_at = CASE WHEN $2 = 'failed' THEN now() END,
		       error_category = $4, error_code = $5, error_message = $6, updated_at = now()
		WHERE id = $1`, st.ID, next, delay, f.Category, f.Code, f.Message); err != nil {
		return "", err
	}
	if _, err := appendEvent(ctx, tx, job.ID, event, map[string]any{
		"step_id": st.ID, "step": st.Name, "attempt": st.Attempt, "state": next,
		"error_category": f.Category, "error_code": f.Code,
	}); err != nil {
		return "", err
	}
	outcome := EventStepFailed
	if next == jobs.StateRetryWait {
		outcome = EventStepRetryScheduled
	}
	if _, err := appendEvent(ctx, tx, job.ID, outcome, map[string]any{
		"step_id": st.ID, "step": st.Name, "attempt": st.Attempt, "max_attempts": st.MaxAttempts,
	}); err != nil {
		return "", err
	}
	_, err := refreshJobState(ctx, tx, job.ID, job.State)
	return next, err
}

// finishCanceled completes cancellation of a cancel_requested step.
func finishCanceled(ctx context.Context, tx pgx.Tx, job jobs.Job, st jobs.Step) error {
	if _, err := tx.Exec(ctx, `
		UPDATE job_steps SET state = 'canceled', lease_owner = NULL, lease_expires_at = NULL,
		       finished_at = now(), updated_at = now()
		WHERE id = $1`, st.ID); err != nil {
		return err
	}
	if _, err := appendEvent(ctx, tx, job.ID, EventStepCanceled, map[string]any{"step_id": st.ID, "step": st.Name}); err != nil {
		return err
	}
	_, err := refreshJobState(ctx, tx, job.ID, job.State)
	return err
}

// lockJobOfStep locks the job row of a step (job first, see package doc).
func lockJobOfStep(ctx context.Context, tx pgx.Tx, stepID string) (jobs.Job, error) {
	var jobID string
	if err := tx.QueryRow(ctx, `SELECT job_id FROM job_steps WHERE id = $1`, stepID).Scan(&jobID); err != nil {
		return jobs.Job{}, mapErr(wrapNotFound(err, "step"))
	}
	return getJob(ctx, tx, jobID, true)
}

// checkLease locks the step row and verifies the attempt still owns it.
// Order of checks: ownership/token (ErrFenced), dispatch generation
// (ErrStaleDispatch), expiry (ErrLeaseLost).
func checkLease(ctx context.Context, tx pgx.Tx, l jobs.Lease) (jobs.Step, error) {
	var live bool
	st, err := scanStep(tx.QueryRow(ctx, stepSelect+" WHERE id = $1 FOR UPDATE", l.StepID))
	if err != nil {
		return jobs.Step{}, mapErr(err)
	}
	if st.JobID != l.JobID {
		return jobs.Step{}, fmt.Errorf("%w: lease job does not match step", jobs.ErrInvalidArgument)
	}
	if !st.State.Leased() || st.LeaseOwner != l.Owner || st.FencingToken != l.FencingToken {
		return jobs.Step{}, fmt.Errorf("%w: step is %s with token %d", jobs.ErrFenced, st.State, st.FencingToken)
	}
	if st.DispatchGeneration != l.DispatchGeneration {
		return jobs.Step{}, fmt.Errorf("%w: step generation is %d", jobs.ErrStaleDispatch, st.DispatchGeneration)
	}
	if err := tx.QueryRow(ctx, `SELECT lease_expires_at > clock_timestamp() FROM job_steps WHERE id = $1`, l.StepID).Scan(&live); err != nil {
		return jobs.Step{}, err
	}
	if !live {
		return jobs.Step{}, fmt.Errorf("%w: lease expired", jobs.ErrLeaseLost)
	}
	return st, nil
}

const stepSelect = `
	SELECT id, job_id, name, depends_on, profile_id, state, attempt, max_attempts, lease_owner, lease_expires_at,
	       fencing_token, dispatch_generation, due_at, error_category, error_code, error_message,
	       created_at, updated_at, started_at, finished_at
	FROM job_steps`

func scanStep(row pgx.Row) (jobs.Step, error) {
	var s jobs.Step
	var profile, owner, cat, code, msg *string
	err := row.Scan(&s.ID, &s.JobID, &s.Name, &s.DependsOn, &profile, &s.State, &s.Attempt, &s.MaxAttempts,
		&owner, &s.LeaseExpiresAt, &s.FencingToken, &s.DispatchGeneration, &s.DueAt, &cat, &code, &msg,
		&s.CreatedAt, &s.UpdatedAt, &s.StartedAt, &s.FinishedAt)
	if err != nil {
		return jobs.Step{}, wrapNotFound(err, "step")
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	s.ProfileID, s.LeaseOwner, s.ErrorCode, s.ErrorMessage = deref(profile), deref(owner), deref(code), deref(msg)
	s.ErrorCategory = jobs.ErrorCategory(deref(cat))
	return s, nil
}

// FormatVector renders v in pgvector text input format, e.g. "[1,-0.5,3e-07]".
// Components use the shortest representation that round-trips float32.
func FormatVector(v []float32) string {
	var b strings.Builder
	b.Grow(len(v)*10 + 2)
	b.WriteByte('[')
	for i, x := range v {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.FormatFloat(float64(x), 'g', -1, 32))
	}
	b.WriteByte(']')
	return b.String()
}
