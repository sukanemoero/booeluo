package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/malware"
	"github.com/sukanemoero/booeluo/internal/core/uploadsec"
)

type fakeSecurity struct {
	mu       sync.Mutex
	verdicts map[string]uploadsec.Verdict
	previews map[string]bool
}

func (f *fakeSecurity) Latest(_ context.Context, assetID string, _ int) (uploadsec.Verdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.verdicts[assetID]
	if !ok {
		return uploadsec.Verdict{}, jobs.ErrNotFound
	}
	return v, nil
}

func (f *fakeSecurity) Preview(_ context.Context, id string) (uploadsec.Preview, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.previews[id] {
		return uploadsec.Preview{}, jobs.ErrNotFound
	}
	return uploadsec.Preview{MediaType: "image/jpeg"}, nil
}

func TestJobSecurityDimensions(t *testing.T) {
	h, _ := storageHarness(t, newFakeStorage(), nil)
	sec := &fakeSecurity{verdicts: map[string]uploadsec.Verdict{}, previews: map[string]bool{}}
	h.srv.st.Security = sec
	rec := h.uploadTo(p1Path, clientToken, "sec-a", "image/png", pngBytes(t, 4, 3))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("upload = %d %s", rec.Code, rec.Body)
	}
	var up uploadResponse
	decode(t, rec, &up)
	get := func() jobSnapshot {
		t.Helper()
		r := h.do("GET", "/v1/jobs/"+up.ID, clientToken, "", nil)
		if r.Code != http.StatusOK {
			t.Fatalf("get = %d %s", r.Code, r.Body)
		}
		var s jobSnapshot
		decode(t, r, &s)
		return s
	}
	s := get()
	d := s.Dimensions
	if d == nil || d.Acceptance != "staged" || d.Security == nil || d.Security.State != "pending" || d.Ingestion == nil ||
		*d.Ingestion != "queued" || d.AI != "disabled" || d.Attributes != nil {
		t.Fatalf("dimensions = %+v", d)
	}
	assetID := h.store.jobs[up.ID].AssetID
	sec.verdicts[assetID] = uploadsec.Verdict{ID: "v1", State: uploadsec.StateRejectedMalware, Code: "malware_detected",
		Signature: "Eicar-Test-Signature", DecidedAt: time.Now(),
		Engine: malware.Engine{Name: "ClamAV 1.5.5", SignatureVersion: 28203, SignatureTime: time.Now()}}
	s = get()
	if sv := s.Dimensions.Security; sv.State != "rejected_malware" || sv.Code == nil || *sv.Code != "malware_detected" ||
		sv.SignatureVersion == nil || sv.PreviewAvailable || sv.Message != uploadsec.StateRejectedMalware.Message() {
		t.Fatalf("security = %+v", sv)
	}
	// The scanner signature name is not exposed to clients.
	if r := h.do("GET", "/v1/jobs/"+up.ID, clientToken, "", nil); strings.Contains(r.Body.String(), "Eicar") {
		t.Fatal("signature name leaked into the job view")
	}
	sec.verdicts[assetID] = uploadsec.Verdict{ID: "v2", State: uploadsec.StatePassed, Code: "passed", DecidedAt: time.Now()}
	sec.previews["v2"] = true
	if sv := get().Dimensions.Security; sv.State != "passed" || !sv.PreviewAvailable {
		t.Fatalf("passed = %+v", sv)
	}
}
