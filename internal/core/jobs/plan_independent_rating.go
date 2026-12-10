package jobs

import (
	"fmt"
	"slices"
)

const (
	P2IndependentRatingPlanVersion    = "p2-semantic-v6"
	P2IndependentRatingRefreshVersion = "p2-content-rating-refresh-v2"
	P2ContentRatingStep               = "content_rating"
	P2ContentRatingMaxAttempts        = 4
)

// independentRatingUpload adds one optional sibling of vision, and makes
// the existing snapshot wait for its terminal outcome. No old plan or
// profile document is changed. Both branches can fail independently.
func independentRatingUpload(b SemanticBindings) (Plan, error) {
	p, err := PlanWithBindings(P2FineGrainedPlanVersion, b)
	if err != nil {
		return Plan{}, err
	}
	for _, st := range p.Steps {
		if st.ProfileID == b.ContentRating || st.FanOut != nil && st.FanOut.Child.ProfileID == b.ContentRating {
			return Plan{}, fmt.Errorf("%w: content rating requires its own profile", ErrInvalidArgument)
		}
	}
	p.Version = P2IndependentRatingPlanVersion
	for i := range p.Steps {
		if p.Steps[i].Name != P2SnapshotStep {
			continue
		}
		p.Steps[i].OptionalDependsOn = append(slices.Clone(p.Steps[i].OptionalDependsOn), P2ContentRatingStep)
		p.Steps = slices.Insert(p.Steps, i, StepSpec{Name: P2ContentRatingStep, ProfileID: b.ContentRating,
			DependsOn: []string{P2AttributesStep}, Optional: true, MaxAttempts: P2ContentRatingMaxAttempts})
		return p, p.Validate()
	}
	return Plan{}, fmt.Errorf("%w: missing snapshot step", ErrInvalidArgument)
}

// independentRatingRefresh reuses verified storage/derivative preparation
// but never reruns the ordinary vision recognizer. The explicit rating
// step must succeed before rebuilding the snapshot and its text vectors.
// A failed provider call leaves the previous snapshot intact.
func independentRatingRefresh(b SemanticBindings) (Plan, error) {
	steps := []StepSpec{
		{Name: P2VerifyStoredStep, MaxAttempts: P2VerifyStoredMaxAttempts},
		{Name: P2AttributesStep, DependsOn: []string{P2VerifyStoredStep}, MaxAttempts: P2AttributesMaxAttempts},
		{Name: P2ContentRatingStep, DependsOn: []string{P2AttributesStep}, ProfileID: b.ContentRating, MaxAttempts: P2ContentRatingMaxAttempts},
		{Name: P2SnapshotStep, DependsOn: []string{P2ContentRatingStep}, MaxAttempts: P2SnapshotMaxAttempts},
	}
	seen := map[string]bool{b.ContentRating: true}
	for _, rep := range []struct{ name, id string }{
		{P2EmbedSemanticStep, b.Semantic}, {P2EmbedAffectiveStep, b.Affective},
		{P2EmbedSubjectStep, b.Subject}, {P2EmbedEnrichedStep, b.Enriched},
	} {
		if rep.id == "" {
			continue
		}
		if !ValidProfileID(rep.id) || seen[rep.id] {
			return Plan{}, fmt.Errorf("%w: invalid or duplicate independent rating refresh profile for %s", ErrInvalidArgument, rep.name)
		}
		seen[rep.id] = true
		steps = append(steps, StepSpec{Name: rep.name, ProfileID: rep.id, DependsOn: []string{P2SnapshotStep}, Optional: true, MaxAttempts: 4})
	}
	p := Plan{Version: P2IndependentRatingRefreshVersion, Steps: steps}
	return p, p.Validate()
}
