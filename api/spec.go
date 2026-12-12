// Package openapispec embeds the authoritative REST contract without a
// generated or separately maintained copy.
package openapispec

import _ "embed"

//go:embed openapi.yaml
var document string

// Document returns the immutable embedded specification.
func Document() string { return document }
