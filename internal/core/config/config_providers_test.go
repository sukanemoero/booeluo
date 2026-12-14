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
	if _, err := loadIngestion(RoleWorkerVision, ingestionBase, nil); err == nil || !strings.Contains(err.Error(), "set providers.config_file") {
		t.Fatalf("missing config_file: %v", err)
	}
	noRoot := strings.Replace(providersBlock, "  artifact_root: /var/lib/booeluo/artifacts\n", "", 1)
	if _, err := loadIngestion(RoleWorkerVision, ingestionBase+noRoot, nil); err == nil || !strings.Contains(err.Error(), "artifact_root") {
		t.Fatalf("missing artifact_root: %v", err)
	}
	for name, mut := range map[string]string{
		"relative file": strings.Replace(providersBlock, "/etc/booeluo/providers.yaml", "providers.yaml", 1),
		"relative dir":  providersBlock + "  secrets_dir: secrets/ai\n",
		"enabled alone": "providers:\n  enabled: true\n  artifact_root: /var/lib/booeluo/artifacts\n",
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
	// The ledger script is not required here: a version-2 provider file
	// uses the native ledger (the provider wiring checks the combination).
	noScript := strings.Replace(providersBlock, "  ledger:\n    script: /opt/booeluo-budget/ledger.py\n", "", 1)
	if _, err := loadIngestion(RoleWorkerVision, ingestionBase+noScript, nil); err != nil {
		t.Fatalf("without ledger script: %v", err)
	}
	// The global switch: false keeps the file but disables AI; the
	// environment can set it; migrate reads the section too.
	off := providersBlock + "  enabled: false\n"
	if cfg, err := loadIngestion(RoleAPI, ingestionBase+off, nil); err != nil || cfg.ProvidersEnabled() {
		t.Fatalf("enabled false: %v", err)
	}
	if _, err := loadIngestion(RoleWorkerVision, ingestionBase+off, nil); err == nil {
		t.Fatal("worker-vision must refuse to start with AI disabled")
	}
	if cfg, err := loadIngestion(RoleAPI, ingestionBase+off, fakeEnv{"BOOELUO_PROVIDERS_ENABLED": "true",
		"BOOELUO_PROVIDERS_SECRETS_DIR": "/run/secrets/ai"}); err != nil || !cfg.ProvidersEnabled() || cfg.Providers.SecretsDir != "/run/secrets/ai" {
		t.Fatalf("env switch: %v", err)
	}
	if _, err := loadIngestion(RoleAPI, ingestionBase, fakeEnv{"BOOELUO_PROVIDERS_ENABLED": "yes"}); err == nil {
		t.Fatal("a non-boolean switch must be rejected")
	}
	if cfg, err := loadIngestion(RoleMigrate, ingestionBase+providersBlock, nil); err != nil || !cfg.ProvidersEnabled() {
		t.Fatalf("migrate reads providers: %v", err)
	}
	env := fakeEnv{"BOOELUO_PROVIDERS_LEDGER_DIR": "/tmp/ledger-test"}
	if cfg, err := loadIngestion(RoleWorkerEmbedding, ingestionBase+providersBlock, env); err != nil || cfg.Providers.Ledger.Dir != "/tmp/ledger-test" {
		t.Fatalf("env ledger dir: %v", err)
	}
}

// Match the managed Compose overlay: the empty values must clear YAML
// defaults rather than silently retaining a legacy file or master key.
func TestManagedProviderOptionalPathOverrides(t *testing.T) {
	yaml := ingestionBase + `providers:
  config_file: /etc/booeluo/legacy-providers.yaml
  artifact_root: /var/lib/booeluo/artifacts
  managed:
    credential_key_file: /run/secrets/old-master.key
`
	for _, role := range []Role{RoleMigrate, RoleAPI, RoleWorkerVision, RoleWorkerEmbedding} {
		t.Run(string(role), func(t *testing.T) {
			env := fakeEnv{
				"BOOELUO_PROVIDERS_ENABLED": "true",
				"BOOELUO_PROVIDERS_MANAGED_ENABLED": "true",
				"BOOELUO_PROVIDERS_CONFIG_FILE": "",
				"BOOELUO_PROVIDERS_MANAGED_CREDENTIAL_KEY_FILE": "",
			}
			cfg, err := loadIngestion(role, yaml, env)
			if err != nil {
				t.Fatalf("managed empty-path overrides: %v", err)
			}
			if !cfg.ProvidersEnabled() || !cfg.Providers.Managed.Enabled ||
				cfg.Providers.ConfigFile != "" || cfg.Providers.Managed.CredentialKeyFile != "" {
				t.Fatal("managed optional paths were not cleared")
			}
			env["BOOELUO_PROVIDERS_MANAGED_CREDENTIAL_KEY_FILE"] = "/run/secrets/ai-managed/master.key"
			cfg, err = loadIngestion(role, yaml, env)
			if err != nil {
				t.Fatalf("managed explicit key path: %v", err)
			}
			if cfg.Providers.Managed.CredentialKeyFile != env["BOOELUO_PROVIDERS_MANAGED_CREDENTIAL_KEY_FILE"] {
				t.Fatal("nonempty key path was not preserved")
			}
		})
	}

	if _, err := loadIngestion(RoleAPI, ingestionBase+providersBlock, fakeEnv{
		"BOOELUO_PROVIDERS_CONFIG_FILE": "",
	}); err == nil || !strings.Contains(err.Error(), "BOOELUO_PROVIDERS_CONFIG_FILE is set but empty") {
		t.Fatalf("legacy empty provider path must remain invalid: %v", err)
	}
	if _, err := loadIngestion(RoleMigrate, yaml, fakeEnv{
		"BOOELUO_PROVIDERS_MANAGED_ENABLED": "true",
		"BOOELUO_PROVIDERS_CONFIG_FILE": "",
		"BOOELUO_PROVIDERS_MANAGED_CREDENTIAL_KEY_FILE": "",
		"BOOELUO_POSTGRES_HOST": "",
	}); err == nil || !strings.Contains(err.Error(), "BOOELUO_POSTGRES_HOST is set but empty") {
		t.Fatalf("unrelated empty environment variable must remain invalid: %v", err)
	}
}
