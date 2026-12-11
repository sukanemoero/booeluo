package providerstep

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEffectiveCompletionLimitTelemetry(t *testing.T) {
	input := map[string]any{"images": 1}
	for _, class := range []string{"vision.image_json", "vision.content_rating", "detection.image_json", "comparison.two_images_json"} {
		got := inputSummaryWithCompletionLimit(input, `{"max_tokens":8192}`, class)
		var m map[string]int
		if json.Unmarshal(got, &m) != nil || m["images"] != 1 || m["profile_max_tokens"] != 8192 || len(input) != 1 {
			t.Fatalf("class %s summary %s input %+v", class, got, input)
		}
	}
	for _, p := range []string{"", `{"max_tokens":0}`, `{"max_tokens":-1}`, `{"max_tokens":"auto"}`, `{"max_tokens":99999999}`} {
		if got := inputSummaryWithCompletionLimit(input, p, "vision.image_json"); string(got) != `{"images":1}` {
			t.Fatalf("invalid bound was emitted: %s", got)
		}
	}
	if got := inputSummaryWithCompletionLimit(input, `{"max_tokens":8192}`, "embedding.image"); string(got) != `{"images":1}` {
		t.Fatalf("unexpected telemetry %s", got)
	}
	big := map[string]any{"note": strings.Repeat("x", 1536)}
	if got := inputSummaryWithCompletionLimit(big, `{"max_tokens":8192}`, "vision.image_json"); strings.Contains(string(got), "profile_max_tokens") {
		t.Fatal("telemetry exceeded safe size")
	}
}
