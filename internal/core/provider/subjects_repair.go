package provider

// VisionRepairV1 includes UnderstandingRepairV1 and adds a conservative,
// ingress-only recovery for v3 subject facets. It needs a new profile ID.
const VisionRepairV1 = "repair-vision-v1"

// SubjectRepair contains only bounded counters and fixed diagnostic codes.
// No raw model text, invented attributes or discarded coordinates are retained.
type SubjectRepair struct {
	InvalidFacets         int    `json:"invalid_facets"`
	DuplicateFacets       int    `json:"duplicate_facets"`
	ConflictingDimensions int    `json:"conflicting_dimensions"`
	MissingDimensions     int    `json:"missing_dimensions"`
	CoverageDowngraded    bool   `json:"coverage_downgraded"`
	SectionDiscarded      bool   `json:"section_discarded"`
	Reason                string `json:"reason,omitempty"`
}

func (r SubjectRepair) Changed() bool { return r != (SubjectRepair{}) }

// RepairSubjectAnalysis repairs only subject facets. An invalid dimension
// is ignored; an invalid known dimension becomes unknown, never absent.
// Conflicting duplicates cannot reinstate a rejected claim. All identities,
// boxes, coverage, relationship endpoints and aggregate bounds still pass
// the original strict validator. The caller may quarantine the extension
// if it cannot be repaired. No subject evidence is copied from another subject.
func RepairSubjectAnalysis(in SubjectAnalysis) (SubjectAnalysis, SubjectRepair, error) {
	var repair SubjectRepair
	if out, err := NormalizeSubjectAnalysis(in); err == nil {
		return out, repair, nil
	}
	// Keep outer bounds and required arrays. A missing facet can be unknown,
	// but a response exceeding the schema's array limits is not salvaged.
	if !oneOf(in.Coverage, SubjectCoverage) || in.Subjects == nil || in.Relations == nil ||
		len(in.Subjects) > MaxLocalSubjects || len(in.Relations) > MaxSubjectRelations {
		return SubjectAnalysis{}, SubjectRepair{}, badSubject("has invalid coverage or bounds")
	}
	if (in.Coverage == "none" && len(in.Subjects) != 0) || ((in.Coverage == "visible" || in.Coverage == "partial") && len(in.Subjects) == 0) {
		return SubjectAnalysis{}, SubjectRepair{}, badSubject("has subjects inconsistent with coverage")
	}
	candidate := in
	candidate.Subjects = make([]LocalSubject, 0, len(in.Subjects))
	unknown := func(d string) FeatureFacet {
		return FeatureFacet{Dimension: d, State: "unknown", Tags: []string{}}
	}
	for _, s := range in.Subjects {
		if len(s.Facets) > len(SubjectDimensions) {
			return SubjectAnalysis{}, SubjectRepair{}, badSubject("has excess subject facets")
		}
		facets := make(map[string]FeatureFacet, len(SubjectDimensions))
		tainted := make(map[string]bool, len(SubjectDimensions))
		conflicts := make(map[string]bool, len(SubjectDimensions))
		for _, f := range s.Facets {
			if !oneOf(f.Dimension, SubjectDimensions) {
				repair.InvalidFacets++
				continue
			}
			valid := oneOf(f.State, UnderstandingFacetStates) && f.Tags != nil && len(f.Tags) <= MaxSubjectFacetTags &&
				((f.State == "present") == (len(f.Tags) > 0))
			if valid {
				tags, err := normalizeUnderstandingTags(f.Tags)
				if err != nil {
					valid = false
				} else {
					f.Tags = tags
				}
			}
			if !valid {
				repair.InvalidFacets++
				f = unknown(f.Dimension)
			}
			if previous, exists := facets[f.Dimension]; exists {
				repair.DuplicateFacets++
				if !valid || tainted[f.Dimension] || !equivalentUnderstandingFacet(previous, f) {
					if !conflicts[f.Dimension] {
						repair.ConflictingDimensions++
						conflicts[f.Dimension] = true
					}
					tainted[f.Dimension] = true
					facets[f.Dimension] = unknown(f.Dimension)
				}
				continue
			}
			tainted[f.Dimension] = !valid
			facets[f.Dimension] = f
		}
		local := s
		local.Facets = make([]FeatureFacet, 0, len(SubjectDimensions))
		for _, d := range SubjectDimensions {
			f, exists := facets[d]
			if !exists {
				repair.MissingDimensions++
				f = unknown(d)
			}
			local.Facets = append(local.Facets, f)
		}
		candidate.Subjects = append(candidate.Subjects, local)
	}
	if repair.Changed() && candidate.Coverage == "visible" {
		candidate.Coverage = "partial"
		repair.CoverageDowngraded = true
	}
	out, err := NormalizeSubjectAnalysis(candidate)
	if err != nil {
		return SubjectAnalysis{}, SubjectRepair{}, err
	}
	return out, repair, nil
}
