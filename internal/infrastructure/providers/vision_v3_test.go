package providers

import (
	"encoding/json"
	"testing"
)

func TestVisionV3SchemaIndependentAndStrict(t *testing.T) {
	before, _ := json.Marshal(visionV2Schema())
	schema := visionV3Schema()
	after, _ := json.Marshal(visionV2Schema())
	if string(before) != string(after) {
		t.Fatal("v2 schema changed")
	}
	if _, ok := schema["properties"].(map[string]any)["subject_analysis"]; !ok {
		t.Fatal("missing subject schema")
	}
	for _, raw := range []string{`null`, `{}`, `{"coverage":"none","subjects":[],"relations":[],"extra":true}`, `{"coverage":"none","subjects":[],"relations":[]} {}`} {
		if _, err := decodeSubjectAnalysis(json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err := decodeSubjectAnalysis(json.RawMessage(`{"coverage":"none","subjects":[],"relations":[]}`)); err != nil {
		t.Fatal(err)
	}
}
