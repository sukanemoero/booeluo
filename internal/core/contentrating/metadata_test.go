package contentrating

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestMetadataProjection(t *testing.T) {
	const high = `{"rating":"questionable","analysis_state":"succeeded","detail_state":"succeeded","schema_version":1`
	for _, tc := range []struct {
		name, raw string
		want      []string
	}{
		{"legacy", high + `}`, nil},
		{"sorted", high + `,"categories":["sexual_suggestiveness","nudity"]}`, []string{"nudity", "sexual_suggestiveness"}},
		{"duplicates", high + `,"categories":["nudity","nudity"]}`, nil},
		{"unknown", high + `,"categories":["ecchi"]}`, nil},
		{"malformed", high + `,"categories":"nudity"}`, nil},
		{"suppressed", high + `,"categories":[]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := ReadMetadata([]byte(tc.raw))
			if !m.Valid() || !m.HasDetails() || m.Rating != "questionable" || !slices.Equal(m.Categories, tc.want) {
				t.Fatalf("metadata: %+v", m)
			}
			b, err := json.Marshal(m)
			if err != nil || ReadSummary(b) != m.Summary {
				t.Fatalf("legacy summary compatibility: %s %v", b, err)
			}
			if got := ReadMetadata(b); got.Summary != m.Summary || !slices.Equal(got.Categories, m.Categories) {
				t.Fatalf("round trip: %+v", got)
			}
		})
	}
	for _, raw := range []string{
		`{"rating":"general","categories":[]}`,
		`{"rating":"sensitive","categories":[]}`,
		`{"rating":"explicit","categories":[]}`,
		`{"rating":"unknown","categories":[]}`,
	} {
		s, _ := Decode([]byte(raw))
		m := NewMetadata(s, []string{"nudity"})
		if !m.Valid() || len(m.Categories) != 0 || m.Summary != s {
			t.Fatalf("unexpected categories for %s: %+v", raw, m)
		}
	}
	if m := ReadMetadata([]byte(`{"rating":"unknown","categories":["nudity"]}`)); m.Summary != Default() || len(m.Categories) != 0 {
		t.Fatalf("invalid metadata not reduced to display default: %+v", m)
	}
}

func TestMetadataConstructorDoesNotAliasInput(t *testing.T) {
	s, _ := Decode([]byte(`{"rating":"explicit","categories":["nudity"]}`))
	in := []string{"nudity"}
	m := NewMetadata(s, in)
	in[0] = "unknown"
	if !m.Valid() || !slices.Equal(m.Categories, []string{"nudity"}) {
		t.Fatalf("aliased metadata: %+v", m)
	}
	m.Categories = []string{"unknown"}
	if m.Valid() {
		t.Fatal("accepted invalid category at projection boundary")
	}
}
