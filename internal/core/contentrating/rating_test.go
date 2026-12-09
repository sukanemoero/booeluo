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
