package config

import (
	"strings"
	"testing"
	"time"
)

func TestS5DefaultsAutomatic(t *testing.T) {
	cfg, err := loadRole(t, RoleAPI, validYAML, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Writeback.Mode != "" || !cfg.Writeback.Enabled() || !cfg.Writeback.IsProduction() || cfg.Lifecycle.Enabled ||
		cfg.NeedsBooruForS5() {
		t.Fatalf("writeback must inherit enabled; lifecycle stays off: %+v %+v", cfg.Writeback, cfg.Lifecycle)
	}
	if th := cfg.Lifecycle.Thresholds; th.Missing != 3 || th.Unknown != 3 || th.DeletionPending != 2 || cfg.Lifecycle.Interval != 10*time.Minute {
		t.Fatalf("lifecycle defaults %+v", cfg.Lifecycle)
	}
	// Roles that do not host S5 never keep the sections.
	other, err := loadRole(t, RoleOutbox, validYAML+"writeback:\n  mode: dry_run\nlifecycle:\n  enabled: true\n", nil)
	if err != nil || other.Writeback.Mode != "" || other.Lifecycle.Enabled {
		t.Fatalf("outbox kept S5 sections: %v %+v", err, other)
	}
}

func TestS5Validation(t *testing.T) {
	for name, tc := range map[string]struct{ yaml, want string }{
		"unknown mode":         {"writeback:\n  mode: always\n", "writeback.mode"},
		"conflicting seed":     {"writeback:\n  mode: off\n  enabled: true\n", "contradicts"},
		"unguarded needs prod": {"writeback:\n  mode: review\n  allow_unguarded_reviewed_send: true\n", "allow_unguarded_reviewed_send"},
		"single 404":           {"lifecycle:\n  thresholds:\n    missing: 1\n", "a single 404 never changes"},
		"unknown once":         {"lifecycle:\n  thresholds:\n    unknown: 1\n", "a single 404 never changes"},
		"interval":             {"lifecycle:\n  interval: 5s\n", "lifecycle.interval"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadRole(t, RoleAPI, validYAML+tc.yaml, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v", err)
			}
		})
	}
	cfg, err := loadRole(t, RoleAPI, validYAML+"writeback:\n  mode: guarded_auto\n  production: false\n", nil)
	if err != nil || cfg.Writeback.IsProduction() || !cfg.Writeback.Enabled() {
		t.Fatalf("disposable guarded_auto: %v", err)
	}
}

func TestWritebackBooruDependencyWithAI(t *testing.T) {
	enabled := true
	cfg := Config{BooruConfigured: true}
	cfg.Providers.Enabled = &enabled
	cfg.Providers.ConfigFile = "/etc/booeluo/providers.yaml"
	if !cfg.NeedsBooruForS5() {
		t.Fatal("AI writeback must load Booru")
	}
	enabled = false
	if cfg.NeedsBooruForS5() {
		t.Fatal("AI-off API must not require the Booru key solely for writeback")
	}
	cfg.Lifecycle.Enabled = true
	if !cfg.NeedsBooruForS5() {
		t.Fatal("watchdog must load Booru")
	}
}
