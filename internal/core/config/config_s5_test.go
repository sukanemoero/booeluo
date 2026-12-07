package config

import (
	"strings"
	"testing"
	"time"
)

func TestS5DefaultsOff(t *testing.T) {
	cfg, err := loadRole(t, RoleAPI, validYAML, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Writeback.Mode != "off" || cfg.Writeback.Enabled() || !cfg.Writeback.IsProduction() || cfg.Lifecycle.Enabled ||
		cfg.NeedsBooruForS5() {
		t.Fatalf("writeback/lifecycle must be off by default: %+v %+v", cfg.Writeback, cfg.Lifecycle)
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
		"guarded in prod":      {"writeback:\n  mode: guarded_auto\n", "refused while writeback.production"},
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
	if err != nil || cfg.Writeback.IsProduction() || !cfg.NeedsBooruForS5() {
		t.Fatalf("disposable guarded_auto: %v", err)
	}
}
