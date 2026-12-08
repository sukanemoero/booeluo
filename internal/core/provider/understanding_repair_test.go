package provider

import (
	"reflect"
	"slices"
	"testing"
)

func TestRepairUnderstandingValidOutputUnchanged(t *testing.T) {
	in := understandingFixture()
	want, err := NormalizeUnderstanding(in)
	if err != nil {
		t.Fatal(err)
	}
	got, repair, err := RepairUnderstanding(in)
	if err != nil || repair.Changed() || !reflect.DeepEqual(got, want) {
		t.Fatalf("valid output changed: repair=%+v err=%v", repair, err)
	}
}

func TestRepairUnderstandingDropsOnlyUngroundedImpression(t *testing.T) {
	in := understandingFixture()
	in.Impressions = append(in.Impressions, ImageImpression{Kind: "theme", Tags: []string{"unsupported"}, Description: "An interpretation.", EvidenceTags: []string{"cool_colors", "invented_feature"}})
	if _, err := NormalizeUnderstanding(in); err == nil {
		t.Fatal("strict validation accepted missing evidence")
	}
	got, repair, err := RepairUnderstanding(in)
	if err != nil || repair.DroppedUngroundedImpressions != 1 || len(got.Impressions) != 1 || got.Impressions[0].Kind != "atmosphere" {
		t.Fatalf("unexpected repair: %+v %+v %v", got, repair, err)
	}
	if len(in.Impressions) != 2 || slices.Contains(got.CandidateTags(nil), "invented_feature") || slices.Contains(got.CandidateTags(nil), "unsupported") {
		t.Fatal("repair mutated input or introduced unsupported facts")
	}
	if _, err := NormalizeUnderstanding(got); err != nil {
		t.Fatal(err)
	}
}

func TestRepairUnderstandingIdenticalDuplicateAndMissingFacet(t *testing.T) {
	in := understandingFixture()
	// Replace clothing with an equivalent appearance entry.
	in.Facets[2] = FeatureFacet{Dimension: "appearance", State: "present", Tags: []string{"black_hair"}}
	if _, err := NormalizeUnderstanding(in); err == nil {
		t.Fatal("strict validation accepted a duplicate")
	}
	got, repair, err := RepairUnderstanding(in)
	if err != nil || repair.DuplicateFacets != 1 || repair.ConflictingDimensions != 0 || repair.MissingDimensions != 1 {
		t.Fatalf("repair=%+v err=%v", repair, err)
	}
	if got.Facets[1].State != "present" || !slices.Equal(got.Facets[1].Tags, []string{"black_hair"}) || got.Facets[2].Dimension != "clothing" || got.Facets[2].State != "unknown" || len(got.Facets[2].Tags) != 0 {
		t.Fatalf("unexpected facets: %+v", got.Facets)
	}
	if in.Facets[2].Dimension != "appearance" {
		t.Fatal("repair mutated input")
	}
}

func TestRepairUnderstandingConflictingDuplicateNeverReinstated(t *testing.T) {
	in := understandingFixture()
	in.Facets[2] = FeatureFacet{Dimension: "appearance", State: "present", Tags: []string{"white_hair"}}
	in.Facets[3] = in.Facets[1]
	in.Impressions = append(in.Impressions, ImageImpression{Kind: "aesthetics", Tags: []string{"contrast"}, Description: "Contrasting appearance.", EvidenceTags: []string{"black_hair"}})
	got, repair, err := RepairUnderstanding(in)
	if err != nil || repair.DuplicateFacets != 2 || repair.ConflictingDimensions != 1 || repair.MissingDimensions != 2 || repair.DroppedUngroundedImpressions != 1 {
		t.Fatalf("repair=%+v err=%v", repair, err)
	}
	if got.Facets[1].State != "unknown" || len(got.Facets[1].Tags) != 0 || slices.Contains(got.CandidateTags(nil), "black_hair") || slices.Contains(got.CandidateTags(nil), "white_hair") || len(got.Impressions) != 1 {
		t.Fatalf("conflicting data survived: %+v", got)
	}
	if _, err := NormalizeUnderstanding(got); err != nil {
		t.Fatal(err)
	}
}

func TestRepairUnderstandingAllUngroundedIsEmptyNotFabricated(t *testing.T) {
	in := understandingFixture()
	in.Impressions[0].EvidenceTags = []string{"not_in_facets"}
	got, repair, err := RepairUnderstanding(in)
	if err != nil || repair.DroppedUngroundedImpressions != 1 || got.Impressions == nil || len(got.Impressions) != 0 {
		t.Fatalf("repair=%+v err=%v impressions=%+v", repair, err, got.Impressions)
	}
}

func TestRepairUnderstandingRetainsOtherStrictFailures(t *testing.T) {
	cases := map[string]func(*ImageUnderstanding){
		"invalid count":       func(u *ImageUnderstanding) { u.RealPersonCount = "maybe" },
		"invalid dimension":   func(u *ImageUnderstanding) { u.Facets[0].Dimension = "invented" },
		"missing array entry": func(u *ImageUnderstanding) { u.Facets = u.Facets[:len(u.Facets)-1] },
		"extra array entry":   func(u *ImageUnderstanding) { u.Facets = append(u.Facets, u.Facets[0]) },
		"metatag":             func(u *ImageUnderstanding) { u.Facets[1].Tags = []string{"rating:explicit"} },
		"inconsistent state":  func(u *ImageUnderstanding) { u.Facets[1].State = "unknown" },
		"null impressions":    func(u *ImageUnderstanding) { u.Impressions = nil },
		"invalid impression even with ungrounded evidence": func(u *ImageUnderstanding) {
			u.Impressions[0].Kind = "invented"
			u.Impressions[0].EvidenceTags = []string{"missing"}
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			in := understandingFixture()
			mutate(&in)
			if _, _, err := RepairUnderstanding(in); err == nil {
				t.Fatal("malformed output accepted")
			}
		})
	}
}
