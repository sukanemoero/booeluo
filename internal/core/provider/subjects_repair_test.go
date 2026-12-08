package provider

import (
	"reflect"
	"slices"
	"testing"
)

func subjectRepairFixture() SubjectAnalysis {
	s1 := LocalSubject{ID: "s1", Kind: "character", Box: []int{0, 0, 400, 800}}
	s2 := LocalSubject{ID: "s2", Kind: "character", Box: []int{500, 0, 1000, 800}}
	for _, d := range SubjectDimensions {
		s1.Facets = append(s1.Facets, FeatureFacet{Dimension: d, State: "unknown", Tags: []string{}})
		s2.Facets = append(s2.Facets, FeatureFacet{Dimension: d, State: "unknown", Tags: []string{}})
	}
	s1.Facets[0].State, s1.Facets[0].Tags = "present", []string{"black_hair"}
	s1.Facets[1].State, s1.Facets[1].Tags = "present", []string{"red_dress"}
	s2.Facets[0].State, s2.Facets[0].Tags = "present", []string{"white_hair"}
	return SubjectAnalysis{Coverage: "visible", Subjects: []LocalSubject{s1, s2}, Relations: []SubjectRelation{{From: "s1", To: "s2", Kind: "near"}}}
}

func TestRepairSubjectValidOutputUnchanged(t *testing.T) {
	in := subjectRepairFixture()
	want, err := NormalizeSubjectAnalysis(in)
	if err != nil {
		t.Fatal(err)
	}
	got, repair, err := RepairSubjectAnalysis(in)
	if err != nil || repair.Changed() || !reflect.DeepEqual(got, want) {
		t.Fatalf("valid output changed: repair=%+v err=%v", repair, err)
	}
}

func TestRepairSubjectInvalidFacetQuarantinesOnlyDimension(t *testing.T) {
	for name, mutate := range map[string]func(*FeatureFacet){
		"invalid state":        func(f *FeatureFacet) { f.State = "maybe" },
		"absent with tags":     func(f *FeatureFacet) { f.State = "absent" },
		"present without tags": func(f *FeatureFacet) { f.Tags = []string{} },
		"missing tags":         func(f *FeatureFacet) { f.Tags = nil },
		"excess tags":          func(f *FeatureFacet) { f.Tags = []string{"a", "b", "c", "d", "e"} },
		"metatag":              func(f *FeatureFacet) { f.Tags = []string{"rating:explicit"} },
		"invalid dimension":    func(f *FeatureFacet) { f.Dimension = "invented" },
	} {
		t.Run(name, func(t *testing.T) {
			in := subjectRepairFixture()
			mutate(&in.Subjects[0].Facets[1])
			before := in.Subjects[0].Facets[1]
			if _, err := NormalizeSubjectAnalysis(in); err == nil {
				t.Fatal("strict validator accepted invalid facet")
			}
			got, repair, err := RepairSubjectAnalysis(in)
			if err != nil || repair.InvalidFacets != 1 || !repair.CoverageDowngraded || got.Coverage != "partial" {
				t.Fatalf("repair=%+v err=%v coverage=%s", repair, err, got.Coverage)
			}
			f := got.Subjects[0].Facets[1]
			if f.Dimension != "clothing" || f.State != "unknown" || f.Tags == nil || len(f.Tags) != 0 {
				t.Fatalf("invalid facet survived: %+v", f)
			}
			if !slices.Equal(got.Subjects[0].Facets[0].Tags, []string{"black_hair"}) ||
				!slices.Equal(got.Subjects[1].Facets[0].Tags, []string{"white_hair"}) ||
				!reflect.DeepEqual(got.Relations, in.Relations) || !slices.Equal(got.Subjects[0].Box, in.Subjects[0].Box) {
				t.Fatal("unrelated evidence was lost or pooled")
			}
			if !reflect.DeepEqual(in.Subjects[0].Facets[1], before) {
				t.Fatal("repair modified caller's input")
			}
			if _, err := NormalizeSubjectAnalysis(got); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRepairSubjectConflictsCannotReinstateClaim(t *testing.T) {
	in := subjectRepairFixture()
	s := &in.Subjects[0]
	s.Facets[1] = FeatureFacet{Dimension: "appearance", State: "present", Tags: []string{"blue_hair"}}
	s.Facets[2] = s.Facets[0]
	got, repair, err := RepairSubjectAnalysis(in)
	if err != nil || repair.DuplicateFacets != 2 || repair.ConflictingDimensions != 1 || repair.MissingDimensions != 2 {
		t.Fatalf("repair=%+v err=%v", repair, err)
	}
	if got.Subjects[0].Facets[0].State != "unknown" || len(got.Subjects[0].Facets[0].Tags) != 0 {
		t.Fatal("conflicting claim reinstated")
	}
	if !slices.Equal(got.Subjects[1].Facets[0].Tags, []string{"white_hair"}) {
		t.Fatal("repair affected the other subject")
	}
}

func TestRepairSubjectIdenticalDuplicateAndMissingFacet(t *testing.T) {
	in := subjectRepairFixture()
	in.Subjects[0].Facets[1] = FeatureFacet{Dimension: "appearance", State: "present", Tags: []string{"Black Hair"}}
	got, repair, err := RepairSubjectAnalysis(in)
	if err != nil || repair.DuplicateFacets != 1 || repair.ConflictingDimensions != 0 || repair.MissingDimensions != 1 {
		t.Fatalf("repair=%+v err=%v", repair, err)
	}
	if !slices.Equal(got.Subjects[0].Facets[0].Tags, []string{"black_hair"}) || got.Subjects[0].Facets[1].State != "unknown" {
		t.Fatal("incorrect deduplication or missing-dimension repair")
	}
}

func TestRepairSubjectDoesNotRepairIdentityGeometryOrRelations(t *testing.T) {
	for name, mutate := range map[string]func(*SubjectAnalysis){
		"invalid id":           func(a *SubjectAnalysis) { a.Subjects[0].ID = "s9" },
		"duplicate id":         func(a *SubjectAnalysis) { a.Subjects[1].ID = a.Subjects[0].ID },
		"invalid kind":         func(a *SubjectAnalysis) { a.Subjects[0].Kind = "invented" },
		"bad box":              func(a *SubjectAnalysis) { a.Subjects[0].Box = []int{0, 0, 1001, 800} },
		"invalid relationship": func(a *SubjectAnalysis) { a.Relations[0].To = "s8" },
		"coverage mismatch":    func(a *SubjectAnalysis) { a.Coverage = "none" },
		"missing subjects":     func(a *SubjectAnalysis) { a.Subjects = nil },
		"missing relations":    func(a *SubjectAnalysis) { a.Relations = nil },
		"excess facets":        func(a *SubjectAnalysis) { a.Subjects[0].Facets = append(a.Subjects[0].Facets, a.Subjects[0].Facets[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			in := subjectRepairFixture()
			mutate(&in)
			if _, _, err := RepairSubjectAnalysis(in); err == nil {
				t.Fatal("unsafe evidence was accepted")
			}
		})
	}
}
