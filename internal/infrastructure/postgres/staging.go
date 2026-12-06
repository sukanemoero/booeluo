package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
)

// MaxStagedLookup bounds the storage references of one LookupStaged call
// and the rows of one ListReleasable call.
const MaxStagedLookup = 1000

// nonTerminalJob is true for a job bound to the revision r of asset a whose
// aggregate state is not terminal. A failed job is terminal here: it is
// retried only explicitly, and only while its input is still active.
const nonTerminalJob = `EXISTS (SELECT 1 FROM jobs j WHERE j.asset_id = a.id AND j.asset_revision = r.revision
	AND j.state NOT IN ('succeeded', 'failed', 'canceled', 'superseded'))`

// idleSince is the later of the revision's creation and the last change of
// any job bound to it (database time).
const idleSince = `greatest(r.created_at, coalesce((SELECT max(j.updated_at) FROM jobs j
	WHERE j.asset_id = a.id AND j.asset_revision = r.revision), r.created_at))`

var errStagedReplay = errors.New("postgres: staged upload replay")

// CreateStaged registers a staged mock input as a new asset (revision 1,
// source key = storage reference, owned by the job's principal) and accepts the job built for it by build
// in one transaction, so a job exists exactly when its input is registered.
//
// Idempotency follows Create: an existing job under the same (principal,
// scope, key) is returned with created=false when its request hash equals
// the new job's, and jobs.ErrConflict otherwise; a concurrent request with
// the same key creates exactly one job. In both cases the transaction is
// rolled back, so the caller's file stays unregistered and can be removed.
func (s *JobStore) CreateStaged(ctx context.Context, c jobs.AssetContent, build func(assetID string, revision int) (jobs.NewJob, error)) (job jobs.Job, created bool, err error) {
	if c.SourceType != jobs.SourceStagedMock {
		return jobs.Job{}, false, fmt.Errorf("%w: staged content must have source type %s", jobs.ErrInvalidArgument, jobs.SourceStagedMock)
	}
	if err := c.Validate(); err != nil {
		return jobs.Job{}, false, err
	}
	err = WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, `INSERT INTO assets (source_type, source_key) VALUES ($1, $2) RETURNING id`,
			c.SourceType, c.StorageRef).Scan(&id); err != nil {
			return mapErr(fmt.Errorf("postgres: insert staged asset: %w", err))
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO asset_revisions (asset_id, revision, sha256, size_bytes, storage_ref)
			VALUES ($1, 1, $2, $3, $4)`, id, c.SHA256[:], c.Size, c.StorageRef); err != nil {
			return mapErr(fmt.Errorf("postgres: insert staged asset revision: %w", err))
		}
		nj, err := build(id, 1)
		if err != nil {
			return err
		}
		if err := nj.Validate(); err != nil {
			return err
		}
		if nj.AssetID != id || nj.AssetRevision != 1 {
			return fmt.Errorf("%w: staged job must be bound to the new asset revision", jobs.ErrInvalidArgument)
		}
		// The uploading principal owns the input: only it (or an admin)
		// may bind it to further jobs (JobStore.Create).
		if _, err := tx.Exec(ctx, `UPDATE assets SET owner_principal = $2 WHERE id = $1`, id, nj.Principal); err != nil {
			return mapErr(fmt.Errorf("postgres: set staged asset owner: %w", err))
		}
		existing, found, err := findJobByKey(ctx, tx, nj)
		if err != nil {
			return err
		}
		if found {
			job = existing
			return errStagedReplay
		}
		var inserted bool
		job, inserted, err = insertJob(ctx, tx, nj, 1)
		if err != nil {
			return err
		}
		if !inserted {
			return errStagedReplay
		}
		created = true
		return nil
	})
	if errors.Is(err, errStagedReplay) {
		return job, false, nil
	}
	if err != nil {
		return jobs.Job{}, false, err
	}
	return job, created, nil
}

// StagingStore reads and releases staged mock inputs for staging cleanup.
type StagingStore struct {
	pool *pgxpool.Pool
}

// NewStagingStore returns a StagingStore using pool.
func NewStagingStore(pool *pgxpool.Pool) *StagingStore { return &StagingStore{pool: pool} }

// LookupStaged returns the staged revisions registered under the given
// storage references (at most MaxStagedLookup), keyed by reference.
// References without a staged revision are absent from the map.
func (s *StagingStore) LookupStaged(ctx context.Context, refs []string) (map[string]jobs.StagedRevision, error) {
	if len(refs) > MaxStagedLookup {
		return nil, fmt.Errorf("%w: at most %d references per lookup", jobs.ErrInvalidArgument, MaxStagedLookup)
	}
	out := make(map[string]jobs.StagedRevision, len(refs))
	if len(refs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id::text, r.revision, r.storage_ref,
		       a.lifecycle = 'active' AND r.lifecycle = 'active', `+nonTerminalJob+`, r.created_at
		FROM assets a JOIN asset_revisions r ON r.asset_id = a.id
		WHERE a.source_type = 'staged_mock' AND a.source_key = ANY ($1) AND r.storage_ref = a.source_key`, refs)
	if err != nil {
		return nil, mapErr(err)
	}
	list, err := pgx.CollectRows(rows, scanStaged)
	if err != nil {
		return nil, mapErr(err)
	}
	for _, sr := range list {
		out[sr.StorageRef] = sr
	}
	return out, nil
}

// ListReleasable returns up to limit (<= MaxStagedLookup) active staged
// revisions that no non-terminal job references and that were idle for at
// least retention: no job bound to them changed, and they were not
// created, within that time (database time). Ordered by (creation time,
// asset ID), starting after the cursor when one is given.
func (s *StagingStore) ListReleasable(ctx context.Context, retention time.Duration, after *jobs.StagedCursor, limit int) ([]jobs.StagedRevision, error) {
	if limit < 1 || limit > MaxStagedLookup || retention <= 0 {
		return nil, fmt.Errorf("%w: limit must be 1..%d and retention positive", jobs.ErrInvalidArgument, MaxStagedLookup)
	}
	var afterTime *time.Time
	var afterID *string
	if after != nil {
		afterTime, afterID = &after.CreatedAt, &after.AssetID
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id::text, r.revision, r.storage_ref, true, false, r.created_at
		FROM assets a JOIN asset_revisions r ON r.asset_id = a.id
		WHERE a.source_type = 'staged_mock' AND a.lifecycle = 'active' AND r.lifecycle = 'active'
		  AND NOT `+nonTerminalJob+`
		  AND `+idleSince+` <= now() - $1 * interval '1 microsecond'
		  AND ($3::timestamptz IS NULL OR (r.created_at, a.id) > ($3::timestamptz, $4::uuid))
		ORDER BY r.created_at, a.id
		LIMIT $2`, retention.Microseconds(), limit, afterTime, afterID)
	if err != nil {
		return nil, mapErr(err)
	}
	list, err := pgx.CollectRows(rows, scanStaged)
	return list, mapErr(err)
}

func scanStaged(r pgx.CollectableRow) (jobs.StagedRevision, error) {
	var sr jobs.StagedRevision
	err := r.Scan(&sr.AssetID, &sr.Revision, &sr.StorageRef, &sr.Active, &sr.Referenced, &sr.CreatedAt)
	return sr, err
}

// ReleaseStaged ends the retention of a staged revision so its file may be
// deleted: under the asset and revision row locks it re-checks that the
// asset is a staged_mock input, still active, not referenced by a
// non-terminal job and idle for at least retention, then marks the revision
// invalidated and the asset deleted (bumping the generation). From then on
// no job can be created for it and a failed job bound to it can no longer
// be retried (jobs.ErrInputInvalidated). released is false when any
// condition does not hold (nothing changes).
//
// Lock order: assets row, then asset_revisions row (as InvalidateRevision,
// Create and Retry), so it serializes with a concurrent Create or Retry: a
// job that commits first is seen as referencing the revision; one that
// commits later sees the inactive revision.
func (s *StagingStore) ReleaseStaged(ctx context.Context, assetID string, revision int, retention time.Duration) (released bool, err error) {
	if retention <= 0 {
		return false, fmt.Errorf("%w: retention must be positive", jobs.ErrInvalidArgument)
	}
	err = WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var st string
		if err := tx.QueryRow(ctx, `SELECT source_type FROM assets WHERE id = $1 FOR UPDATE`, assetID).Scan(&st); err != nil {
			return wrapNotFound(err, "asset")
		}
		if st != string(jobs.SourceStagedMock) {
			return fmt.Errorf("%w: asset %s is not a staged input", jobs.ErrInvalidArgument, assetID)
		}
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM asset_revisions WHERE asset_id = $1 AND revision = $2 FOR UPDATE`,
			assetID, revision).Scan(&one); err != nil {
			return wrapNotFound(err, "asset revision")
		}
		// Evaluated after both locks are held, in a new statement (and so,
		// under READ COMMITTED, a new snapshot that includes every job
		// committed before the locks were granted).
		var ok bool
		err := tx.QueryRow(ctx, `
			SELECT a.lifecycle = 'active' AND r.lifecycle = 'active' AND NOT `+nonTerminalJob+`
			       AND `+idleSince+` <= now() - $3 * interval '1 microsecond'
			FROM assets a JOIN asset_revisions r ON r.asset_id = a.id
			WHERE a.id = $1 AND r.revision = $2`, assetID, revision, retention.Microseconds()).Scan(&ok)
		if err != nil {
			return wrapNotFound(err, "asset revision")
		}
		if !ok {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE asset_revisions SET lifecycle = 'invalidated' WHERE asset_id = $1 AND revision = $2`,
			assetID, revision); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE assets SET lifecycle = 'deleted', generation = generation + 1, updated_at = now() WHERE id = $1`,
			assetID); err != nil {
			return err
		}
		released = true
		return nil
	})
	if err != nil {
		return false, mapErr(err)
	}
	return released, nil
}
