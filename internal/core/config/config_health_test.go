package config

import (
	"strings"
	"testing"
)

func TestHealthConfig(t *testing.T) {
	// Disabled by default.
	for _, role := range []Role{RoleCoordinator, RoleOutbox, RoleWorkerEmbedding} {
		cfg, err := loadRole(t, role, validYAML, nil)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if cfg.Health.ListenAddress != "" {
			t.Fatalf("%s: default health address %q", role, cfg.Health.ListenAddress)
		}
	}
	// YAML and environment (the environment wins).
	section := validYAML + "health:\n  listen_address: 127.0.0.1:9101\n"
	cfg, err := loadRole(t, RoleOutbox, section, nil)
	if err != nil || cfg.Health.ListenAddress != "127.0.0.1:9101" {
		t.Fatalf("yaml: %v %+v", err, cfg)
	}
	cfg, err = loadRole(t, RoleWorkerEmbedding, section, fakeEnv{"BOOELUO_HEALTH_LISTEN_ADDRESS": "[::1]:9103"})
	if err != nil || cfg.Health.ListenAddress != "[::1]:9103" {
		t.Fatalf("env: %v", err)
	}
	if _, err := loadRole(t, RoleCoordinator, section, fakeEnv{"BOOELUO_HEALTH_LISTEN_ADDRESS": "localhost:9101"}); err != nil {
		t.Fatalf("localhost rejected: %v", err)
	}
	// Non-loopback or malformed addresses are rejected for the roles that use it.
	for _, bad := range []string{"0.0.0.0:9101", "10.1.2.3:9101", "example.com:9101", "127.0.0.1", "127.0.0.1:0", "[::]:9101"} {
		_, err := loadRole(t, RoleCoordinator, validYAML, fakeEnv{"BOOELUO_HEALTH_LISTEN_ADDRESS": bad})
		if err == nil || !strings.Contains(err.Error(), "health.listen_address") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	// The api (own listener) and migrate (one-shot) neither validate nor
	// expose the section.
	for _, role := range []Role{RoleAPI, RoleMigrate} {
		cfg, err := loadRole(t, role, validYAML+"health:\n  listen_address: 0.0.0.0:1\n", nil)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if cfg.Health != (HealthConfig{}) {
			t.Errorf("%s: health = %+v, want zero", role, cfg.Health)
		}
	}
}
