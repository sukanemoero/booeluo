package jobs

import "testing"

func TestFineGrainedPlansBindOptionalSteps(t *testing.T) {
	b := DefaultSemanticBindings()
	b.Semantic = "sem-v1"
	b.Affective = "aff-v1"
	b.Subject = "subject-v1"
	b.RegionEmbedding = "region-v1"
	b.Enriched = "enriched-v1"
	for _, version := range []string{P2FineGrainedPlanVersion, P2FineGrainedRefreshPlanVersion} {
		p, err := PlanWithBindings(version, b)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		got := BindingsOf(p)
		if got.Subject != b.Subject || got.RegionEmbedding != b.RegionEmbedding || got.Enriched != b.Enriched {
			t.Fatalf("bindings %+v", got)
		}
		for step, profile := range map[string]string{P2EmbedSubjectStep: b.Subject, P2EmbedRegionStep: b.RegionEmbedding, P2EmbedEnrichedStep: b.Enriched} {
			s, ok := p.StepByName(step)
			if !ok || !s.Optional || s.ProfileID != profile || !StepRequiresProfile(step) {
				t.Fatalf("step %+v", s)
			}
		}
		region, _ := p.StepByName(P2EmbedRegionStep)
		if region.FanIn != P2RegionDetectStep {
			t.Fatal("region does not wait for children")
		}
	}
	if !IsUploadPlan(P2FineGrainedPlanVersion) || IsUploadPlan(P2FineGrainedRefreshPlanVersion) || !VerifiesStored(P2FineGrainedRefreshPlanVersion) {
		t.Fatal("plan admission predicates")
	}
	b.Subject = b.Semantic
	if _, err := PlanWithBindings(P2FineGrainedPlanVersion, b); err == nil {
		t.Fatal("duplicate representation profile")
	}
}
