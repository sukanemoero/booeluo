package provider

import (
	"errors"
	"slices"
)

// UnderstandingRepairV1 is an ingress-only policy. Persisted observations
// must still pass NormalizeUnderstanding without repairs. Changing the
// policy requires a new immutable vision profile.
const UnderstandingRepairV1 = "repair-understanding-v1"

// Use a sentinel to distinguish an ungrounded impression from malformed
// data. The strict validator still rejects both, with the original message.
var errUngroundedImpression = badUnderstanding("impression refers to a missing visible feature")

// UnderstandingRepair records bounded counts only, not discarded model text.
type UnderstandingRepair struct {
	DuplicateFacets              int `json:"duplicate_facets"`
	ConflictingDimensions        int `json:"conflicting_dimensions"`
	MissingDimensions            int `json:"missing_dimensions"`
	DroppedUngroundedImpressions int `json:"dropped_ungrounded_impressions"`
}

func (r UnderstandingRepair) Changed() bool { return r != (UnderstandingRepair{}) }

// RepairUnderstanding applies only the two observed contract recoveries:
// duplicate facet dimensions (including the resulting missing dimensions)
// and impressions referencing absent visible tags. Never guess a missing
// feature, invent evidence, relax a tag/size bound or accept malformed JSON.
// A conflicting dimension is unknown, not absent or a union of claims.
func RepairUnderstanding(in ImageUnderstanding) (ImageUnderstanding, UnderstandingRepair, error) {
	var repair UnderstandingRepair
	if out, err := NormalizeUnderstanding(in); err == nil {
		return out, repair, nil
	}
	// Keep the original schema's array bounds and required impressions.
	// Missing dimensions are repaired only when duplicates displaced them.
	if len(in.Facets) != len(UnderstandingDimensions) || in.Impressions == nil || len(in.Impressions) > MaxImpressions {
		return ImageUnderstanding{}, UnderstandingRepair{}, badUnderstanding("has missing facets or invalid impression count")
	}
	facets := make(map[string]FeatureFacet, len(UnderstandingDimensions))
	conflicts := make(map[string]bool, len(UnderstandingDimensions))
	for _, f := range in.Facets {
		if !oneOf(f.Dimension, UnderstandingDimensions) || !oneOf(f.State, UnderstandingFacetStates) {
			return ImageUnderstanding{}, UnderstandingRepair{}, badUnderstanding("has invalid facet dimension or state")
		}
		if f.Tags == nil || len(f.Tags) > MaxFacetTags || (f.State == "present") != (len(f.Tags) > 0) {
			return ImageUnderstanding{}, UnderstandingRepair{}, badUnderstanding("has tags inconsistent with facet state")
		}
		tags, err := normalizeUnderstandingTags(f.Tags)
		if err != nil {
			return ImageUnderstanding{}, UnderstandingRepair{}, err
		}
		f.Tags = tags
		if previous, exists := facets[f.Dimension]; exists {
			repair.DuplicateFacets++
			if conflicts[f.Dimension] {
				continue // A third entry cannot reinstate a disputed claim.
			}
			if equivalentUnderstandingFacet(previous, f) {
				continue
			}
			conflicts[f.Dimension] = true
			repair.ConflictingDimensions++
			facets[f.Dimension] = FeatureFacet{Dimension: f.Dimension, State: "unknown", Tags: []string{}}
			continue
		}
		facets[f.Dimension] = f
	}
	candidate := in
	candidate.Facets = make([]FeatureFacet, 0, len(UnderstandingDimensions))
	for _, d := range UnderstandingDimensions {
		f, exists := facets[d]
		if !exists {
			repair.MissingDimensions++
			f = FeatureFacet{Dimension: d, State: "unknown", Tags: []string{}}
		}
		candidate.Facets = append(candidate.Facets, f)
	}
	candidate.Impressions = []ImageImpression{}
	base, err := NormalizeUnderstanding(candidate)
	if err != nil {
		return ImageUnderstanding{}, UnderstandingRepair{}, err
	}
	// Reuse the strict validator per impression against the repaired facets.
	// Never trim its evidence list or promote impression tags to facts.
	for _, p := range in.Impressions {
		one := candidate
		one.Impressions = []ImageImpression{p}
		validated, err := NormalizeUnderstanding(one)
		if errors.Is(err, errUngroundedImpression) {
			repair.DroppedUngroundedImpressions++
			continue
		}
		if err != nil {
			return ImageUnderstanding{}, UnderstandingRepair{}, err
		}
		base.Impressions = append(base.Impressions, validated.Impressions[0])
	}
	// Preserve the aggregate serialized size limit, not just per-item limits.
	out, err := NormalizeUnderstanding(base)
	if err != nil {
		return ImageUnderstanding{}, UnderstandingRepair{}, err
	}
	return out, repair, nil
}

func equivalentUnderstandingFacet(a, b FeatureFacet) bool {
	if a.State != b.State {
		return false
	}
	at, bt := slices.Clone(a.Tags), slices.Clone(b.Tags)
	slices.Sort(at)
	slices.Sort(bt)
	return slices.Equal(at, bt)
}
