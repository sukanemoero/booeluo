package provider

import (
	"encoding/json"
	"slices"
	"testing"
)

func understandingFixture() ImageUnderstanding {
	u := ImageUnderstanding{ContentKind: "scene", RealPersonCount: CountNone,
		FictionalCharacterCount: CountOne, Impressions: []ImageImpression{}}
	for _, d := range UnderstandingDimensions {
		f := FeatureFacet{Dimension: d, State: "not_applicable", Tags: []string{}}
		switch d {
		case "subjects":
			f.State, f.Tags = "present", []string{"1girl"}
		case "appearance":
			f.State, f.Tags = "present", []string{"Black Hair", "black_hair"}
		case "color_lighting":
			f.State, f.Tags = "present", []string{"cool_colors"}
		case "time":
			f.State = "unknown"
		case "text":
			f.State = "absent"
		}
		u.Facets = append(u.Facets, f)
	}
	u.Impressions = append(u.Impressions, ImageImpression{Kind: "atmosphere", Tags: []string{"Melancholy"},
		Description: "The cool palette may feel melancholic.", EvidenceTags: []string{"cool_colors"}})
	return u
}

func TestUnderstandingNormalizationAndProjection(t *testing.T) {
	u := understandingFixture()
	slices.Reverse(u.Facets)
	got, err := NormalizeUnderstanding(u)
	if err != nil {
		t.Fatal(err)
	}
	if got.Facets[0].Dimension != UnderstandingDimensions[0] || !slices.Equal(got.Facets[1].Tags, []string{"black_hair"}) {
		t.Fatalf("unexpected canonical facets: %+v", got.Facets)
	}
	tags := got.CandidateTags([]string{"1girl"})
	if !slices.Contains(tags, "black_hair") || !slices.Contains(tags, "cool_colors") || slices.Contains(tags, "melancholy") {
		t.Fatalf("unexpected objective candidate projection: %v", tags)
	}
	if !slices.Contains(u.Facets[len(u.Facets)-2].Tags, "Black Hair") {
		t.Fatal("normalization modified caller's slices")
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip ImageUnderstanding
	if err := json.Unmarshal(b, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if _, err := NormalizeUnderstanding(roundTrip); err != nil {
		t.Fatalf("persisted JSON no longer validates: %v", err)
	}
}

func TestUnderstandingRejectsMalformedEvidenceAndStates(t *testing.T) {
	cases := map[string]func(*ImageUnderstanding){
		"missing facet":         func(u *ImageUnderstanding) { u.Facets = u.Facets[:len(u.Facets)-1] },
		"duplicate dimension":   func(u *ImageUnderstanding) { u.Facets[1].Dimension = u.Facets[0].Dimension },
		"invalid count":         func(u *ImageUnderstanding) { u.RealPersonCount = "maybe" },
		"unknown with tags":     func(u *ImageUnderstanding) { u.Facets[1].State = "unknown" },
		"missing tags array":    func(u *ImageUnderstanding) { u.Facets[2].Tags = nil },
		"missing impressions":   func(u *ImageUnderstanding) { u.Impressions = nil },
		"ungrounded impression": func(u *ImageUnderstanding) { u.Impressions[0].EvidenceTags = []string{"missing_feature"} },
		"metatag":               func(u *ImageUnderstanding) { u.Facets[1].Tags = []string{"rating:explicit"} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			u := understandingFixture()
			mutate(&u)
			if _, err := NormalizeUnderstanding(u); err == nil {
				t.Fatal("invalid understanding was accepted")
			}
		})
	}
}

func TestUnderstandingClassificationV1Compatibility(t *testing.T) {
	v1 := Classification{Domain: "general", Medium: "photography", Subjects: []string{"landscape"}, Composition: "single_scene"}
	if err := ValidateClassification(v1); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(v1)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	if _, exists := fields["understanding"]; exists {
		t.Fatal("v1 serialization changed")
	}
}
