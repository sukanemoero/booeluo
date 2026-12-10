package contentrating

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestResolveResult(t *testing.T) {
	for _, tc := range []struct {
		name, raw, detail string
		ordinary          []string
		want              []CategoryEvidence
	}{
		{"empty", `{"rating":"questionable","categories":[]}`, "failed", []string{"blue_sky", "not_nude"}, nil},
		{"exact aliases", `{"rating":"questionable","categories":[]}`, "succeeded", []string{"nude", "suggestive_pose", "blue_sky"}, []CategoryEvidence{{Tag: "nudity", FromTag: "nude"}, {Tag: "sexual_suggestiveness", FromTag: "suggestive_pose"}}},
		{"dedup", `{"rating":"explicit","categories":["nudity"]}`, "succeeded", []string{"nude", "naked", "nudity", "suggestive_pose"}, []CategoryEvidence{{Tag: "nudity"}, {Tag: "sexual_suggestiveness", FromTag: "suggestive_pose"}}},
		{"invalid detail with evidence", `{"rating":"explicit","categories":true}`, "succeeded", []string{"nude"}, []CategoryEvidence{{Tag: "nudity", FromTag: "nude"}}},
		{"no substring inference", `{"rating":"explicit","categories":[]}`, "failed", []string{"not_nude", "suggestive_pose_background"}, nil},
		{"low rating", `{"rating":"sensitive","categories":[]}`, "skipped", []string{"nude"}, nil},
		{"missing rating", `null`, "not_started", []string{"nude"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, tags := Decode([]byte(tc.raw))
			b, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			got, evidence := ResolveResult(b, tags, tc.ordinary)
			if !got.Valid() || got.Rating != s.Rating || got.AnalysisState != s.AnalysisState || got.DetailState != tc.detail || !reflect.DeepEqual(evidence, tc.want) {
				t.Fatalf("summary=%+v categories=%+v, want %s %+v", got, evidence, tc.detail, tc.want)
			}
		})
	}
}
