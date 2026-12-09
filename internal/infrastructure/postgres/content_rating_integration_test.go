package postgres

import (
	"encoding/json"
	"testing"

	"github.com/sukanemoero/booeluo/internal/core/contentrating"
	"github.com/sukanemoero/booeluo/internal/core/knowledge"
)

// Uses the repository's disposable PostgreSQL integration fixture. No model
// or network provider calls. Verify the real batched post-link SQL projection.
func TestIntegrationContentRatingPostLinks(t *testing.T) {
	f := newMetadataFixture(t)
	ctx := testCtx(t)
	j, _ := f.storeV2(t, "rating", "stored-bytes", 41)
	asset := j.AssetID
	owner := knowledge.Viewer{Principal: "client"}
	other := knowledge.Viewer{Principal: "other"}
	admin := knowledge.Viewer{Principal: "admin", Admin: true}
	views := NewViewStore(f.pool)
	sem := NewSemanticStore(f.pool)
	assert := func(viewer knowledge.Viewer, want *contentrating.Summary) {
		t.Helper()
		links, err := views.Links(ctx, viewer, string(testInstance), []int64{41, 42})
		if err != nil || len(links) != 1 {
			t.Fatalf("links=%+v err=%v", links, err)
		}
		got := links[41].NSFW
		if want == nil && got != nil || want != nil && (got == nil || *want != *got) {
			t.Fatalf("metadata=%+v want=%+v", got, want)
		}
	}
	initial := contentrating.Default()
	assert(owner, &initial)
	assert(other, nil)
	ref, err := sem.StoredRevision(ctx, owner, asset, 1)
	if err != nil {
		t.Fatal(err)
	}
	commit := func(rating string) contentrating.Summary {
		t.Helper()
		s, _ := contentrating.Decode([]byte(`{"rating":"` + rating + `","categories":[]}`))
		raw, err := json.Marshal(map[string]any{"nsfw": s})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sem.CommitSnapshot(ctx, nil, knowledge.SnapshotCommit{Ref: ref, PolicyVersion: "fusion.v2", Content: raw}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	first := commit("explicit")
	assert(owner, &first)
	assert(admin, &first)
	assert(other, nil)
	latest := commit("general")
	assert(owner, &latest)
	if _, err := f.pool.Exec(ctx, `UPDATE asset_storage SET provenance = 'duplicate_existing' WHERE asset_id = $1`, asset); err != nil {
		t.Fatal(err)
	}
	assert(owner, nil)
	assert(admin, &latest)
	if _, err := f.pool.Exec(ctx, `UPDATE asset_storage SET provenance = 'created' WHERE asset_id = $1`, asset); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO asset_integrity (asset_id, asset_revision, booru_instance_id, external_post_id, status, quarantined) VALUES ($1,1,$2,41,'changed',true)`, asset, string(testInstance)); err != nil {
		t.Fatal(err)
	}
	assert(owner, nil)
	assert(admin, nil)
}
