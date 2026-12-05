package jobs

import (
	"errors"
	"testing"
)

func TestUploadRequestHash(t *testing.T) {
	sum := [32]byte{1, 2, 3}
	plan := P0EmbeddingPlan()
	base, err := plan.UploadHash(sum, 10, "png")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := UploadRequest{SHA256: sum, Size: 10, Format: "png", PlanVersion: P0PlanVersion,
		ProfileBindings: map[string]string{P0EmbeddingStep: P0EmbeddingProfileID}, Options: map[string]string{}}.Hash()
	if again != base {
		t.Fatal("hash is not deterministic (nil and empty options must be equivalent)")
	}
	other := sum
	other[0] = 9
	variants := []UploadRequest{
		{SHA256: other, Size: 10, Format: "png", PlanVersion: P0PlanVersion, ProfileBindings: ProfileBindings(plan.Steps)},
		{SHA256: sum, Size: 11, Format: "png", PlanVersion: P0PlanVersion, ProfileBindings: ProfileBindings(plan.Steps)},
		{SHA256: sum, Size: 10, Format: "ppm", PlanVersion: P0PlanVersion, ProfileBindings: ProfileBindings(plan.Steps)},
		{SHA256: sum, Size: 10, Format: "png", PlanVersion: "p0-embedding-v2", ProfileBindings: ProfileBindings(plan.Steps)},
		{SHA256: sum, Size: 10, Format: "png", PlanVersion: P0PlanVersion, ProfileBindings: map[string]string{"embedding": "other-v1"}},
		{SHA256: sum, Size: 10, Format: "png", PlanVersion: P0PlanVersion, ProfileBindings: ProfileBindings(plan.Steps),
			Options: map[string]string{"force": "true"}},
	}
	for i, v := range variants {
		h, err := v.Hash()
		if err != nil || h == base {
			t.Errorf("variant %d: hash %x err %v must differ from the base", i, h, err)
		}
	}
	// An upload hash never equals the asset-based job request hash.
	jr, _ := JobRequest{AssetID: "a", AssetRevision: 1, PlanVersion: P0PlanVersion}.Hash()
	if jr == base {
		t.Error("upload and job request hashes collide")
	}
	invalid := []UploadRequest{
		{Size: 10, Format: "png", PlanVersion: P0PlanVersion},
		{SHA256: sum, Size: 0, Format: "png", PlanVersion: P0PlanVersion},
		{SHA256: sum, Size: 10, PlanVersion: P0PlanVersion},
		{SHA256: sum, Size: 10, Format: "png", PlanVersion: "Bad Version"},
		{SHA256: sum, Size: 10, Format: "png", PlanVersion: P0PlanVersion, ProfileBindings: map[string]string{"BAD": "x"}},
		{SHA256: sum, Size: 10, Format: "png", PlanVersion: P0PlanVersion, Options: map[string]string{"": "x"}},
	}
	for i, v := range invalid {
		if _, err := v.Hash(); !errors.Is(err, ErrInvalidArgument) {
			t.Errorf("invalid %d: err = %v", i, err)
		}
	}
}

func TestNewStagedJob(t *testing.T) {
	plan := P0EmbeddingPlan()
	h, _ := plan.UploadHash([32]byte{7}, 3, "ppm")
	s := Submission{Principal: "client", Scope: "POST/v1/uploads", IdempotencyKey: "k", AssetID: "a1", AssetRevision: 1}
	nj, err := plan.NewStagedJob(s, h)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := plan.NewJob(s)
	if nj.RequestHash != h || nj.RequestHash == plain.RequestHash || nj.PlanVersion != P0PlanVersion || len(nj.Steps) != 1 {
		t.Fatalf("staged job = %+v", nj)
	}
	if _, err := plan.NewStagedJob(s, [32]byte{}); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("missing hash: %v", err)
	}
	s.AssetID = ""
	if _, err := plan.NewStagedJob(s, h); !errors.Is(err, ErrInvalidArgument) {
		t.Errorf("missing asset: %v", err)
	}
}
