package metadata

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/booru"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
)

func TestSuperseded(t *testing.T) {
	t0 := time.Unix(1700000000, 0).UTC()
	fetched := time.Unix(1800000000, 0).UTC()
	before, after := fetched.Add(-time.Second), fetched.Add(time.Second)
	mk := func(change int64, updated time.Time) Snapshot {
		return Snapshot{Change: change, UpstreamUpdatedAt: updated, FetchedAt: fetched}
	}
	cur := Snapshot{Change: 5, UpstreamUpdatedAt: t0}
	for _, tc := range []struct {
		name      string
		obs, cur  Snapshot
		committed time.Time
		want      bool
	}{
		{"change lower, time equal", mk(4, t0), cur, before, true},
		{"time lower, change equal", mk(5, t0.Add(-time.Minute)), cur, before, true},
		{"both lower", mk(4, t0.Add(-time.Minute)), cur, before, true},
		{"change lower, time unknown", mk(4, time.Time{}), cur, before, true},
		{"change higher", mk(6, t0), cur, after, false},
		{"time higher", mk(5, t0.Add(time.Minute)), cur, after, false},
		{"contradictory", mk(6, t0.Add(-time.Minute)), cur, after, false},
		{"contradictory reversed", mk(4, t0.Add(time.Minute)), cur, after, false},
		{"equal, committed after fetch", mk(5, t0), cur, after, true},
		{"equal, committed before fetch", mk(5, t0), cur, before, false},
		{"unknown, committed after fetch", mk(0, time.Time{}), Snapshot{}, after, true},
		{"unknown, committed before fetch", mk(0, time.Time{}), Snapshot{}, before, false},
		{"equal, no fetch time", Snapshot{Change: 5, UpstreamUpdatedAt: t0}, cur, after, false},
		{"current change unknown", mk(4, t0), Snapshot{UpstreamUpdatedAt: t0}, before, false},
	} {
		if got := Superseded(tc.obs, tc.cur, tc.committed); got != tc.want {
			t.Errorf("%s: Superseded = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestFetchedAtNotInDigest(t *testing.T) {
	a := Snapshot{Instance: "booru", PostID: 1, MD5: strings.Repeat("ab", 16)}
	b := a
	b.FetchedAt = time.Now()
	if a.Digest() != b.Digest() {
		t.Fatal("FetchedAt changed the digest")
	}
}

func TestValidate(t *testing.T) {
	base := func() Snapshot {
		return Snapshot{Instance: "booru", PostID: 1, Tags: []string{"cat"}, TagTypes: booru.TagTypes{"cat": "general"},
			FileExt: "png", MD5: strings.Repeat("ab", 16), Rating: booru.RatingSafe, Status: booru.PostActive,
			Source: "line one\nline two"}
	}
	if err := base().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*Snapshot){
		"nul tag":       func(s *Snapshot) { s.Tags = []string{"a\x00"} },
		"tab tag":       func(s *Snapshot) { s.Tags = []string{"a\tb"} },
		"c1 tag":        func(s *Snapshot) { s.Tags = []string{"a\u0085b"} },
		"del tag":       func(s *Snapshot) { s.Tags = []string{"a\x7f"} },
		"control type":  func(s *Snapshot) { s.TagTypes = booru.TagTypes{"cat": "gen\neral"} },
		"control typed": func(s *Snapshot) { s.TagTypes = booru.TagTypes{"c\rat": "general"} },
		"control ext":   func(s *Snapshot) { s.FileExt = "p\x1bng" },
		"long ext":      func(s *Snapshot) { s.FileExt = strings.Repeat("e", MaxFileExtBytes+1) },
		"nul source":    func(s *Snapshot) { s.Source = "a\x00" },
	} {
		s := base()
		edit(&s)
		if err := s.Validate(); !errors.Is(err, jobs.ErrInvalidArgument) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestEncodeTagTypesBound(t *testing.T) {
	tt := booru.TagTypes{}
	// Compact JSON: {"k":"v",...}; build exactly MaxTagTypesBytes.
	key := strings.Repeat("k", MaxTagTypesBytes-len(`{"":"v"}`))
	tt[key] = "v"
	out, err := EncodeTagTypes(tt)
	if err != nil || len(out) != MaxTagTypesBytes {
		t.Fatalf("at the bound: %d %v", len(out), err)
	}
	tt = booru.TagTypes{key + "k": "v"}
	if _, err := EncodeTagTypes(tt); !errors.Is(err, jobs.ErrInvalidArgument) {
		t.Fatalf("above the bound: %v", err)
	}
	if out, _ := EncodeTagTypes(booru.TagTypes{"<a>&": "x"}); out != `{"<a>&":"x"}` {
		t.Fatalf("html escaped: %s", out)
	}
}
