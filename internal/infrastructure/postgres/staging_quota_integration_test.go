package postgres

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/metadata"
	"github.com/sukanemoero/booeluo/internal/core/storage"
)

// failUpload ends the ingestion step of a storage job as failed after set
// ran with its lease and opened operation (set nil: never opened).
func (f *storageFixture) failUpload(t *testing.T, key string, set func(l jobs.Lease, op storage.Operation)) jobs.Job {
	t.Helper()
	ctx := testCtx(t)
	j, st, in := f.upload(t, key, "discard-bytes-"+key)
	l := f.lease(t, st)
	if set != nil {
		op, _, err := f.store.Open(ctx, l, in)
		if err != nil {
			t.Fatal(err)
		}
		set(l, op)
	}
	if _, err := f.steps.Fail(ctx, l, jobs.Failure{Category: jobs.CategoryPermanent, Code: "x"}, 0); err != nil {
		t.Fatal(err)
	}
	return j
}

// A canceled or failed upload that never sent anything is discarded after
// the retention: the revision is invalidated, the asset deleted, the job
// told, the file left to the orphan sweep, and a retry refused.
func TestIntegrationStorageDiscardNeverSent(t *testing.T) {
	f := newStorageFixture(t)
	ctx := testCtx(t)
	withdrawn := func(l jobs.Lease, op storage.Operation) {
		if _, err := f.store.MarkSending(ctx, l, op.ID, 3); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Observe(ctx, l, op.ID, storage.Observation{State: storage.OpPending, Code: "booru_unavailable"}); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name   string
		make   func(key string) jobs.Job
		record bool
	}{
		{"canceled before ingestion", func(key string) jobs.Job {
			j, _, _ := f.upload(t, key, "discard-bytes-"+key)
			if _, err := f.jobs.RequestCancel(ctx, j.ID); err != nil {
				t.Fatal(err)
			}
			return j
		}, false},
		{"failed before open", func(key string) jobs.Job { return f.failUpload(t, key, nil) }, false},
		{"failed with a pending record", func(key string) jobs.Job {
			return f.failUpload(t, key, func(jobs.Lease, storage.Operation) {})
		}, true},
		{"failed after a withdrawn send", func(key string) jobs.Job { return f.failUpload(t, key, withdrawn) }, true},
		{"rejected before any send", func(key string) jobs.Job {
			return f.failUpload(t, key, func(l jobs.Lease, op storage.Operation) {
				if _, err := f.store.Observe(ctx, l, op.ID, storage.Observation{State: storage.OpFailed, Code: "booru_invalid"}); err != nil {
					t.Fatal(err)
				}
			})
		}, true},
	}
	for i, c := range cases {
		key := fmt.Sprintf("discard-%d", i)
		j := c.make(key)
		ref := "up/" + key + ".png"
		got, _ := f.jobs.Get(ctx, j.ID)
		if got.State != jobs.StateFailed && got.State != jobs.StateCanceled {
			t.Fatalf("%s: job state %s", c.name, got.State)
		}
		usageBefore, err := f.jobs.StagedUsage(ctx, "client")
		if err != nil {
			t.Fatal(err)
		}
		// Within retention: kept.
		if l, _ := f.staging.ListReleasable(ctx, time.Hour, false, nil, 100); releasable(l, j.AssetID) {
			t.Fatalf("%s: listed within retention", c.name)
		}
		if ok, err := f.staging.ReleaseStaged(ctx, j.AssetID, 1, time.Hour, false); err != nil || ok {
			t.Fatalf("%s: released within retention: %v %v", c.name, ok, err)
		}
		f.ageAll(t, j.AssetID)
		if l, _ := f.staging.ListReleasable(ctx, time.Hour, false, nil, 100); !releasable(l, j.AssetID) {
			t.Fatalf("%s: not listed after retention", c.name)
		}
		before, _ := f.assets.Get(ctx, j.AssetID)
		if ok, err := f.staging.ReleaseStaged(ctx, j.AssetID, 1, time.Hour, false); err != nil || !ok {
			t.Fatalf("%s: discard = %v %v", c.name, ok, err)
		}
		if ok, err := f.staging.ReleaseStaged(ctx, j.AssetID, 1, time.Hour, false); err != nil || ok {
			t.Fatalf("%s: second discard = %v %v", c.name, ok, err)
		}
		after, _ := f.assets.Get(ctx, j.AssetID)
		if after.Lifecycle != jobs.AssetDeleted || after.RevisionLifecycle != jobs.RevisionInvalidated ||
			after.Generation != before.Generation+1 {
			t.Fatalf("%s: discarded asset = %+v", c.name, after)
		}
		if n := f.eventCount(t, j.ID, storage.EventDiscarded); n != 1 {
			t.Fatalf("%s: discarded events = %d", c.name, n)
		}
		m, err := f.staging.LookupStaged(ctx, []string{ref})
		if r, ok := m[ref]; err != nil || !ok || r.Active || r.Referenced {
			t.Fatalf("%s: lookup = %+v %v", c.name, m, err)
		}
		if d, err := f.store.StagingDiscarded(ctx, j.AssetID, 1); err != nil || !d {
			t.Fatalf("%s: StagingDiscarded = %v %v", c.name, d, err)
		}
		rec, err := f.store.ForRevision(ctx, j.AssetID, 1)
		if c.record != (err == nil) || c.record && (!rec.StagingDiscarded || rec.StagingReleased) {
			t.Fatalf("%s: record = %+v %v", c.name, rec, err)
		}
		usage, err := f.jobs.StagedUsage(ctx, "client")
		if err != nil || usage.Files != usageBefore.Files-1 || usage.Bytes != usageBefore.Bytes-int64(len("discard-bytes-"+key)) {
			t.Fatalf("%s: usage %+v -> %+v %v", c.name, usageBefore, usage, err)
		}
		// A retry (or reconcile) of the discarded input is refused.
		_, err = f.jobs.Retry(ctx, j.ID)
		if got.State == jobs.StateFailed {
			wantErr(t, err, jobs.ErrInputInvalidated)
		} else if err == nil {
			t.Fatalf("%s: retry of a canceled, discarded upload succeeded", c.name)
		}
		if _, err := f.jobs.ReconcileStorage(ctx, j.ID, "admin"); err == nil {
			t.Fatalf("%s: reconcile of a discarded upload succeeded", c.name)
		}
	}
}

// Nothing that may have reached the Booru, and nothing a live job may
// still use, is discarded; the orphan sweep keeps such files.
func TestIntegrationStorageDiscardKeepsSent(t *testing.T) {
	f := newStorageFixture(t)
	ctx := testCtx(t)
	send := func(l jobs.Lease, op storage.Operation) {
		if _, err := f.store.MarkSending(ctx, l, op.ID, 3); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]func(key string) jobs.Job{
		"uploading": func(key string) jobs.Job { return f.failUpload(t, key, send) },
		"uncertain": func(key string) jobs.Job {
			return f.failUpload(t, key, func(l jobs.Lease, op storage.Operation) {
				send(l, op)
				if _, err := f.store.Observe(ctx, l, op.ID, storage.Observation{State: storage.OpUncertain, Code: "c"}); err != nil {
					t.Fatal(err)
				}
			})
		},
		"failed after a send": func(key string) jobs.Job {
			return f.failUpload(t, key, func(l jobs.Lease, op storage.Operation) {
				send(l, op)
				if _, err := f.store.Observe(ctx, l, op.ID, storage.Observation{State: storage.OpFailed, Code: "booru_invalid"}); err != nil {
					t.Fatal(err)
				}
			})
		},
		"verification_pending": func(key string) jobs.Job {
			return f.failUpload(t, key, func(l jobs.Lease, op storage.Operation) {
				if _, err := f.store.Observe(ctx, l, op.ID, storage.Observation{State: storage.OpUploaded, PostID: 77,
					Provenance: storage.ProvenanceCreated}); err != nil {
					t.Fatal(err)
				}
			})
		},
		"unresolved": func(key string) jobs.Job {
			return f.failUpload(t, key, func(l jobs.Lease, op storage.Operation) {
				if err := f.store.Unresolved(ctx, l, op.ID, "upload_unresolved", "contradictory", nil); err != nil {
					t.Fatal(err)
				}
			})
		},
		"job still running": func(key string) jobs.Job {
			j, st, _ := f.upload(t, key, "discard-bytes-"+key)
			f.lease(t, st)
			return j
		},
		"job pending": func(key string) jobs.Job {
			j, _, _ := f.upload(t, key, "discard-bytes-"+key)
			return j
		},
	}
	i := 0
	for name, mk := range cases {
		i++
		key := fmt.Sprintf("keep-%d", i)
		j := mk(key)
		f.ageAll(t, j.AssetID)
		if l, _ := f.staging.ListReleasable(ctx, time.Hour, true, nil, 100); releasable(l, j.AssetID) {
			t.Errorf("%s: listed", name)
		}
		if ok, err := f.staging.ReleaseStaged(ctx, j.AssetID, 1, time.Hour, true); err != nil || ok {
			t.Errorf("%s: released = %v %v", name, ok, err)
		}
		a, _ := f.assets.Get(ctx, j.AssetID)
		if a.Lifecycle != jobs.AssetActive || a.RevisionLifecycle != jobs.RevisionActive {
			t.Errorf("%s: asset changed: %+v", name, a)
		}
		ref := "up/" + key + ".png"
		if m, err := f.staging.LookupStaged(ctx, []string{ref}); err != nil || !m[ref].Active {
			t.Errorf("%s: orphan sweep would remove the input: %+v %v", name, m, err)
		}
		if d, _ := f.store.StagingDiscarded(ctx, j.AssetID, 1); d {
			t.Errorf("%s: reported discarded", name)
		}
	}
}

// A retry and a discard of the same failed, never-sent upload serialize on
// the job lock: either the retry wins (the job is live again and the input
// kept) or the discard wins (the retry is refused as input_invalidated).
func TestIntegrationStorageDiscardRacesRetry(t *testing.T) {
	f := newStorageFixture(t)
	ctx := testCtx(t)
	// Sequential: a retried job is no longer discardable.
	j := f.failUpload(t, "race-seq", nil)
	f.ageAll(t, j.AssetID)
	if _, err := f.jobs.Retry(ctx, j.ID); err != nil {
		t.Fatal(err)
	}
	f.ageAll(t, j.AssetID)
	if ok, err := f.staging.ReleaseStaged(ctx, j.AssetID, 1, time.Hour, false); err != nil || ok {
		t.Fatalf("discarded a retried job's input: %v %v", ok, err)
	}
	retried, discarded := 0, 0
	for i := range 12 {
		j := f.failUpload(t, fmt.Sprintf("race-%d", i), nil)
		f.ageAll(t, j.AssetID)
		var wg sync.WaitGroup
		var retryErr, relErr error
		var released bool
		wg.Add(2)
		go func() { defer wg.Done(); _, retryErr = f.jobs.Retry(ctx, j.ID) }()
		go func() {
			defer wg.Done()
			released, relErr = f.staging.ReleaseStaged(ctx, j.AssetID, 1, time.Hour, false)
		}()
		wg.Wait()
		if relErr != nil {
			t.Fatalf("release: %v", relErr)
		}
		a, _ := f.assets.Get(ctx, j.AssetID)
		switch {
		case released && errors.Is(retryErr, jobs.ErrInputInvalidated) && a.Lifecycle == jobs.AssetDeleted:
			discarded++
		case !released && retryErr == nil && a.Lifecycle == jobs.AssetActive:
			retried++
		default:
			t.Fatalf("race %d: released=%v retry=%v asset=%+v", i, released, retryErr, a)
		}
	}
	t.Logf("retry won %d, discard won %d", retried, discarded)
}

// The per-principal staging quota is enforced in the accepting transaction
// (concurrent uploads of one principal included); replays and other
// principals are not affected, and released inputs stop counting.
func TestIntegrationCreateStagedPrincipalQuota(t *testing.T) {
	f := newFixture(t)
	ctx := testCtx(t)
	q := jobs.StagingQuota{MaxBytes: 10, MaxFiles: 2}
	builder := func(principal, key string) func(string, int) (jobs.NewJob, error) {
		return func(assetID string, rev int) (jobs.NewJob, error) {
			return jobs.P0EmbeddingPlan().NewStagedJob(jobs.Submission{Principal: principal, Scope: "POST/v1/uploads",
				IdempotencyKey: key, AssetID: assetID, AssetRevision: rev}, [32]byte{byte(len(key))})
		}
	}
	a, created, err := f.jobs.CreateStagedWithin(ctx, stagedContent("q/a.png", "aaaa"), q, builder("client", "a"))
	if err != nil || !created {
		t.Fatalf("first = %v %v", created, err)
	}
	if _, created, err := f.jobs.CreateStagedWithin(ctx, stagedContent("q/b.png", "bbbb"), q, builder("client", "b")); err != nil || !created {
		t.Fatalf("second = %v %v", created, err)
	}
	if u, err := f.jobs.StagedUsage(ctx, "client"); err != nil || u != (jobs.StagingUsage{Bytes: 8, Files: 2}) {
		t.Fatalf("usage = %+v %v", u, err)
	}
	// Files bound.
	_, _, err = f.jobs.CreateStagedWithin(ctx, stagedContent("q/c.png", "c"), q, builder("client", "c"))
	wantErr(t, err, jobs.ErrStagingPrincipalQuotaExceeded)
	if n := f.count(t, "SELECT count(*) FROM assets WHERE source_key = 'q/c.png'"); n != 0 {
		t.Fatal("refused input registered")
	}
	// A replay is never refused.
	if j, created, err := f.jobs.CreateStagedWithin(ctx, stagedContent("q/a2.png", "aaaa"), q, builder("client", "a")); err != nil || created || j.ID != a.ID {
		t.Fatalf("replay = %v %v", created, err)
	}
	// Another principal and an unlimited quota are not affected.
	if _, created, err := f.jobs.CreateStagedWithin(ctx, stagedContent("q/o.png", "oooo"), q, builder("other", "o")); err != nil || !created {
		t.Fatalf("other principal = %v %v", created, err)
	}
	if _, created, err := f.jobs.CreateStagedWithin(ctx, stagedContent("q/u.png", "u"), jobs.StagingQuota{}, builder("client", "u")); err != nil || !created {
		t.Fatalf("unlimited = %v %v", created, err)
	}
	// Bytes bound.
	_, _, err = f.jobs.CreateStagedWithin(ctx, stagedContent("q/big.png", "bigbigbig"), jobs.StagingQuota{MaxBytes: 12}, builder("other", "big"))
	wantErr(t, err, jobs.ErrStagingPrincipalQuotaExceeded)
	// A released (invalidated) input stops counting.
	if _, err := f.pool.Exec(ctx, `UPDATE assets SET lifecycle = 'deleted' WHERE id = $1`, a.AssetID); err != nil {
		t.Fatal(err)
	}
	if u, _ := f.jobs.StagedUsage(ctx, "client"); u != (jobs.StagingUsage{Bytes: 5, Files: 2}) {
		t.Fatalf("usage after release = %+v", u)
	}

	// Concurrent uploads of one principal: exactly MaxFiles are accepted.
	var wg sync.WaitGroup
	var mu sync.Mutex
	ok, refused := 0, 0
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, created, err := f.jobs.CreateStagedWithin(ctx, stagedContent(fmt.Sprintf("q/r%d.png", i), "r"),
				jobs.StagingQuota{MaxFiles: 3}, builder("racer", fmt.Sprintf("r%d", i)))
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil && created:
				ok++
			case errors.Is(err, jobs.ErrStagingPrincipalQuotaExceeded):
				refused++
			default:
				t.Errorf("concurrent create: %v %v", created, err)
			}
		}()
	}
	wg.Wait()
	if ok != 3 || refused != 5 {
		t.Fatalf("concurrent: %d accepted, %d refused", ok, refused)
	}
}

// The refresh cooldown applies to new refresh jobs only: a key replay and
// an in-progress refresh are still returned, and 0 disables it.
func TestIntegrationMetadataRefreshCooldown(t *testing.T) {
	f := newMetadataFixture(t)
	ctx := testCtx(t)
	j, ms := f.storeV2(t, "cd", "cd-bytes", 60)
	if _, err := f.meta.Apply(ctx, f.metaLease(t, ms), snap(60, "cat")); err != nil {
		t.Fatal(err)
	}
	// The v2 job's metadata attempt just happened.
	_, _, err := f.jobs.CreateMetadataRefreshAfter(ctx, "client", false, j.AssetID, 1, "c1", "", time.Hour)
	var tooSoon *metadata.RefreshTooSoonError
	if !errors.As(err, &tooSoon) || !errors.Is(err, metadata.ErrRefreshTooSoon) ||
		tooSoon.RetryAfter <= 59*time.Minute || tooSoon.RetryAfter > time.Hour {
		t.Fatalf("cooldown = %v", err)
	}
	if n := f.count(t, "SELECT count(*) FROM jobs WHERE plan_version = $1", jobs.P1MetadataRefreshPlanVersion); n != 0 {
		t.Fatal("refused refresh created a job")
	}
	// Disabled (admins): created.
	r1, created, err := f.jobs.CreateMetadataRefreshAfter(ctx, "client", false, j.AssetID, 1, "c1", "", 0)
	if err != nil || !created {
		t.Fatalf("no cooldown = %v %v", created, err)
	}
	// Replay and in-progress are returned despite the cooldown.
	if got, created, err := f.jobs.CreateMetadataRefreshAfter(ctx, "client", false, j.AssetID, 1, "c1", "", time.Hour); err != nil || created || got.ID != r1.ID {
		t.Fatalf("replay = %v %v", created, err)
	}
	if got, created, err := f.jobs.CreateMetadataRefreshAfter(ctx, "client", false, j.AssetID, 1, "c2", "", time.Hour); err != nil || created || got.ID != r1.ID {
		t.Fatalf("in progress = %v %v", created, err)
	}
	// After the refresh ended (canceled, no attempt), its creation still
	// counts; once old enough, a new refresh is accepted.
	if _, err := f.jobs.RequestCancel(ctx, r1.ID); err != nil {
		t.Fatal(err)
	}
	_, _, err = f.jobs.CreateMetadataRefreshAfter(ctx, "client", false, j.AssetID, 1, "c3", "", time.Hour)
	wantErr(t, err, metadata.ErrRefreshTooSoon)
	for _, q := range []string{
		`UPDATE jobs SET created_at = now() - interval '2 hours' WHERE asset_id = $1`,
		`UPDATE asset_metadata SET last_attempt_at = now() - interval '2 hours' WHERE asset_id = $1`,
	} {
		if _, err := f.pool.Exec(ctx, q, j.AssetID); err != nil {
			t.Fatal(err)
		}
	}
	if _, created, err := f.jobs.CreateMetadataRefreshAfter(ctx, "client", false, j.AssetID, 1, "c3", "", time.Hour); err != nil || !created {
		t.Fatalf("after cooldown = %v %v", created, err)
	}
	_, _, err = f.jobs.CreateMetadataRefreshAfter(ctx, "client", false, j.AssetID, 1, "c4", "", -time.Second)
	wantErr(t, err, jobs.ErrInvalidArgument)
}
