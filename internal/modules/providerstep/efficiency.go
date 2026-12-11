package providerstep

import "encoding/json"

// Record the pinned effective completion bound (not the advertised upstream
// maximum) alongside each known structured image request. This is additive
// numeric telemetry only: never change the request, cost estimate or ledger.
func inputSummaryWithCompletionLimit(input map[string]any, params, requestClass string) []byte {
	original, err := json.Marshal(input)
	if err != nil {
		return original
	}
	switch requestClass {
	case "vision.image_json", "vision.content_rating", "detection.image_json", "comparison.two_images_json":
	default:
		return original
	}
	var p struct {
		MaxTokens int `json:"max_tokens"`
	}
	if json.Unmarshal([]byte(params), &p) != nil || p.MaxTokens < 16 || p.MaxTokens > 1<<20 {
		return original
	}
	copyInput := make(map[string]any, len(input)+1)
	for k, v := range input {
		copyInput[k] = v
	}
	copyInput["profile_max_tokens"] = p.MaxTokens
	encoded, err := json.Marshal(copyInput)
	// The provider_requests input_summary database limit is 2048 bytes.
	// Use margin for PostgreSQL jsonb formatting and do not fail a call
	// because optional telemetry could exceed the existing bound.
	if err != nil || len(encoded) > 1024 {
		return original
	}
	return encoded
}
