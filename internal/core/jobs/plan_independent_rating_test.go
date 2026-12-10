package jobs

import (
	"bytes"
	"slices"
	"testing"
)

func TestIndependentRatingUploadPlan(t *testing.T) {
	b := DefaultSemanticBindings()
	b.Semantic, b.Affective, b.Subject, b.RegionEmbedding, b.Enriched = "sem-v1", "aff-v1", "subject-v1", "region-v1", "enriched-v1"
	b.ContentRating = "rating-v1"
	old, err := PlanWithBindings(P2FineGrainedPlanVersion, b)
	if err != nil {
		t.Fatal(err)
	}
	p, err := PlanWithBindings(P2IndependentRatingPlanVersion, b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := old.StepByName(P2ContentRatingStep); ok || len(p.Steps) != len(old.Steps)+1 {
		t.Fatal("old plan changed or independent step missing")
	}
	r, ok := p.StepByName(P2ContentRatingStep)
	if !ok || !r.Optional || r.ProfileID != b.ContentRating || r.MaxAttempts != 4 || !slices.Equal(r.DependsOn, []string{P2AttributesStep}) || !StepRequiresProfile(r.Name) {
		t.Fatalf("independent step %+v", r)
	}
	s, _ := p.StepByName(P2SnapshotStep)
	if !slices.Contains(s.OptionalDependsOn, P2ContentRatingStep) || !slices.Contains(s.OptionalDependsOn, P2VisionStep) {
		t.Fatalf("snapshot must await both terminal outcomes: %+v", s)
	}
	if BindingsOf(p) != b || !IsUploadPlan(p.Version) || !StoresPermanently(p.Version) || !HasRegionBranches(p.Version) || !BuildsSnapshot(p.Version) {
		t.Fatal("plan binding or predicates")
	}
	doc, err := p.Document()
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseDocument(doc)
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, err := PlanWithBindings(parsed.Version, BindingsOf(parsed))
	if err != nil {
		t.Fatal(err)
	}
	after, err := rebuilt.Document()
	if err != nil || !bytes.Equal(doc, after) {
		t.Fatal("independent plan document did not round trip", err)
	}
	b.ContentRating = b.Vision
	if _, err := PlanWithBindings(p.Version, b); err == nil {
		t.Fatal("same vision and rating profile accepted")
	}
	b.ContentRating = ""
	if _, err := PlanWithBindings(p.Version, b); err == nil {
		t.Fatal("missing rating profile accepted")
	}
}

func TestIndependentRatingRefreshPlan(t *testing.T) {
	b := SemanticBindings{ContentRating: "rating-v1", Semantic: "sem-v1", Enriched: "enriched-v1"}
	p, err := PlanWithBindings(P2IndependentRatingRefreshVersion, b)
	if err != nil {
		t.Fatal(err)
	}
	if IsUploadPlan(p.Version) || StoresPermanently(p.Version) || !VerifiesStored(p.Version) || !MeasuresAttributes(p.Version) || !BuildsSnapshot(p.Version) || HasRegionBranches(p.Version) {
		t.Fatal("refresh admission predicates")
	}
	r, ok := p.StepByName(P2ContentRatingStep)
	if !ok || r.Optional || r.ProfileID != b.ContentRating {
		t.Fatalf("rating must be required on explicit refresh: %+v", r)
	}
	s, _ := p.StepByName(P2SnapshotStep)
	if !slices.Equal(s.DependsOn, []string{P2ContentRatingStep}) {
		t.Fatalf("refresh snapshot dependency %+v", s)
	}
	for _, name := range []string{P2VisionStep, P2EmbedImageStep, P2RegionDetectStep, P2CompareSelectStep, P1IngestionStep} {
		if _, ok := p.StepByName(name); ok {
			t.Fatalf("refresh repeats %s", name)
		}
	}
	if BindingsOf(p) != b || len(p.Steps) != 6 {
		t.Fatalf("refresh bindings or steps: %+v", p)
	}
}
