package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/comparison"
	corecontent "github.com/sukanemoero/booeluo/internal/core/content"
	"github.com/sukanemoero/booeluo/internal/core/knowledge"
	"github.com/sukanemoero/booeluo/internal/core/provider"
	"github.com/sukanemoero/booeluo/internal/core/regions"
	"github.com/sukanemoero/booeluo/internal/core/transfer"
)

// RegionReadService is the read facade of the region and comparison API
// routes (api.RegionService).
type RegionReadService struct {
	Regions     *RegionStore
	Comparisons *ComparisonStore
	Transfers   *TransferStore
}

// NewRegionReadService returns the facade over pool.
func NewRegionReadService(pool *pgxpool.Pool) *RegionReadService {
	return &RegionReadService{Regions: NewRegionStore(pool), Comparisons: NewComparisonStore(pool), Transfers: NewTransferStore(pool)}
}

// RegionSets lists region sets.
func (s *RegionReadService) RegionSets(ctx context.Context, v knowledge.Viewer, assetID string, revision, limit int) ([]regions.Set, error) {
	return s.Regions.RegionSets(ctx, v, assetID, revision, limit)
}

// RegionView returns one region.
func (s *RegionReadService) RegionView(ctx context.Context, v knowledge.Viewer, id string) (regions.Set, error) {
	return s.Regions.RegionView(ctx, v, id)
}

// ComparisonRuns lists comparison runs.
func (s *RegionReadService) ComparisonRuns(ctx context.Context, v knowledge.Viewer, assetID string, limit int) ([]comparison.Run, int, error) {
	return s.Comparisons.Runs(ctx, v, assetID, limit)
}

// ComparisonPair returns one pair.
func (s *RegionReadService) ComparisonPair(ctx context.Context, v knowledge.Viewer, id string) (comparison.PairView, error) {
	return s.Comparisons.PairView(ctx, v, id)
}

// TransferApproval returns the newest approval.
func (s *RegionReadService) TransferApproval(ctx context.Context, v knowledge.Viewer, assetID string) (transfer.Approval, error) {
	return s.Transfers.Approval(ctx, v, assetID)
}

// LatestClassification returns the newest active model classification
// observation of the revision (nil, nil when none), for the region and
// comparison selection conditions.
func (s *RegionStore) LatestClassification(ctx context.Context, ref corecontent.RevisionRef) (*provider.Classification, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM observations WHERE asset_id = $1 AND asset_revision = $2 AND source_sha256 = $3
		AND kind = 'classification' AND source_kind = 'model' AND lifecycle = 'active' ORDER BY created_at DESC, id DESC LIMIT 1`,
		ref.AssetID, ref.Revision, ref.StoredSHA256[:]).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, mapErr(err)
	}
	var c provider.Classification
	if json.Unmarshal(raw, &c) != nil || provider.ValidateClassification(c) != nil {
		// An unreadable classification is treated as missing.
		return nil, nil
	}
	return &c, nil
}
