package jobs

import (
	"errors"
	"fmt"
)

// P2ContentRatingRefreshPlanVersion is an explicit refresh of a stored
// revision with the configured content-rating-enabled vision profile.
// It is not selectable as an upload plan.
const P2ContentRatingRefreshPlanVersion = "p2-content-rating-refresh-v1"

// ErrContentRatingRefreshBusy means a different analysis job must finish
// before this revision can be refreshed safely.
var ErrContentRatingRefreshBusy = errors.New("another analysis of the revision is in progress")

// p2ContentRatingRefresh reuses existing worker steps. Attributes regenerate
// or reuse the verified derivative, including for older P1-only uploads.
// Vision is required for this explicit refresh: provider failure must not
// replace the previous snapshot. An ordinary successful vision response
// may still carry a failed NSFW extension, according to its own contract.
// Only configured snapshot-bound representations run; no visual, region,
// comparison, ingestion, metadata or automatic writeback step is added.
func p2ContentRatingRefresh(b SemanticBindings) (Plan, error) {
	steps := []StepSpec{
		{Name: P2VerifyStoredStep, MaxAttempts: P2VerifyStoredMaxAttempts},
		{Name: P2AttributesStep, DependsOn: []string{P2VerifyStoredStep}, MaxAttempts: P2AttributesMaxAttempts},
		{Name: P2VisionStep, DependsOn: []string{P2AttributesStep}, ProfileID: b.Vision, MaxAttempts: P2VisionMaxAttempts},
		{Name: P2SnapshotStep, DependsOn: []string{P2VisionStep}, MaxAttempts: P2SnapshotMaxAttempts},
	}
	seen := map[string]bool{b.Vision: true}
	for _, id := range []string{b.Embedding, b.RegionEmbedding} {
		if id != "" {
			seen[id] = true
		}
	}
	for _, rep := range []struct{ name, id string }{
		{P2EmbedSemanticStep, b.Semantic}, {P2EmbedAffectiveStep, b.Affective},
		{P2EmbedSubjectStep, b.Subject}, {P2EmbedEnrichedStep, b.Enriched},
	} {
		if rep.id == "" {
			continue
		}
		if !ValidProfileID(rep.id) || seen[rep.id] {
			return Plan{}, fmt.Errorf("%w: invalid or duplicate content rating refresh profile for %s", ErrInvalidArgument, rep.name)
		}
		seen[rep.id] = true
		steps = append(steps, StepSpec{Name: rep.name, DependsOn: []string{P2SnapshotStep}, ProfileID: rep.id, Optional: true, MaxAttempts: 4})
	}
	p := Plan{Version: P2ContentRatingRefreshPlanVersion, Steps: steps}
	return p, p.Validate()
}
