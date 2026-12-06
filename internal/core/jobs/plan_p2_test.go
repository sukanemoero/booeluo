package jobs

import "testing"

func TestP2SemanticPlans(t *testing.T) {
	for _, p := range []Plan{P2SemanticPlan(), P2SemanticV2Plan()} {
		if err := p.Validate(); err != nil {
			t.Fatalf("%s: %v", p.Version, err)
		}
		got, err := PlanByVersion(p.Version)
		if err != nil || got.Version != p.Version {
			t.Fatalf("PlanByVersion(%s) = %v, %v", p.Version, got.Version, err)
		}
		if !IsUploadPlan(p.Version) || !StoresPermanently(p.Version) || !AcquiresMetadata(p.Version) ||
			!MeasuresAttributes(p.Version) || !PlanAcceptsSource(p.Version, SourceStagedUpload) ||
			PlanAcceptsSource(p.Version, SourceStagedMock) {
			t.Fatalf("%s predicates", p.Version)
		}
	}
	v2 := P2SemanticV2Plan()
	vis, _ := v2.StepByName(P2VisionStep)
	emb, _ := v2.StepByName(P2EmbedImageStep)
	if vis.ProfileID != P2VisionProfileID || emb.ProfileID != P2EmbeddingProfileID || !vis.Optional || !emb.Optional ||
		vis.DependsOn[0] != P2AttributesStep || emb.DependsOn[0] != P2AttributesStep {
		t.Fatalf("v2 bindings: %+v %+v", vis, emb)
	}
	sum := [32]byte{1}
	h1, err1 := P2SemanticPlan().UploadHash(sum, 10, "png")
	h2, err2 := v2.UploadHash(sum, 10, "png")
	if err1 != nil || err2 != nil || h1 == h2 {
		t.Fatal("profile bindings must change the plan identity")
	}
	for _, v := range UploadPlanVersions() {
		if !IsUploadPlan(v) {
			t.Fatalf("%s listed but not an upload plan", v)
		}
	}
}
