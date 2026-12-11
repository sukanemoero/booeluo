package contentrating

import (
	"slices"
	"testing"
)

func TestDecodeWithDiagnosticsPreservesContract(t *testing.T) {
	cases := []struct {
		name, raw, detail string
		reason            DetailReason
	}{
		{"missing", `{"rating":"questionable"}`, "failed", DetailReasonMissing},
		{"null", `{"rating":"questionable","categories":null}`, "failed", DetailReasonNull},
		{"wrong_type", `{"rating":"explicit","categories":"nudity"}`, "failed", DetailReasonWrongType},
		{"null_item", `{"rating":"explicit","categories":[null]}`, "failed", DetailReasonWrongType},
		{"empty", `{"rating":"explicit","categories":[]}`, "failed", DetailReasonEmpty},
		{"duplicate", `{"rating":"explicit","categories":["nudity","nudity"]}`, "failed", DetailReasonDuplicate},
		{"unknown", `{"rating":"explicit","categories":["nudity","not_a_category"]}`, "failed", DetailReasonUnknownCategory},
		{"too_many", `{"rating":"explicit","categories":["nudity","nudity","nudity","nudity","nudity","nudity"]}`, "failed", DetailReasonTooMany},
		{"valid", `{"rating":"questionable","categories":["sexual_suggestiveness","nudity"]}`, "succeeded", DetailReasonComplete},
		{"general", `{"rating":"general","categories":[]}`, "skipped", DetailReasonNotApplicable},
		{"sensitive", `{"rating":"sensitive","categories":[]}`, "skipped", DetailReasonNotApplicable},
		{"invalid_grade", `{"rating":"unknown","categories":[]}`, "not_started", DetailReasonInvalidGrade},
		{"malformed", `{`, "not_started", DetailReasonInvalidGrade},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, tags, reason := DecodeWithDiagnostics([]byte(tc.raw))
			old, oldTags := Decode([]byte(tc.raw))
			if got != old || !slices.Equal(tags, oldTags) || got.DetailState != tc.detail || reason != tc.reason {
				t.Fatalf("summary=%+v tags=%v reason=%s; expected reason=%s and unchanged Decode", got, tags, reason, tc.reason)
			}
		})
	}
}

func TestSafeDetailReasonBoundsUntrustedValues(t *testing.T) {
	s, _ := Decode([]byte(`{"rating":"explicit","categories":[]}`))
	for _, reason := range []DetailReason{"arbitrary upstream text", DetailReasonComplete, DetailReasonInvalidGrade, ""} {
		if got := SafeDetailReason(s, reason); got != DetailReasonUnavailable {
			t.Fatalf("unsafe reason passed through: %q", got)
		}
	}
	if got := SafeDetailReason(s, DetailReasonEmpty); got != DetailReasonEmpty {
		t.Fatalf("lost valid reason: %q", got)
	}
}
