package providers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/sukanemoero/booeluo/internal/core/provider"
)

const (
	VisionAnalysisV3  = "v3"
	VisionPromptV3ID  = "booeluo-vision-v3"
	MaxVisionV3Tokens = 8192
	// Conservative schema + instructions allowance; measure on approved
	// fixtures. The completion reservation uses the configured maximum.
	visionV3PromptOverheadTokens = 12000
)

func visionV3Prompt() string {
	return strings.Replace(visionV2SystemPrompt, VisionPromptV2ID, VisionPromptV3ID, 1) +
		" Additionally return subject_analysis. Describe at most eight distinguishable visible subjects (people, fictional characters, animals, objects, other). " +
		" Use local IDs s1 through s8; they never identify people, characters, or entities outside this image. " +
		" Keep each subject's appearance, clothing, actions, expression and associated objects separate. Return each of these five dimensions exactly once per subject using the same facet states. " +
		" Attribute a feature only to the subject for which it is visible. Do not copy image-level attributes to all subjects. Unknown/occluded features are unknown, not absent. " +
		" Localize each subject with [left,top,right,bottom] integers normalized to 0..1000 on the supplied whole image, or [] if uncertain. Never invent a box. " +
		" Coverage is none for no visible subjects, unknown for uncertainty, partial when crowded/truncated, visible for a bounded attempt to describe all distinguishable subjects. " +
		" Relationships refer only to two distinct listed local IDs and visible interactions or positions; omit uncertain relationships. No identity, sensitive trait, inner mental state, or off-image fact inference. " +
		" Return empty arrays when no reliable subject or relationship is available. Subject features remain unverified local observations, not identity or writeback tags."
}

func visionV3Schema() map[string]any {
	schema := visionV2Schema()
	props := schema["properties"].(map[string]any)
	facet := strictObject([]string{"dimension", "state", "tags"}, map[string]any{
		"dimension": enumString(provider.SubjectDimensions), "state": enumString(provider.UnderstandingFacetStates), "tags": boundedTagArray(0, provider.MaxSubjectFacetTags),
	})
	subject := strictObject([]string{"id", "kind", "box", "facets"}, map[string]any{
		"id": enumString(provider.SubjectIDs()), "kind": enumString(provider.SubjectKinds),
		// A length of 1..3 is refused locally. Use a simple schema supported
		// by the same structured-output adapters as v2.
		"box":    map[string]any{"type": "array", "minItems": 0, "maxItems": 4, "items": map[string]any{"type": "integer", "minimum": 0, "maximum": provider.SubjectCoordinateScale}},
		"facets": map[string]any{"type": "array", "minItems": len(provider.SubjectDimensions), "maxItems": len(provider.SubjectDimensions), "items": facet},
	})
	relation := strictObject([]string{"from", "to", "kind"}, map[string]any{"from": enumString(provider.SubjectIDs()), "to": enumString(provider.SubjectIDs()), "kind": enumString(provider.SubjectRelationKinds)})
	props["subject_analysis"] = strictObject([]string{"coverage", "subjects", "relations"}, map[string]any{
		"coverage":  enumString(provider.SubjectCoverage),
		"subjects":  map[string]any{"type": "array", "minItems": 0, "maxItems": provider.MaxLocalSubjects, "items": subject},
		"relations": map[string]any{"type": "array", "minItems": 0, "maxItems": provider.MaxSubjectRelations, "items": relation},
	})
	schema["required"] = append(append([]string{}, schema["required"].([]string)...), "subject_analysis")
	return schema
}

func decodeSubjectAnalysis(raw json.RawMessage) (*provider.SubjectAnalysis, error) {
	var a *provider.SubjectAnalysis
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil || a == nil || dec.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("missing or invalid subject analysis")
	}
	out, err := provider.NormalizeSubjectAnalysis(*a)
	if err != nil {
		return nil, err
	}
	return &out, nil
}
