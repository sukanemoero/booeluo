package jobs

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"testing"
)

// v2DocumentSHA256 pins the canonical p2-semantic-v2 document: accepted
// v2 jobs keep their plan, so v3 must not change it.
const v2DocumentSHA256 = "8c1c5a28a76d271cef990034bc9defb929ab86696d0a8dd509ceb85a46121a62"

func TestP2SemanticV2Unchanged(t *testing.T) {
	d, err := P2SemanticV2Plan().Document()
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(d); hex.EncodeToString(sum[:]) != v2DocumentSHA256 {
		t.Fatalf("p2-semantic-v2 document changed: %s", d)
	}
}

func TestP2SemanticV3Plan(t *testing.T) {
	v2, v3 := P2SemanticV2Plan(), P2SemanticV3Plan()
	if err := v3.Validate(); err != nil {
		t.Fatal(err)
	}
	if got, err := PlanByVersion(P2SemanticV3PlanVersion); err != nil || got.Version != v3.Version || len(got.Steps) != len(v3.Steps) {
		t.Fatalf("PlanByVersion: %v", err)
	}
	if !IsUploadPlan(v3.Version) || !IsSemanticPlan(v3.Version) || !StoresPermanently(v3.Version) || !AcquiresMetadata(v3.Version) ||
		!MeasuresAttributes(v3.Version) || !VerifiesStored(v3.Version) || !HasRegionBranches(v3.Version) ||
		!PlanAcceptsSource(v3.Version, SourceStagedUpload) || PlanAcceptsSource(v3.Version, SourceStagedMock) {
		t.Fatal("v3 predicates")
	}
	if HasRegionBranches(v2.Version) {
		t.Fatal("v2 has no region branches")
	}
	// v3 = the v2 steps unchanged + two optional bounded fan-outs.
	if len(v3.Steps) != len(v2.Steps)+2 {
		t.Fatalf("steps %d", len(v3.Steps))
	}
	for i, s := range v2.Steps {
		w := v3.Steps[i]
		if s.Name != w.Name || s.ProfileID != w.ProfileID || s.MaxAttempts != w.MaxAttempts || s.Optional != w.Optional ||
			!slices.Equal(s.DependsOn, w.DependsOn) || !slices.Equal(s.OptionalDependsOn, w.OptionalDependsOn) {
			t.Fatalf("v2 step %s differs in v3", s.Name)
		}
	}
	det, _ := v3.StepByName(P2RegionDetectStep)
	cmp, _ := v3.StepByName(P2CompareSelectStep)
	if !det.Optional || det.FanOut == nil || det.FanOut.MaxChildren != 8 || det.FanOut.Kind != BranchRegion || !det.FanOut.ChildrenOptional ||
		det.ProfileID != P2DetectProfileID || det.DependsOn[0] != P2AttributesStep || det.FanOut.Child.Name != P2RegionAnalyzeStep ||
		det.FanOut.Child.ProfileID != "" {
		t.Fatalf("region_detect %+v", det)
	}
	if !cmp.Optional || cmp.FanOut == nil || cmp.FanOut.MaxChildren != 8 || cmp.FanOut.Kind != BranchComparison || !cmp.FanOut.ChildrenOptional ||
		cmp.ProfileID != "" || cmp.DependsOn[0] != P2IndexStep || cmp.FanOut.Child.Name != P2ComparePairStep ||
		cmp.FanOut.Child.ProfileID != P2CompareProfileID {
		t.Fatalf("compare_select %+v", cmp)
	}
	// The whole-image fan-in never waits for regions or comparison.
	snap, _ := v3.StepByName(P2SnapshotStep)
	for _, d := range append(slices.Clone(snap.DependsOn), snap.OptionalDependsOn...) {
		if d == P2RegionDetectStep || d == P2CompareSelectStep {
			t.Fatal("snapshot depends on a region/comparison step")
		}
	}
	sum := [32]byte{1}
	h2, _ := v2.UploadHash(sum, 10, "png")
	h3, _ := v3.UploadHash(sum, 10, "png")
	if h2 == h3 {
		t.Fatal("v3 must have its own plan identity")
	}
}

func TestP2SemanticV3RefreshPlan(t *testing.T) {
	p := P2SemanticV3RefreshPlan()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if got, err := PlanByVersion(p.Version); err != nil || got.Version != p.Version {
		t.Fatal(err)
	}
	if IsUploadPlan(p.Version) || IsSemanticPlan(p.Version) || StoresPermanently(p.Version) || AcquiresMetadata(p.Version) ||
		MeasuresAttributes(p.Version) || !VerifiesStored(p.Version) || !HasRegionBranches(p.Version) ||
		!PlanAcceptsSource(p.Version, SourceStagedUpload) {
		t.Fatal("refresh predicates")
	}
	for _, s := range p.Steps {
		if s.ProfileID == P2VisionProfileID || s.ProfileID == P2EmbeddingProfileID {
			t.Fatalf("refresh repeats a whole-image provider step: %s", s.Name)
		}
	}
	if len(p.Steps) != 3 || p.Steps[0].Name != P2VerifyStoredStep {
		t.Fatalf("%+v", p.Steps)
	}
}
