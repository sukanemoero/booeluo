package contentrating

import (
	"encoding/json"
	"sort"
)

// Summary is an additive Processing metadata contract, not a Booru rating
// or an authorization/security decision. General is the display default;
// only succeeded is a completed rating.
type Summary struct {
	Rating        string `json:"rating"`
	AnalysisState string `json:"analysis_state"`
	DetailState   string `json:"detail_state"`
	SchemaVersion int    `json:"schema_version"`
}

func Default() Summary {
	return Summary{Rating: "general", AnalysisState: "not_started", DetailState: "not_started", SchemaVersion: 1}
}

func rank(r string) int {
	switch r {
	case "general":
		return 0
	case "sensitive":
		return 1
	case "questionable":
		return 2
	case "explicit":
		return 3
	default:
		return -1
	}
}

func (s Summary) Valid() bool {
	if s.SchemaVersion != 1 || rank(s.Rating) < 0 {
		return false
	}
	switch s.AnalysisState {
	case "not_started", "failed":
		return s.Rating == "general" && s.DetailState == "not_started"
	case "succeeded":
		if rank(s.Rating) < 2 {
			return s.DetailState == "skipped"
		}
		return s.DetailState == "succeeded" || s.DetailState == "failed"
	default:
		return false
	}
}

// Categories returns a fresh bounded, non-graphic moderation vocabulary.
// It is not free text, a claim about identity/age, or a content description.
func Categories() []string {
	return []string{"adult_content", "nudity", "sexual_activity", "sexualized_attire", "sexual_suggestiveness"}
}

// Decode accepts the opt-in vision extension. Invalid or omitted rating
// remains the General default, with a failed analysis state. A bad detail
// output must not invalidate an otherwise usable rating or vision result.
func Decode(raw json.RawMessage) (Summary, []string) {
	s := Default()
	s.AnalysisState = "failed"
	var v struct {
		Rating     string          `json:"rating"`
		Categories json.RawMessage `json:"categories"`
	}
	if json.Unmarshal(raw, &v) != nil || rank(v.Rating) < 0 {
		return s, nil
	}
	s.Rating, s.AnalysisState = v.Rating, "succeeded"
	if rank(v.Rating) < 2 {
		s.DetailState = "skipped"
		return s, nil
	}
	// Decode detail independently: a wrong JSON type must not discard a
	// valid rating. An empty array is a valid result; null/missing is not.
	s.DetailState = "failed"
	var categories []string
	if json.Unmarshal(v.Categories, &categories) != nil {
		return s, nil
	}
	tags, ok := normalizeCategories(categories)
	if !ok {
		return s, nil
	}
	s.DetailState = "succeeded"
	return s, tags
}

// HasDetails is true only for a valid, completed high-rating analysis.
func (s Summary) HasDetails() bool {
	return s.Valid() && s.AnalysisState == "succeeded" && s.DetailState == "succeeded" && rank(s.Rating) >= 2
}

// IsCategory checks the fixed non-graphic classification vocabulary.
func IsCategory(tag string) bool {
	for _, c := range Categories() {
		if c == tag {
			return true
		}
	}
	return false
}

func normalizeCategories(categories []string) ([]string, bool) {
	if categories == nil || len(categories) > len(Categories()) {
		return nil, false
	}
	seen := map[string]bool{}
	tags := make([]string, 0, len(categories))
	for _, c := range categories {
		if !IsCategory(c) || seen[c] {
			return nil, false
		}
		seen[c] = true
		tags = append(tags, c)
	}
	sort.Strings(tags)
	return tags, true
}

// NormalizeResult revalidates the optional provider result at the evidence
// boundary. Invalid extension data must not poison ordinary vision output.
// A caller must omit the observation extension entirely when raw is absent.
func NormalizeResult(raw []byte, categories []string) (Summary, []string) {
	var s Summary
	if json.Unmarshal(raw, &s) != nil || !s.Valid() {
		s = Default()
		s.AnalysisState = "failed"
		return s, nil
	}
	if !s.HasDetails() {
		return s, nil
	}
	tags, ok := normalizeCategories(categories)
	if !ok {
		s.DetailState = "failed"
		return s, nil
	}
	return s, tags
}

// FromClassification reads only the typed summary, not arbitrary model text.
func FromClassification(raw json.RawMessage) *Summary {
	var v struct {
		NSFW *Summary `json:"nsfw"`
	}
	if json.Unmarshal(raw, &v) != nil || v.NSFW == nil || !v.NSFW.Valid() {
		return nil
	}
	return v.NSFW
}

// Prefer provides deterministic conservative fusion for multiple valid active
// classification sources. Successful ratings outrank failed/default ones;
// the higher severity wins among successful ratings. No score is invented.
func Prefer(a, b *Summary) *Summary {
	if b == nil || !b.Valid() {
		return a
	}
	if a == nil || !a.Valid() {
		return b
	}
	if a.AnalysisState != b.AnalysisState {
		if b.AnalysisState == "succeeded" || (a.AnalysisState == "not_started" && b.AnalysisState == "failed") {
			return b
		}
		return a
	}
	if rank(b.Rating) > rank(a.Rating) || (b.Rating == a.Rating && b.DetailState == "succeeded" && a.DetailState != "succeeded") {
		return b
	}
	return a
}

// ReadSummary is for the bounded Post projection. Missing or invalid stored
// metadata is never represented as a completed General classification.
func ReadSummary(raw []byte) Summary {
	var s Summary
	if json.Unmarshal(raw, &s) == nil && s.Valid() {
		return s
	}
	return Default()
}
