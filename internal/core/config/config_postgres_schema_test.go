package config

import (
	"strings"
	"testing"
)

func TestValidPostgresSchema(t *testing.T) {
	good := []string{"public", "booeluo", "booeluo_staging", "_private", "env2", "a", strings.Repeat("s", 63), "pg", "pgx_env", "information"}
	for _, s := range good {
		if err := ValidPostgresSchema(s); err != nil {
			t.Errorf("ValidPostgresSchema(%q) = %v, want nil", s, err)
		}
	}
	bad := []string{
		"", " ", "Public", "BOOELUO", "1env", "env-staging", "env.staging", "env staging", `env"x`,
		"env;drop", "ümlaut", "env\x00", "env\n", strings.Repeat("s", 64),
		"pg_catalog", "pg_toast", "pg_temp", "pg_", "pg_custom", "information_schema",
	}
	for _, s := range bad {
		if err := ValidPostgresSchema(s); err == nil {
			t.Errorf("ValidPostgresSchema(%q) = nil, want an error", s)
		}
	}
}

func TestPostgresSchemaDefault(t *testing.T) {
	cfg, err := load(t, baseFS(validYAML), fakeEnv{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Postgres.Schema != "public" || DefaultPostgresSchema != "public" {
		t.Fatalf("schema = %q, want public", cfg.Postgres.Schema)
	}
}

func TestPostgresSchemaFileAndEnv(t *testing.T) {
	yaml := strings.Replace(validYAML, "  user: booeluo_processing\n", "  user: booeluo_processing\n  schema: booeluo_dev\n", 1)
	cfg, err := load(t, baseFS(yaml), fakeEnv{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Postgres.Schema != "booeluo_dev" {
		t.Fatalf("schema from file = %q", cfg.Postgres.Schema)
	}
	// The environment overrides the file.
	cfg, err = load(t, baseFS(yaml), fakeEnv{"BOOELUO_POSTGRES_SCHEMA": "booeluo_staging"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Postgres.Schema != "booeluo_staging" {
		t.Fatalf("schema from env = %q", cfg.Postgres.Schema)
	}
	// Set but empty is rejected like every other variable.
	if _, err := load(t, baseFS(yaml), fakeEnv{"BOOELUO_POSTGRES_SCHEMA": ""}); err == nil ||
		!strings.Contains(err.Error(), "BOOELUO_POSTGRES_SCHEMA is set but empty") {
		t.Fatalf("empty env: %v", err)
	}
}

func TestPostgresSchemaInvalid(t *testing.T) {
	for _, s := range []string{"Booeluo", "pg_catalog", "information_schema", `x"; DROP SCHEMA public; --`, "a-b"} {
		_, err := load(t, baseFS(validYAML), fakeEnv{"BOOELUO_POSTGRES_SCHEMA": s})
		if err == nil || !strings.Contains(err.Error(), "postgres.schema") {
			t.Errorf("schema %q: err = %v, want a postgres.schema error", s, err)
		}
	}
	yaml := strings.Replace(validYAML, "  user: booeluo_processing\n", "  user: booeluo_processing\n  schema: \"\"\n", 1)
	if _, err := load(t, baseFS(yaml), fakeEnv{}); err == nil || !strings.Contains(err.Error(), "postgres.schema") {
		t.Errorf("empty schema in file: %v", err)
	}
}

// Every role uses PostgreSQL, so every role validates the schema.
func TestPostgresSchemaValidatedForEveryPostgresRole(t *testing.T) {
	for _, r := range []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate} {
		if !r.Requires(DependencyPostgres) {
			t.Fatalf("role %s no longer requires PostgreSQL: add a test that it ignores postgres.schema", r)
		}
		files := baseFS(validYAML)
		_, err := Load(LoadOptions{Role: r, Path: "/etc/booeluo/config.yaml",
			LookupEnv: fakeEnv{"BOOELUO_POSTGRES_SCHEMA": "pg_catalog"}.lookup, ReadFile: files.read})
		if err == nil || !strings.Contains(err.Error(), "postgres.schema") {
			t.Errorf("role %s: err = %v", r, err)
		}
		cfg, err := Load(LoadOptions{Role: r, Path: "/etc/booeluo/config.yaml",
			LookupEnv: fakeEnv{"BOOELUO_POSTGRES_SCHEMA": "env_b"}.lookup, ReadFile: files.read})
		if err != nil {
			t.Fatalf("role %s: %v", r, err)
		}
		if cfg.Postgres.Schema != "env_b" {
			t.Errorf("role %s: schema = %q", r, cfg.Postgres.Schema)
		}
	}
}
