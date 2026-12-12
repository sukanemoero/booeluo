package jobs

import (
	"fmt"
	"strings"
)

const ImageRelationshipsCapability = "image_relationships"

// ReprocessVersion is an allowlist of immutable stored-revision plans.
// A target is a capability, not an arbitrary caller-defined DAG.
func ReprocessVersion(target string) (string, bool) {
	switch target {
	case ImageRelationshipsCapability, P2VisionStep, P2ContentRatingStep, P2EmbedImageStep, P2EmbedSemanticStep,
		P2EmbedAffectiveStep, P2EmbedSubjectStep, P2EmbedEnrichedStep,
		P2RegionDetectStep, P2EmbedRegionStep, P2CompareSelectStep, P2SnapshotStep:
		return "p2-reprocess-" + strings.ReplaceAll(target, "_", "-") + "-v1", true
	}
	return "", false
}

// ReprocessTarget is the inverse of the closed version registry.
func ReprocessTarget(version string) (string, bool) {
	target := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(version, "p2-reprocess-"), "-v1"), "-", "_")
	v, ok := ReprocessVersion(target)
	return target, ok && v == version
}

// RepairTarget maps a failed branch child to its owning capability. Fan-out
// manifests are regenerated as a unit; callers cannot select a child DAG.
func RepairTarget(name string) string {
	switch name {
	case P2AttributesStep:
		return ImageRelationshipsCapability
	case P2RegionAnalyzeStep:
		return P2RegionDetectStep
	case P2ComparePairStep:
		return P2CompareSelectStep
	case P2IndexStep:
		return P2EmbedImageStep
	default:
		return name
	}
}

func reprocessBindings(target string) []string {
	switch target {
	case P2VisionStep:
		return []string{BindingVision}
	case P2ContentRatingStep:
		return []string{BindingContentRating}
	case P2EmbedImageStep:
		return []string{BindingEmbedding}
	case P2EmbedSemanticStep:
		return []string{BindingSemantic}
	case P2EmbedAffectiveStep:
		return []string{BindingAffective}
	case P2EmbedSubjectStep:
		return []string{BindingSubject}
	case P2EmbedEnrichedStep:
		return []string{BindingEnriched}
	case P2RegionDetectStep:
		return []string{BindingRegions}
	case P2EmbedRegionStep:
		return []string{BindingRegions, BindingRegionEmbedding}
	case P2CompareSelectStep:
		return []string{BindingCompare}
	}
	return nil
}

func reprocessPlan(target string, b SemanticBindings) (Plan, error) {
	version, ok := ReprocessVersion(target)
	if !ok {
		return Plan{}, ErrNotFound
	}
	p := Plan{Version: version, Steps: []StepSpec{{Name: P2VerifyStoredStep, MaxAttempts: P2VerifyStoredMaxAttempts}}}
	add := func(name, after, profile string, attempts int, optional bool) {
		p.Steps = append(p.Steps, StepSpec{Name: name, DependsOn: []string{after}, ProfileID: profile, MaxAttempts: attempts, Optional: optional})
	}
	reps := []struct{ name, id string }{
		{P2EmbedSemanticStep, b.Semantic}, {P2EmbedAffectiveStep, b.Affective},
		{P2EmbedSubjectStep, b.Subject}, {P2EmbedEnrichedStep, b.Enriched},
	}
	snapshot := func(after string) {
		add(P2SnapshotStep, after, "", P2SnapshotMaxAttempts, false)
		// New snapshot invalidates snapshot-bound vectors. Rebuild configured
		// representations only; no unrelated visual or comparison requests.
		for _, rep := range reps {
			if rep.id != "" {
				add(rep.name, P2SnapshotStep, rep.id, 4, true)
			}
		}
	}
	switch target {
	case ImageRelationshipsCapability:
		add(P2AttributesStep,P2VerifyStoredStep,"",P2AttributesMaxAttempts,false)
	case P2VisionStep, P2ContentRatingStep:
		add(P2AttributesStep, P2VerifyStoredStep, "", P2AttributesMaxAttempts, false)
		id := b.Vision
		attempts := P2VisionMaxAttempts
		if target == P2ContentRatingStep {
			id, attempts = b.ContentRating, P2ContentRatingMaxAttempts
		}
		add(target, P2AttributesStep, id, attempts, false)
		snapshot(target)
	case P2SnapshotStep:
		snapshot(P2VerifyStoredStep)
	case P2EmbedImageStep:
		add(P2AttributesStep, P2VerifyStoredStep, "", P2AttributesMaxAttempts, false)
		add(target, P2AttributesStep, b.Embedding, P2EmbedImageMaxAttempts, false)
		add(P2IndexStep, target, "", P2IndexMaxAttempts, false)
	case P2RegionDetectStep, P2EmbedRegionStep:
		det := p2V3BranchSteps(P2VerifyStoredStep, P2VerifyStoredStep, "", b)[0]
		det.Optional = false
		p.Steps = append(p.Steps, det)
		if b.RegionEmbedding != "" {
			p.Steps = append(p.Steps, StepSpec{Name: P2EmbedRegionStep, DependsOn: []string{P2RegionDetectStep},
				FanIn: P2RegionDetectStep, ProfileID: b.RegionEmbedding, MaxAttempts: 4, Optional: target != P2EmbedRegionStep})
		}
	case P2CompareSelectStep:
		cmp := p2V3BranchSteps(P2VerifyStoredStep, P2VerifyStoredStep, "", b)[1]
		cmp.Optional = false
		p.Steps = append(p.Steps, cmp)
	default:
		for _, rep := range reps {
			if rep.name == target {
				add(target, P2VerifyStoredStep, rep.id, 4, false)
				break
			}
		}
	}
	seen := map[string]bool{}
	for _, st := range p.Steps {
		if st.ProfileID != "" {
			if seen[st.ProfileID] {
				return Plan{}, fmt.Errorf("%w: duplicate targeted plan profile", ErrInvalidArgument)
			}
			seen[st.ProfileID] = true
		}
	}
	return p, p.Validate()
}
