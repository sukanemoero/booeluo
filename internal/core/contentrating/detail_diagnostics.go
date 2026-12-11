package contentrating

import (
	"bytes"
	"encoding/json"
)

// DetailReason is bounded diagnostic metadata, not a label or a new rating.
// It is not part of Summary, so existing snapshots and profile contracts stay
// compatible. No original category strings are recorded on failure.
type DetailReason string

const (
	DetailReasonInvalidGrade    DetailReason = "invalid_grade"
	DetailReasonNotApplicable   DetailReason = "not_applicable"
	DetailReasonComplete        DetailReason = "complete"
	DetailReasonMissing         DetailReason = "categories_missing"
	DetailReasonNull            DetailReason = "categories_null"
	DetailReasonWrongType       DetailReason = "categories_wrong_type"
	DetailReasonEmpty           DetailReason = "categories_empty"
	DetailReasonTooMany         DetailReason = "categories_too_many"
	DetailReasonUnknownCategory DetailReason = "categories_unknown_enum"
	DetailReasonDuplicate       DetailReason = "categories_duplicate"
	DetailReasonUnavailable     DetailReason = "detail_unavailable"
)

// DecodeWithDiagnostics deliberately reuses Decode as the sole authority on
// validity. The diagnostic pass only explains a failed detail; it cannot
// accept a label the existing decoder rejected.
func DecodeWithDiagnostics(raw json.RawMessage) (Summary, []string, DetailReason) {
	s, tags := Decode(raw)
	if s.AnalysisState != "succeeded" || s.DetailState != "failed" {
		return s, tags, SafeDetailReason(s, "")
	}
	var v struct {
		Categories json.RawMessage `json:"categories"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return s, tags, DetailReasonUnavailable
	}
	if len(v.Categories) == 0 {
		return s, tags, DetailReasonMissing
	}
	if bytes.Equal(bytes.TrimSpace(v.Categories), []byte("null")) {
		return s, tags, DetailReasonNull
	}
	var categories []*string
	if json.Unmarshal(v.Categories, &categories) != nil {
		return s, tags, DetailReasonWrongType
	}
	if len(categories) == 0 {
		return s, tags, DetailReasonEmpty
	}
	if len(categories) > len(Categories()) {
		return s, tags, DetailReasonTooMany
	}
	seen := make(map[string]bool, len(categories))
	for _, category := range categories {
		if category == nil {
			return s, tags, DetailReasonWrongType
		}
		if !IsCategory(*category) {
			return s, tags, DetailReasonUnknownCategory
		}
		if seen[*category] {
			return s, tags, DetailReasonDuplicate
		}
		seen[*category] = true
	}
	return s, tags, DetailReasonUnavailable
}

// SafeDetailReason bounds the value at the request-summary boundary even
// when the recognizer is a different implementation or a test double.
func SafeDetailReason(s Summary, reason DetailReason) DetailReason {
	if !s.Valid() || s.AnalysisState == "failed" {
		return DetailReasonInvalidGrade
	}
	if s.AnalysisState != "succeeded" {
		return DetailReasonUnavailable
	}
	switch s.DetailState {
	case "skipped":
		return DetailReasonNotApplicable
	case "succeeded":
		return DetailReasonComplete
	case "failed":
		switch reason {
		case DetailReasonMissing, DetailReasonNull, DetailReasonWrongType,
			DetailReasonEmpty, DetailReasonTooMany, DetailReasonUnknownCategory,
			DetailReasonDuplicate, DetailReasonInsufficientEvidence, DetailReasonContractMismatch:
			return reason
		}
	}
	return DetailReasonUnavailable
}
