package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/modules/aiwire"
)

// copyTemplate copies a shipped provider template into an empty temporary
// directory (which is then also its secrets directory).
func copyTemplate(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "config", name))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "providers.yaml")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// -print-plan and -check with a version-2 provider file: the plan needs no
// key, the check reads only the key of the vision connection, and neither
// prints a key, a key path or the endpoint.
func TestToolingVersion2ProviderFile(t *testing.T) {
	const key = "test-key-not-a-secret"
	p := copyTemplate(t, "providers.example.yaml")
	dir := filepath.Dir(p)

	var out, errb bytes.Buffer
	if code := run([]string{"-provider-config", p, "-print-plan"}, &out, &errb); code != 0 {
		t.Fatalf("-print-plan without a key: exit %d: %s", code, errb.String())
	}
	var plan map[string]any
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil || plan["model"] != "qwen/qwen4-35b-a3b" {
		t.Fatalf("plan %v %v", plan, err)
	}

	out.Reset()
	code := run([]string{"-provider-config", p, "-check"}, &out, &errb)
	if code != 1 || out.Len() != 0 || !strings.Contains(errb.String(), "connections.openrouter.api_key_file") {
		t.Fatalf("-check without the key: exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	if strings.Contains(errb.String(), dir) || strings.Contains(errb.String(), "openrouter_api_key") {
		t.Errorf("-check names the key path: %s", errb.String())
	}

	if err := os.WriteFile(filepath.Join(dir, "openrouter_api_key"), []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errb.Reset()
	if code := run([]string{"-provider-config", p, "-check"}, &out, &errb); code != 0 {
		t.Fatalf("-check with the key: exit %d: %s", code, errb.String())
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	pinned, err := aiwire.PinnedProfiles()
	if err != nil {
		t.Fatal(err)
	}
	if got["ok"] != true || got["profile_id"] != jobs.P2VisionProfileID || got["connection"] != "openrouter" ||
		got["profile_fingerprint"] != fmt.Sprintf("%x", pinned[0].Fingerprint()) {
		t.Errorf("-check output %v", got)
	}
	for _, leak := range []string{key, dir, "openrouter_api_key", "https://", "openrouter.ai"} {
		if strings.Contains(out.String(), leak) || strings.Contains(errb.String(), leak) {
			t.Errorf("-check prints %q: %s %s", leak, out.String(), errb.String())
		}
	}

	// A self-hosted connection (auth: none) needs no key at all.
	local := copyTemplate(t, "providers.selfhosted.example.yaml")
	out.Reset()
	errb.Reset()
	if code := run([]string{"-provider-config", local, "-check"}, &out, &errb); code != 0 {
		t.Fatalf("-check of the self-hosted template: exit %d: %s", code, errb.String())
	}
	got = map[string]any{}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got["profile_id"] != "local-qwen25vl-vision-v1" || got["connection"] != "local" {
		t.Errorf("self-hosted -check output %v %v", got, err)
	}
}

// A provider file that binds no vision profile is a clear error of this
// role's tools.
func TestToolingWithoutVisionProfile(t *testing.T) {
	y := `version: 2
budget:
  accounts:
    default: {cap_usd: "1.00"}
connections:
  openrouter:
    dialect: openrouter
    target: openrouter
    base_url: https://openrouter.ai/api/v1
    auth: api_key
    api_key_file: openrouter_api_key
    budget_account: default
    billing: reported
profiles:
  rerank:
    id: or-nemotron-rerank-text-v1
    connection: openrouter
    model: nvidia/nemotron-3.5-rerank-8b:free
    routing: {only: [nvidia]}
`
	p := filepath.Join(t.TempDir(), "providers.yaml")
	if err := os.WriteFile(p, []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"-print-plan", "-check"} {
		var out, errb bytes.Buffer
		code := run([]string{"-provider-config", p, flag}, &out, &errb)
		if code != 1 || out.Len() != 0 || !strings.Contains(errb.String(), "profiles.vision") || strings.Contains(errb.String(), "<nil>") {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", flag, code, out.String(), errb.String())
		}
	}
}
