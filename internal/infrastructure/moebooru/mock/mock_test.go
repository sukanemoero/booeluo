package mock_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"slices"
	"testing"

	"github.com/sukanemoero/booeluo/internal/core/booru"
	"github.com/sukanemoero/booeluo/internal/infrastructure/moebooru/clienttest"
	"github.com/sukanemoero/booeluo/internal/infrastructure/moebooru/mock"
)

func TestContract(t *testing.T) {
	clienttest.Run(t, clienttest.Harness{Client: mock.New(mock.Options{MaxUploadBytes: 1 << 20}), MaxUploadBytes: 1 << 20, FindAttempts: 1})
}

var ctx = context.Background()

func TestDeterministic(t *testing.T) {
	data := clienttest.PNG(t, 4, 4)
	run := func() booru.Post {
		m := mock.New(mock.Options{StartID: 7})
		res, err := m.Upload(ctx, clienttest.Request(data, "a.png", "b", "a"))
		if err != nil || res.PostID != 7 {
			t.Fatalf("%+v %v", res, err)
		}
		p, _ := m.GetPosts(ctx, []int64{7})
		return p[0]
	}
	a, b := run(), run()
	if !slices.Equal(a.Tags, []string{"a", "b"}) || a.CreatedAt != mock.Epoch.Add(7e9) {
		t.Fatalf("post = %+v", a)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("not deterministic: %+v vs %+v", a, b)
	}
}

func TestDelayedVisibility(t *testing.T) {
	m := mock.New(mock.Options{VisibilityDelay: 2})
	data := clienttest.PNG(t, 4, 4)
	res, err := m.Upload(ctx, clienttest.Request(data, "a.png"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if p, err := m.FindByMD5(ctx, clienttest.MD5(data)); err != nil || len(p) != 0 {
			t.Fatalf("lookup %d: %+v %v", i, p, err)
		}
	}
	if p, err := m.FindByMD5(ctx, clienttest.MD5(data)); err != nil || len(p) != 1 || p[0].ID != res.PostID {
		t.Fatalf("third lookup: %+v %v", p, err)
	}
	// GetPosts is not delayed.
	if p, _ := m.GetPosts(ctx, []int64{res.PostID}); len(p) != 1 {
		t.Fatal("GetPosts delayed")
	}
}

func TestUncertainCreates(t *testing.T) {
	m := mock.New(mock.Options{})
	data := clienttest.PNG(t, 4, 4)
	m.FailNext(mock.OpUpload, mock.FaultUncertain)
	if _, err := m.Upload(ctx, clienttest.Request(data, "a.png", "t1")); !errors.Is(err, booru.ErrUncertain) {
		t.Fatalf("err = %v", err)
	}
	p, err := m.FindByMD5(ctx, clienttest.MD5(data))
	if err != nil || len(p) != 1 {
		t.Fatalf("post not created: %+v %v", p, err)
	}
	// A retry without tags is answered as duplicate and merges nothing.
	res, err := m.Upload(ctx, clienttest.Request(data, "a.png"))
	if err != nil || !res.Duplicate || res.PostID != p[0].ID || len(m.TagMerges()) != 0 {
		t.Fatalf("retry = %+v %v merges %v", res, err, m.TagMerges())
	}
	// FaultUncertainNoEffect creates nothing.
	other := clienttest.PNG(t, 4, 4)
	m.FailNext(mock.OpUpload, mock.FaultUncertainNoEffect)
	if _, err := m.Upload(ctx, clienttest.Request(other, "b.png")); !errors.Is(err, booru.ErrUncertain) {
		t.Fatal(err)
	}
	if p, _ := m.FindByMD5(ctx, clienttest.MD5(other)); len(p) != 0 {
		t.Fatal("no-effect fault created a post")
	}
}

func TestFaultsHaveNoEffect(t *testing.T) {
	for f, want := range map[mock.Fault]error{
		mock.FaultThrottled: booru.ErrThrottled, mock.FaultUnauthorized: booru.ErrUnauthorized,
		mock.FaultUnavailable: booru.ErrUnavailable, mock.FaultInvalidInput: booru.ErrInvalidInput,
		mock.FaultUnsupported: booru.ErrUnsupported,
	} {
		m := mock.New(mock.Options{})
		data := clienttest.PNG(t, 4, 4)
		m.FailNext(mock.OpUpload, f)
		if _, err := m.Upload(ctx, clienttest.Request(data, "a.png")); !errors.Is(err, want) || mock.ErrClass(err) != want {
			t.Errorf("fault %d: %v", f, err)
		}
		if p, _ := m.FindByMD5(ctx, clienttest.MD5(data)); len(p) != 0 {
			t.Errorf("fault %d created a post", f)
		}
		for _, op := range []mock.Op{mock.OpProbe, mock.OpFindByMD5, mock.OpGetPosts, mock.OpOpenOriginal} {
			m.FailNext(op, f)
		}
		if err := m.Probe(ctx); !errors.Is(err, want) {
			t.Errorf("probe %d: %v", f, err)
		}
		if _, err := m.FindByMD5(ctx, clienttest.MD5(data)); !errors.Is(err, want) {
			t.Errorf("find %d: %v", f, err)
		}
		if _, err := m.GetPosts(ctx, []int64{1}); !errors.Is(err, want) {
			t.Errorf("get %d: %v", f, err)
		}
		if _, err := m.OpenOriginal(ctx, booru.Post{FileURL: "/x"}); !errors.Is(err, want) {
			t.Errorf("open %d: %v", f, err)
		}
		// One fault per call: the next call succeeds.
		if err := m.Probe(ctx); err != nil {
			t.Errorf("after fault %d: %v", f, err)
		}
	}
}

func TestUnauthorized(t *testing.T) {
	m := mock.New(mock.Options{})
	m.SetAuthorized(false)
	data := clienttest.PNG(t, 4, 4)
	if err := m.Probe(ctx); !errors.Is(err, booru.ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, err := m.Upload(ctx, clienttest.Request(data, "a.png")); !errors.Is(err, booru.ErrUnauthorized) {
		t.Fatal(err)
	}
	m.SetAuthorized(true)
	if p, _ := m.FindByMD5(ctx, clienttest.MD5(data)); len(p) != 0 {
		t.Fatal("unauthorized upload created a post")
	}
}

// Transform emulates JPEG metadata stripping: stored MD5 differs from the
// submitted bytes, FindByMD5 of the submitted MD5 is empty, and duplicate
// detection uses the stored content.
func TestStoredTransform(t *testing.T) {
	marker := []byte("COMMENT-SEGMENT")
	m := mock.New(mock.Options{Transform: func(b []byte) []byte { return bytes.ReplaceAll(b, marker, nil) }})
	data := append(clienttest.PNG(t, 4, 4), marker...)
	res, err := m.Upload(ctx, clienttest.Request(data, "a.jpg", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := m.FindByMD5(ctx, clienttest.MD5(data)); len(p) != 0 {
		t.Fatal("found by submitted md5")
	}
	stored, _ := m.Stored(res.PostID)
	p, _ := m.FindByMD5(ctx, clienttest.MD5(stored))
	if len(p) != 1 || p[0].MD5 == clienttest.MD5(data) || p[0].FileSize != int64(len(stored)) {
		t.Fatalf("post = %+v", p)
	}
	rc, err := m.OpenOriginal(ctx, p[0])
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	if clienttest.MD5(b) != p[0].MD5 {
		t.Fatal("served bytes do not match reported md5")
	}
	// Re-upload of the same submitted bytes is a duplicate, tags merged.
	res2, err := m.Upload(ctx, clienttest.Request(data, "a.jpg", "y"))
	if err != nil || !res2.Duplicate || res2.PostID != res.PostID {
		t.Fatalf("dup = %+v %v", res2, err)
	}
	if tm := m.TagMerges(); len(tm) != 1 || tm[0].PostID != res.PostID || !slices.Equal(tm[0].Tags, []string{"y"}) {
		t.Fatalf("merges = %+v", tm)
	}
}

func TestDeletedPost(t *testing.T) {
	m := mock.New(mock.Options{})
	data := clienttest.PNG(t, 4, 4)
	res, _ := m.Upload(ctx, clienttest.Request(data, "a.png"))
	before, _ := m.GetPosts(ctx, []int64{res.PostID})
	if !m.Delete(res.PostID) {
		t.Fatal("delete")
	}
	p, _ := m.GetPosts(ctx, []int64{res.PostID})
	if len(p) != 1 || p[0].Status != booru.PostDeleted || p[0].FileURL != "" || p[0].Change <= before[0].Change {
		t.Fatalf("deleted = %+v", p)
	}
	if f, _ := m.FindByMD5(ctx, clienttest.MD5(data)); len(f) != 1 {
		t.Fatal("deleted post not found by md5")
	}
	if _, err := m.OpenOriginal(ctx, p[0]); !errors.Is(err, booru.ErrNotFound) {
		t.Fatal(err)
	}
	// Duplicate of a deleted post merges tags into it (upstream behavior).
	res2, err := m.Upload(ctx, clienttest.Request(data, "a.png", "z"))
	if err != nil || !res2.Duplicate || res2.PostID != res.PostID {
		t.Fatalf("%+v %v", res2, err)
	}
	if !m.SetTags(res.PostID, []string{"q1"}) || m.SetTags(999, nil) || m.Delete(999) {
		t.Fatal("SetTags/Delete")
	}
	if n := len(m.Calls()); n == 0 {
		t.Fatal("no calls recorded")
	}
}

func TestSizeMismatch(t *testing.T) {
	m := mock.New(mock.Options{})
	data := clienttest.PNG(t, 4, 4)
	req := clienttest.Request(data, "a.png")
	req.Size++
	if _, err := m.Upload(ctx, req); !errors.Is(err, booru.ErrInvalidInput) {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := m.Upload(canceled, clienttest.Request(data, "a.png")); !errors.Is(err, booru.ErrUnavailable) || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
