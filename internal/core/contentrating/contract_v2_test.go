package contentrating

import (
	"slices"
	"testing"
)

func TestDetailContractV2(t *testing.T) {
	for _, tc := range []struct {
		name, raw, state string
		reason           DetailReason
		tags             []string
		publish          bool
	}{
		{"complete", `{"rating":"questionable","detail_outcome":"complete","categories":["nudity"]}`, "succeeded", DetailReasonComplete, []string{"nudity"}, true},
		{"observed failure", `{"rating":"explicit","detail_outcome":"complete","categories":[]}`, "failed", DetailReasonEmpty, nil, true},
		{"explicit abstention", `{"rating":"explicit","detail_outcome":"insufficient_evidence","categories":[]}`, "failed", DetailReasonInsufficientEvidence, nil, true},
		{"unknown enum", `{"rating":"explicit","detail_outcome":"complete","categories":["unknown"]}`, "failed", DetailReasonUnknownCategory, nil, true},
		{"duplicate", `{"rating":"explicit","detail_outcome":"complete","categories":["nudity","nudity"]}`, "failed", DetailReasonDuplicate, nil, true},
		{"wrong type", `{"rating":"explicit","detail_outcome":"complete","categories":false}`, "failed", DetailReasonWrongType, nil, true},
		{"missing outcome", `{"rating":"explicit","categories":["nudity"]}`, "failed", DetailReasonContractMismatch, nil, true},
		{"unknown outcome", `{"rating":"explicit","detail_outcome":"unknown","categories":["nudity"]}`, "failed", DetailReasonContractMismatch, nil, true},
		{"conflicting outcome", `{"rating":"explicit","detail_outcome":"insufficient_evidence","categories":["nudity"]}`, "failed", DetailReasonContractMismatch, nil, true},
		{"null abstention", `{"rating":"explicit","detail_outcome":"insufficient_evidence","categories":null}`, "failed", DetailReasonContractMismatch, nil, true},
		{"not applicable high", `{"rating":"questionable","detail_outcome":"not_applicable","categories":[]}`, "failed", DetailReasonContractMismatch, nil, true},
		{"not applicable low", `{"rating":"general","detail_outcome":"not_applicable","categories":[]}`, "skipped", DetailReasonNotApplicable, nil, true},
		{"low contradictory", `{"rating":"sensitive","detail_outcome":"complete","categories":["nudity"]}`, "not_started", DetailReasonContractMismatch, nil, false},
		{"low null", `{"rating":"general","detail_outcome":"not_applicable","categories":null}`, "not_started", DetailReasonContractMismatch, nil, false},
		{"low missing", `{"rating":"general","detail_outcome":"not_applicable"}`, "not_started", DetailReasonContractMismatch, nil, false},
		{"invalid grade", `{"rating":"unknown","detail_outcome":"complete","categories":["nudity"]}`, "not_started", DetailReasonInvalidGrade, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, tags, reason, publish := DecodeV2([]byte(tc.raw))
			if !got.Valid() || got.SchemaVersion != 1 || got.DetailState != tc.state || reason != tc.reason || publish != tc.publish || !slices.Equal(tags, tc.tags) {
				t.Fatalf("summary=%+v tags=%v reason=%s publish=%v", got, tags, reason, publish)
			}
			if publish && SafeDetailReason(got, reason) != reason {
				t.Fatalf("reason lost at summary boundary: %q", reason)
			}
		})
	}
}
