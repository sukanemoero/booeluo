package contentrating

import "sort"

// CategoryEvidence records whether a broad moderation label came from the
// dedicated classification list or an exact normalized ordinary vision tag.
// FromTag is empty for a dedicated model category. Both remain unverified.
type CategoryEvidence struct {
	Tag     string
	FromTag string
}

// ResolveResult validates the provider extension and supplements its broad
// labels only with exact factual-tag aliases from the very same result.
// Do not derive a category from rating severity alone, captions, substrings,
// speculative impressions, identity, or any other request/profile.
func ResolveResult(raw []byte, categories, ordinary []string) (Summary, []CategoryEvidence) {
	s, tags := NormalizeResult(raw, categories)
	if !s.Valid() || s.AnalysisState != "succeeded" || rank(s.Rating) < 2 {
		return s, nil
	}
	byTag := make(map[string]CategoryEvidence, len(Categories()))
	for _, tag := range tags {
		byTag[tag] = CategoryEvidence{Tag: tag}
	}
	for _, tag := range ordinary {
		category := tag
		switch tag {
		case "nude", "naked":
			category = "nudity"
		case "suggestive_pose":
			category = "sexual_suggestiveness"
		}
		if !IsCategory(category) {
			continue
		}
		previous, ok := byTag[category]
		// A dedicated model category wins over an alias. If there are two
		// aliases use a stable lexical choice, independent of input order.
		if !ok || (previous.FromTag != "" && tag < previous.FromTag) {
			byTag[category] = CategoryEvidence{Tag: category, FromTag: tag}
		}
	}
	if len(byTag) == 0 {
		s.DetailState = "failed"
		return s, nil
	}
	out := make([]CategoryEvidence, 0, len(byTag))
	for _, evidence := range byTag {
		out = append(out, evidence)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tag < out[j].Tag })
	s.DetailState = "succeeded"
	return s, out
}
