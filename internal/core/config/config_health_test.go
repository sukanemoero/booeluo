package config

import (
	"strings"
	"testing"
	"time"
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
	// The api (own listener) neither validates nor exposes the listener
	// address but keeps the heartbeat settings; migrate (one-shot) gets a
	// zero section.
	cfg, err = loadRole(t, RoleAPI, validYAML+"health:\n  listen_address: 0.0.0.0:1\n", nil)
	if err != nil {
		t.Fatalf("api: %v", err)
	}
	if want := (HealthConfig{HeartbeatInterval: 10 * time.Second, StaleAfter: 30 * time.Second, Retention: 24 * time.Hour}); cfg.Health != want {
		t.Errorf("api: health = %+v, want %+v", cfg.Health, want)
	}
	cfg, err = loadRole(t, RoleMigrate, validYAML+"health:\n  listen_address: 0.0.0.0:1\n  heartbeat_interval: 1ms\n", nil)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if cfg.Health != (HealthConfig{}) {
		t.Errorf("migrate: health = %+v, want zero", cfg.Health)
	}
}

func TestHeartbeatConfig(t *testing.T) {
	roles := []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding}
	// Defaults: 10s interval, stale after 3 x interval, 24h retention, no label.
	for _, role := range roles {
		cfg, err := loadRole(t, role, validYAML, nil)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		h := cfg.Health
		if h.HeartbeatInterval != 10*time.Second || h.StaleAfter != 30*time.Second || h.Retention != 24*time.Hour || h.InstanceLabel != "" {
			t.Fatalf("%s: defaults = %+v", role, h)
		}
	}
	// The derived stale_after follows the interval (also from the environment).
	cfg, err := loadRole(t, RoleOutbox, validYAML, fakeEnv{"BOOELUO_HEALTH_HEARTBEAT_INTERVAL": "20s"})
	if err != nil || cfg.Health.StaleAfter != time.Minute {
		t.Fatalf("derived stale_after: %v %+v", err, cfg)
	}
	// YAML, then the environment wins.
	section := validYAML + "health:\n  heartbeat_interval: 5s\n  stale_after: 15s\n  retention: 2h\n  instance_label: blue-1\n"
	cfg, err = loadRole(t, RoleAPI, section, nil)
	if err != nil || cfg.Health.HeartbeatInterval != 5*time.Second || cfg.Health.StaleAfter != 15*time.Second ||
		cfg.Health.Retention != 2*time.Hour || cfg.Health.InstanceLabel != "blue-1" {
		t.Fatalf("yaml: %v %+v", err, cfg)
	}
	cfg, err = loadRole(t, RoleWorkerEmbedding, section, fakeEnv{"BOOELUO_HEALTH_HEARTBEAT_INTERVAL": "2s",
		"BOOELUO_HEALTH_STALE_AFTER": "4s", "BOOELUO_HEALTH_RETENTION": "10m", "BOOELUO_HEALTH_INSTANCE_LABEL": "worker.a_2"})
	if err != nil || cfg.Health.HeartbeatInterval != 2*time.Second || cfg.Health.StaleAfter != 4*time.Second ||
		cfg.Health.Retention != 10*time.Minute || cfg.Health.InstanceLabel != "worker.a_2" {
		t.Fatalf("env: %v %+v", err, cfg)
	}
	// Bounds and relations.
	for name, env := range map[string]fakeEnv{
		"interval too short":       {"BOOELUO_HEALTH_HEARTBEAT_INTERVAL": "500ms"},
		"interval too long":        {"BOOELUO_HEALTH_HEARTBEAT_INTERVAL": "6m"},
		"stale below 2x interval":  {"BOOELUO_HEALTH_HEARTBEAT_INTERVAL": "10s", "BOOELUO_HEALTH_STALE_AFTER": "19s"},
		"stale too long":           {"BOOELUO_HEALTH_STALE_AFTER": "61m", "BOOELUO_HEALTH_RETENTION": "720h"},
		"retention too short":      {"BOOELUO_HEALTH_RETENTION": "9m"},
		"retention too long":       {"BOOELUO_HEALTH_RETENTION": "721h"},
		"retention below 2x stale": {"BOOELUO_HEALTH_STALE_AFTER": "50m", "BOOELUO_HEALTH_RETENTION": "99m"},
		"label with space":         {"BOOELUO_HEALTH_INSTANCE_LABEL": "a b"},
		"label leading dot":        {"BOOELUO_HEALTH_INSTANCE_LABEL": ".a"},
		"label too long":           {"BOOELUO_HEALTH_INSTANCE_LABEL": strings.Repeat("a", 64)},
		"label slash":              {"BOOELUO_HEALTH_INSTANCE_LABEL": "a/b"},
		"interval not a duration":  {"BOOELUO_HEALTH_HEARTBEAT_INTERVAL": "10"},
		"empty label variable":     {"BOOELUO_HEALTH_INSTANCE_LABEL": ""},
	} {
		for _, role := range roles {
			_, err := loadRole(t, role, validYAML, env)
			if err == nil || !strings.Contains(err.Error(), "HEALTH") && !strings.Contains(err.Error(), "health.") {
				t.Errorf("%s (%s): err = %v", name, role, err)
			}
		}
	}
}
