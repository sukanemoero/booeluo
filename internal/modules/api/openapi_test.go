package api

import (
	"os"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The OpenAPI document parses and describes exactly the registered routes,
// with matching security (none for health, bearer otherwise).
func TestOpenAPICoversRoutes(t *testing.T) {
	raw, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		OpenAPI  string                               `yaml:"openapi"`
		Security []map[string][]string                `yaml:"security"`
		Paths    map[string]map[string]map[string]any `yaml:"paths"`
	}
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("parse openapi.yaml: %v", err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.") || len(doc.Security) != 2 ||
		doc.Security[0]["bearerAuth"] == nil || doc.Security[1]["sessionCookie"] == nil {
		t.Fatalf("openapi %q security %v", doc.OpenAPI, doc.Security)
	}
	var documented []string
	for path, ops := range doc.Paths {
		for method := range ops {
			documented = append(documented, strings.ToUpper(method)+" "+path)
		}
	}
	var registered []string
	for _, r := range Routes() {
		key := r.Method + " " + r.Pattern
		registered = append(registered, key)
		op, ok := doc.Paths[r.Pattern][strings.ToLower(r.Method)]
		if !ok {
			t.Errorf("route %s is not documented", key)
			continue
		}
		sec, hasSec := op["security"]
		public := hasSec && len(sec.([]any)) == 0
		if public != (r.Auth == "none") {
			t.Errorf("%s: documented public=%v, route auth %s", key, public, r.Auth)
		}
		resp, _ := op["responses"].(map[string]any)
		if r.Auth != "none" {
			if _, ok := resp["401"]; !ok {
				t.Errorf("%s: 401 not documented", key)
			}
		}
		if r.Auth == "admin" {
			if _, ok := resp["403"]; !ok {
				t.Errorf("%s: 403 not documented", key)
			}
		}
	}
	sort.Strings(documented)
	sort.Strings(registered)
	if strings.Join(documented, "\n") != strings.Join(registered, "\n") {
		t.Errorf("documented operations:\n%s\nregistered routes:\n%s", strings.Join(documented, "\n"), strings.Join(registered, "\n"))
	}
}
