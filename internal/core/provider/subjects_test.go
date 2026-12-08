package provider

import (
	"encoding/json"
	"testing"
)

func subjectFixture(id, kind, hair, eyes string) LocalSubject {
	s := LocalSubject{ID: id, Kind: kind, Box: []int{0, 0, 400, 800}}
	for _, dim := range SubjectDimensions {
		f := FeatureFacet{Dimension: dim, State: "unknown", Tags: []string{}}
		if dim == "appearance" {
			f.State = "present"
			f.Tags = []string{hair, eyes}
		}
		s.Facets = append(s.Facets, f)
	}
	return s
}
func TestSubjectAnalysisKeepsAttributesLocal(t *testing.T) {
	a := SubjectAnalysis{Coverage: "visible", Subjects: []LocalSubject{subjectFixture("s2", "character", "blonde hair", "blue eyes"), subjectFixture("s1", "character", "black hair", "red eyes")}, Relations: []SubjectRelation{{From: "s1", To: "s2", Kind: "near"}}}
	a.Subjects[0].Box = []int{600, 0, 1000, 800}
	out, err := NormalizeSubjectAnalysis(a)
	if err != nil {
		t.Fatal(err)
	}
	if out.Subjects[0].ID != "s1" || out.Subjects[0].Facets[0].Tags[0] != "black_hair" || out.Subjects[0].Facets[0].Tags[1] != "red_eyes" {
		t.Fatalf("wrong local subject: %+v", out.Subjects[0])
	}
	if a.Subjects[1].Facets[0].Tags[0] != "black hair" {
		t.Fatal("mutated caller")
	}
	again, err := NormalizeSubjectAnalysis(out)
	if err != nil {
		t.Fatal(err)
	}
	x, _ := json.Marshal(out)
	y, _ := json.Marshal(again)
	if string(x) != string(y) {
		t.Fatal("unstable normalization")
	}
}
func TestSubjectAnalysisRejectsBrokenEvidence(t *testing.T) {
	for name, mutate := range map[string]func(*SubjectAnalysis){
		"missing box":       func(a *SubjectAnalysis) { a.Subjects[0].Box = nil },
		"bad box":           func(a *SubjectAnalysis) { a.Subjects[0].Box = []int{1, 1, 1001, 5} },
		"duplicate id":      func(a *SubjectAnalysis) { a.Subjects = append(a.Subjects, a.Subjects[0]) },
		"unbound relation":  func(a *SubjectAnalysis) { a.Relations = []SubjectRelation{{From: "s1", To: "s8", Kind: "near"}} },
		"missing facet":     func(a *SubjectAnalysis) { a.Subjects[0].Facets = a.Subjects[0].Facets[:1] },
		"invented absence":  func(a *SubjectAnalysis) { a.Subjects[0].Facets[0].State = "absent" },
		"coverage mismatch": func(a *SubjectAnalysis) { a.Coverage = "none" },
	} {
		t.Run(name, func(t *testing.T) {
			a := SubjectAnalysis{Coverage: "visible", Subjects: []LocalSubject{subjectFixture("s1", "character", "black hair", "red eyes")}, Relations: []SubjectRelation{}}
			mutate(&a)
			if _, err := NormalizeSubjectAnalysis(a); err == nil {
				t.Fatal("accepted invalid input")
			}
		})
	}
	for _, coverage := range []string{"none", "unknown"} {
		if _, err := NormalizeSubjectAnalysis(SubjectAnalysis{Coverage: coverage, Subjects: []LocalSubject{}, Relations: []SubjectRelation{}}); err != nil {
			t.Fatal(err)
		}
	}
	if !ValidSubjectRef("00000000-0000-4000-8000-000000000001/s1") || ValidSubjectRef("s1") || ValidSubjectRef("00000000-0000-4000-8000-000000000001/s9") {
		t.Fatal("bad subject ref validation")
	}
}
