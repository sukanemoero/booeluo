package contentrating

import "encoding/json"

// Metadata is the additive snapshot and Post projection. Summary remains
// the comparable provider/evidence contract. Categories are the active,
// non-suppressed broad model labels, not native Booru tags, a verified fact,
// or a security decision. Old snapshots may omit them.
type Metadata struct {
	Summary
	Categories []string `json:"categories,omitempty"`
}

// NewMetadata preserves the analysis outcome even when no categories can
// be projected (e.g. a human rejection or an older snapshot). A failed or
// low-grade analysis cannot carry categories. Never infer labels from grade.
func NewMetadata(s Summary, categories []string) Metadata {
	if !s.Valid() {
		return Metadata{Summary: Default()}
	}
	m := Metadata{Summary: s}
	if s.HasDetails() {
		if tags, ok := normalizeCategories(categories); ok {
			m.Categories = tags
		}
	}
	return m
}

// Valid also checks the optional category projection at the API boundary.
// Missing categories are allowed for backwards compatibility and suppression.
func (m Metadata) Valid() bool {
	if !m.Summary.Valid() {
		return false
	}
	if len(m.Categories) == 0 {
		return true
	}
	_, ok := normalizeCategories(m.Categories)
	return m.Summary.HasDetails() && ok
}

// ReadMetadata validates bounded stored metadata independently of the
// category field. Malformed optional categories never erase a valid grade.
func ReadMetadata(raw []byte) Metadata {
	s := ReadSummary(raw)
	var v struct {
		Categories []string `json:"categories"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return NewMetadata(s, nil)
	}
	return NewMetadata(s, v.Categories)
}

// CategoryForTag is the existing exact same-result alias vocabulary. It
// is deliberately not a substring matcher or a cross-request inference.
func CategoryForTag(tag string) string {
	switch tag {
	case "nude", "naked":
		return "nudity"
	case "suggestive_pose":
		return "sexual_suggestiveness"
	default:
		if IsCategory(tag) {
			return tag
		}
		return ""
	}
}
