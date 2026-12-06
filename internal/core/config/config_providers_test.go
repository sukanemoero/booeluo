package config

import (
	"strings"
	"testing"
)

const providersBlock = `providers:
  config_file: /etc/booeluo/providers.yaml
  artifact_root: /var/lib/booeluo/artifacts
  ledger:
    script: /opt/booeluo-budget/ledger.py
`

func TestProvidersAndVisionRole(t *testing.T) {
	if !RoleWorkerVision.Valid() || !RoleWorkerVision.Requires(DependencyNATS) || RoleWorkerVision.Requires(DependencyBooru) ||
		!RoleWorkerVision.usesHealthListener() {
		t.Fatal("worker-vision role")
	}
	cfg, err := loadIngestion(RoleWorkerVision, ingestionBase+providersBlock, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.ProvidersEnabled() || cfg.Providers.Ledger.Phase != "smoke" || cfg.Providers.Ledger.Python != "python3" ||
		cfg.Vision.Worker.HandlerTimeout == 0 || cfg.Attributes.Worker.HandlerTimeout != 0 {
		t.Fatalf("%+v %+v", cfg.Providers, cfg.Vision)
	}
	// worker-vision requires the provider file and an artifact root.
	if _, err := loadIngestion(RoleWorkerVision, ingestionBase, nil); err == nil || !strings.Contains(err.Error(), "providers.config_file is required") {
		t.Fatalf("missing config_file: %v", err)
	}
	noRoot := strings.Replace(providersBlock, "  artifact_root: /var/lib/booeluo/artifacts\n", "", 1)
	if _, err := loadIngestion(RoleWorkerVision, ingestionBase+noRoot, nil); err == nil || !strings.Contains(err.Error(), "artifact_root") {
		t.Fatalf("missing artifact_root: %v", err)
	}
	for name, mut := range map[string]string{
		"relative file": strings.Replace(providersBlock, "/etc/booeluo/providers.yaml", "providers.yaml", 1),
		"no script":     strings.Replace(providersBlock, "    script: /opt/booeluo-budget/ledger.py\n", "", 1),
		"bad phase":     providersBlock + "    phase: live\n",
	} {
		if _, err := loadIngestion(RoleWorkerVision, ingestionBase+mut, nil); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// Optional for the API; dropped for roles that do not use it.
	if cfg, err := loadIngestion(RoleAPI, ingestionBase, nil); err != nil || cfg.ProvidersEnabled() {
		t.Fatalf("api without providers: %v", err)
	}
	if cfg, err := loadIngestion(RoleCoordinator, ingestionBase+providersBlock, nil); err != nil || cfg.ProvidersEnabled() {
		t.Fatalf("coordinator keeps providers: %v", err)
	}
	env := fakeEnv{"BOOELUO_PROVIDERS_LEDGER_DIR": "/tmp/ledger-test"}
	if cfg, err := loadIngestion(RoleWorkerEmbedding, ingestionBase+providersBlock, env); err != nil || cfg.Providers.Ledger.Dir != "/tmp/ledger-test" {
		t.Fatalf("env ledger dir: %v", err)
	}
}
