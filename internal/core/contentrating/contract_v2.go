package contentrating

import "encoding/json"

// ContractVersionV2 is an opt-in wire contract. The persisted Summary and
// moderation vocabulary remain schema_version 1 for existing consumers.
const ContractVersionV2 = "booeluo-content-rating-v2"

const (
	DetailOutcomeComplete                          = "complete"
	DetailOutcomeNotApplicable                     = "not_applicable"
	DetailOutcomeInsufficientEvidence              = "insufficient_evidence"
	DetailReasonInsufficientEvidence  DetailReason = "insufficient_evidence"
	DetailReasonContractMismatch      DetailReason = "detail_contract_mismatch"
)

// DecodeV2 distinguishes an explicit evidence abstention from a malformed or
// accidentally empty category list. A supported high grade may be retained
// without details, but no label is inferred from that grade. Low grades must
// use not_applicable with an actual empty array. The final bool indicates a
// publishable grade, not that detail analysis succeeded.
func DecodeV2(raw json.RawMessage) (Summary, []string, DetailReason, bool) {
	s, tags, reason := DecodeWithDiagnostics(raw)
	if s.AnalysisState != "succeeded" {
		return s, nil, reason, false
	}
	var v struct {
		Outcome    string          `json:"detail_outcome"`
		Categories json.RawMessage `json:"categories"`
	}
	decoded := json.Unmarshal(raw, &v) == nil
	var categories []string
	empty := json.Unmarshal(v.Categories, &categories) == nil && categories != nil && len(categories) == 0
	if rank(s.Rating) < 2 {
		if decoded && v.Outcome == DetailOutcomeNotApplicable && empty {
			return s, nil, DetailReasonNotApplicable, true
		}
		// The v1 summary has no low-grade failed-detail state. Do not
		// publish a contradictory v2 result as a completed low rating.
		failed := Default()
		failed.AnalysisState = "failed"
		return failed, nil, DetailReasonContractMismatch, false
	}
	if decoded && v.Outcome == DetailOutcomeComplete {
		return s, tags, reason, true
	}
	s.DetailState = "failed"
	if decoded && v.Outcome == DetailOutcomeInsufficientEvidence && empty {
		return s, nil, DetailReasonInsufficientEvidence, true
	}
	return s, nil, DetailReasonContractMismatch, true
}
