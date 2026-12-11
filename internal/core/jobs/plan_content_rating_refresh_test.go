package jobs

import (
	"slices"
	"testing"
)

func TestContentRatingRefreshPlan(t *testing.T) {
	v := P2ContentRatingRefreshPlanVersion
	if IsUploadPlan(v) || StoresPermanently(v) || AcquiresMetadata(v) || IsSemanticPlan(v) || HasRegionBranches(v) || !MeasuresAttributes(v) || !BuildsSnapshot(v) || !VerifiesStored(v) || !PlanAcceptsSource(v, SourceStagedUpload) || PlanAcceptsSource(v, SourceFixture) {
		t.Fatal("refresh source/role flags must not turn a refresh into an upload")
	}
	if _, err := PlanWithBindings(v, SemanticBindings{}); err == nil {
		t.Fatal("missing vision binding")
	}
	b := SemanticBindings{Vision: "rating-vision-v3", Semantic: "sem-1", Affective: "aff-1", Subject: "sub-1", Enriched: "mix-1", Embedding: "visual-1", RegionEmbedding: "region-1"}
	p, err := PlanWithBindings(v, b)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range p.Steps {
		names = append(names, s.Name)
	}
	want := []string{P2VerifyStoredStep, P2AttributesStep, P2VisionStep, P2SnapshotStep, P2EmbedSemanticStep, P2EmbedAffectiveStep, P2EmbedSubjectStep, P2EmbedEnrichedStep}
	if !slices.Equal(names, want) {
		t.Fatalf("steps %v", names)
	}
	for _, tc := range []struct {
		name, dep, profile string
		optional           bool
	}{
		{P2AttributesStep, P2VerifyStoredStep, "", false},
		{P2VisionStep, P2AttributesStep, b.Vision, false},
		{P2SnapshotStep, P2VisionStep, "", false},
		{P2EmbedSemanticStep, P2SnapshotStep, b.Semantic, true},
		{P2EmbedAffectiveStep, P2SnapshotStep, b.Affective, true},
		{P2EmbedSubjectStep, P2SnapshotStep, b.Subject, true},
		{P2EmbedEnrichedStep, P2SnapshotStep, b.Enriched, true},
	} {
		s, ok := p.StepByName(tc.name)
		if !ok || !slices.Equal(s.DependsOn, []string{tc.dep}) || len(s.OptionalDependsOn) != 0 || s.Optional != tc.optional || s.ProfileID != tc.profile {
			t.Fatalf("bad step %+v", s)
		}
	}
	doc, err := p.Document()
	if err != nil {
		t.Fatal(err)
	}
	round, err := ParseDocument(doc)
	if err != nil {
		t.Fatal(err)
	}
	expected := b
	expected.Embedding, expected.RegionEmbedding = "", ""
	if BindingsOf(round) != expected {
		t.Fatalf("persisted bindings %+v", BindingsOf(round))
	}
	bare, err := PlanWithBindings(v, SemanticBindings{Vision: b.Vision})
	if err != nil || len(bare.Steps) != 4 {
		t.Fatalf("vision-only refresh %+v %v", bare, err)
	}
	b.Enriched = b.Embedding
	if _, err := PlanWithBindings(v, b); err == nil {
		t.Fatal("duplicate representation profile accepted")
	}
}
