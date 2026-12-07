package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/metadata"
)

// AnalysisRefreshScope is the idempotency scope of the p2-semantic-v3
// region/comparison refresh jobs created by CreateAnalysisRefresh.
const AnalysisRefreshScope = "POST/v1/assets/analysis/refresh"

// EventAnalysisRefresh is appended to an accepted analysis refresh job.
const EventAnalysisRefresh = "analysis.refresh_requested"

// CreateAnalysisRefresh accepts a p2-semantic-v3-refresh job (region and
// comparison branches) for the current revision of a stored staged_upload
// asset, owned by principal (any owner for an admin). The job runs as
// principal: compare_select only plans pairs with assets principal can see.
//
// Idempotency follows CreateMetadataRefresh ((principal, scope, key) is
// unique; a replay returns the existing job with created=false). At most
// one non-terminal refresh job exists per revision: while one exists it is
// returned with created=false.
//
// Errors: jobs.ErrNotFound (unknown or invisible asset), jobs.ErrConflict
// (key reused), jobs.ErrInvalidArgument with jobs.ErrPlanSourceMismatch
// (not a staged_upload asset), jobs.ErrInputInvalidated (inactive),
// jobs.ErrInvalidTransition with metadata.ErrNotStored (not stored),
// jobs.ErrQuarantined.
func (s *JobStore) CreateAnalysisRefresh(ctx context.Context, principal string, admin bool, assetID, key, traceID string) (jobs.Job, bool, error) {
	var job jobs.Job
	var created bool
	err := WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var gen int64
		var revision int
		var assetLC, revLC string
		var source jobs.SourceType
		var quarantined bool
		err := tx.QueryRow(ctx, `
			SELECT a.generation, a.current_revision, a.lifecycle, r.lifecycle, a.source_type,
			       EXISTS (SELECT 1 FROM asset_integrity qi WHERE qi.asset_id = a.id AND qi.quarantined)
			FROM assets a JOIN asset_revisions r ON r.asset_id = a.id AND r.revision = a.current_revision
			WHERE a.id = $1 AND ($2::boolean OR a.owner_principal = $3)
			FOR SHARE OF a, r`, assetID, admin, principal).Scan(&gen, &revision, &assetLC, &revLC, &source, &quarantined)
		if err != nil {
			return mapErr(wrapNotFound(err, "asset"))
		}
		nj, err := jobs.P2SemanticV3RefreshPlan().NewJob(jobs.Submission{Principal: principal, Scope: AnalysisRefreshScope,
			IdempotencyKey: key, AssetID: assetID, AssetRevision: revision, TraceID: traceID})
		if err != nil {
			return err
		}
		nj.AnyStagedOwner = admin
		existing, found, err := findJobByKey(ctx, tx, nj)
		if err != nil || found {
			job = existing
			return err
		}
		if source != jobs.SourceStagedUpload {
			return fmt.Errorf("%w: %w: only a stored staged_upload revision can be analysed", jobs.ErrInvalidArgument,
				jobs.ErrPlanSourceMismatch)
		}
		if assetLC != string(jobs.AssetActive) || revLC != string(jobs.RevisionActive) {
			return fmt.Errorf("%w: asset revision is not active", jobs.ErrInputInvalidated)
		}
		if quarantined {
			return fmt.Errorf("%w: asset %s", jobs.ErrQuarantined, assetID)
		}
		state, err := lockStorageRow(ctx, tx, assetID, revision)
		if err != nil {
			return err
		}
		if state != "stored" {
			return fmt.Errorf("%w: %w", jobs.ErrInvalidTransition, metadata.ErrNotStored)
		}
		var active string
		err = tx.QueryRow(ctx, `
			SELECT j.id::text FROM jobs j
			WHERE j.asset_id = $1 AND j.asset_revision = $2 AND j.plan_version = $3
			  AND j.state NOT IN ('succeeded', 'failed', 'canceled', 'superseded')
			ORDER BY j.created_at, j.id LIMIT 1`, assetID, revision, jobs.P2SemanticV3RefreshPlanVersion).Scan(&active)
		switch {
		case err == nil:
			job, err = getJob(ctx, tx, active, false)
			return err
		case !errors.Is(err, pgx.ErrNoRows):
			return mapErr(err)
		}
		job, created, err = insertJob(ctx, tx, nj, gen)
		if err != nil || !created {
			return err
		}
		if _, err := appendEvent(ctx, tx, job.ID, EventAnalysisRefresh, map[string]any{
			"actor": principal, "admin": admin, "asset_id": assetID, "asset_revision": revision, "plan_version": nj.PlanVersion,
		}); err != nil {
			return err
		}
		job, err = getJob(ctx, tx, job.ID, false)
		return err
	})
	if err != nil {
		return jobs.Job{}, false, mapErr(err)
	}
	return job, created, nil
}
