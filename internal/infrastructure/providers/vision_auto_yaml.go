package providers

import (
	"errors"

	"go.yaml.in/yaml/v3"
)

// normalizeVisionAuto accepts the literal `auto` in the version-2 Vision
// profile without changing VisionConfig.MaxTokens (the effective integer
// used by request bodies, budget reservation and profile fingerprints).
// Keep the normal strict decoder: custom unmarshalling of an embedded
// VisionConfig would bypass KnownFields for the enclosing profile.
// Only this direct scalar is rewritten; the source file is never changed.
func normalizeVisionAuto(raw []byte) ([]byte, bool, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, false, sanitizeYAMLError(err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return raw, false, nil
	}
	v := visionMappingValue(visionMappingValue(doc.Content[0], "profiles"), "vision")
	n := visionMappingValue(v, "max_tokens")
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!str" || n.Value != "auto" {
		return raw, false, nil
	}
	// An anchor could be referenced from unrelated configuration fields.
	// Require the operator to write auto directly, not via an alias/merge.
	if n.Anchor != "" || (v != nil && v.Anchor != "") {
		return nil, false, errors.New("profiles.vision.max_tokens: auto must be a direct, unanchored scalar")
	}
	n.Tag, n.Value, n.Style = "!!int", "0", 0
	b, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, false, errors.New("profiles.vision.max_tokens: could not normalize auto")
	}
	return b, true, nil
}

func visionMappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind == yaml.ScalarNode && k.Tag == "!!str" && k.Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
