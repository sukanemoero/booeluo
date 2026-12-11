package contentrating

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDecode(t *testing.T) {
	tests := []struct {
		name, input, rating, state, detail string
		tags                               []string
	}{
		{"missing", `null`, "general", "failed", "not_started", nil},
		{"unknown", `{"rating":"unknown","categories":[]}`, "general", "failed", "not_started", nil},
		{"general", `{"rating":"general","categories":[]}`, "general", "succeeded", "skipped", nil},
		{"sensitive discards details", `{"rating":"sensitive","categories":["adult_content"]}`, "sensitive", "succeeded", "skipped", nil},
		{"questionable", `{"rating":"questionable","categories":["sexualized_attire","nudity"]}`, "questionable", "succeeded", "succeeded", []string{"nudity", "sexualized_attire"}},
		{"high empty detail", `{"rating":"questionable","categories":[]}`, "questionable", "succeeded", "failed", nil},
		{"explicit empty detail", `{"rating":"explicit","categories":[]}`, "explicit", "succeeded", "failed", nil},
		{"explicit invalid detail", `{"rating":"explicit","categories":["arbitrary_text"]}`, "explicit", "succeeded", "failed", nil},
		{"explicit missing detail", `{"rating":"explicit"}`, "explicit", "succeeded", "failed", nil},
		{"duplicate detail", `{"rating":"explicit","categories":["nudity","nudity"]}`, "explicit", "succeeded", "failed", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, tags := Decode(json.RawMessage(tt.input))
			if !s.Valid() || s.Rating != tt.rating || s.AnalysisState != tt.state || s.DetailState != tt.detail || !reflect.DeepEqual(tags, tt.tags) {
				t.Fatalf("summary=%+v tags=%v", s, tags)
			}
		})
	}
}

func TestSummaryProjection(t *testing.T) {
	if got := ReadSummary(nil); got != Default() {
		t.Fatal(got)
	}
	if got := ReadSummary([]byte(`{"rating":"explicit","analysis_state":"succeeded","detail_state":"succeeded","schema_version":1}`)); got.Rating != "explicit" {
		t.Fatal(got)
	}
	a, _ := Decode(json.RawMessage(`{"rating":"general","categories":[]}`))
	b, _ := Decode(json.RawMessage(`{"rating":"questionable","categories":[]}`))
	if Prefer(&a, &b).Rating != "questionable" || Prefer(&b, &a).Rating != "questionable" {
		t.Fatal("nondeterministic severity")
	}
	f, _ := Decode(nil)
	if Prefer(&a, &f).AnalysisState != "succeeded" {
		t.Fatal("failure overwrote success")
	}
}

func TestMalformedDetailDoesNotDiscardRating(t *testing.T) {
	for _, raw := range []string{
		`{"rating":"explicit","categories":{}}`,
		`{"rating":"explicit","categories":"nudity"}`,
		`{"rating":"explicit","categories":[1]}`,
		`{"rating":"explicit","categories":null}`,
	} {
		s, tags := Decode(json.RawMessage(raw))
		if !s.Valid() || s.Rating != "explicit" || s.AnalysisState != "succeeded" || s.DetailState != "failed" || tags != nil {
			t.Fatalf("rating lost: %+v tags=%v", s, tags)
		}
	}
	s, tags := Decode(json.RawMessage(`{"rating":"sensitive","categories":false}`))
	if !s.Valid() || s.Rating != "sensitive" || s.DetailState != "skipped" || tags != nil {
		t.Fatalf("low rating: %+v tags=%v", s, tags)
	}
}

func TestNormalizeResult(t *testing.T) {
	s, tags := Decode(json.RawMessage(`{"rating":"questionable","categories":["nudity"]}`))
	raw, _ := json.Marshal(s)
	for _, tc := range []struct {
		name   string
		tags   []string
		detail string
	}{
		{"valid", tags, "succeeded"},
		{"empty", []string{}, "failed"},
		{"absent", nil, "failed"},
		{"invalid", []string{"not_a_category"}, "failed"},
		{"duplicate", []string{"nudity", "nudity"}, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, detail := NormalizeResult(raw, tc.tags)
			if !got.Valid() || got.Rating != "questionable" || got.DetailState != tc.detail || (tc.detail == "failed" && detail != nil) {
				t.Fatalf("summary=%+v tags=%v", got, detail)
			}
		})
	}
	if got, detail := NormalizeResult([]byte(`{`), tags); !got.Valid() || got.AnalysisState != "failed" || detail != nil {
		t.Fatalf("malformed provider result: %+v %v", got, detail)
	}
	low, _ := Decode(json.RawMessage(`{"rating":"general"}`))
	lowRaw, _ := json.Marshal(low)
	if got, detail := NormalizeResult(lowRaw, tags); got != low || detail != nil {
		t.Fatalf("low rating accepted detail: %+v %v", got, detail)
	}
}
