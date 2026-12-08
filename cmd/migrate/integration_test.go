package main

// Integration test of the migrate command against a real PostgreSQL. Skipped
// unless BOOELUO_TEST_POSTGRES_DSN is set (see `make test-integration`).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestIntegrationMigrateCreateSchema(t *testing.T) {
	dsn := os.Getenv("BOOELUO_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("BOOELUO_TEST_POSTGRES_DSN is not set; skipping PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cc, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	// Registered before the schema drop, so it runs after it.
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	var b [6]byte
	_, _ = rand.Read(b[:])
	schema := "itm_" + hex.EncodeToString(b[:])
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})
	exists := func() bool {
		var ok bool
		if err := admin.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)", schema).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}

	dir := t.TempDir()
	pw := filepath.Join(dir, "pg")
	if err := os.WriteFile(pw, []byte(cc.Password+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sslmode := "disable"
	if cc.TLSConfig != nil {
		sslmode = "prefer"
	}
	cfg := filepath.Join(dir, "config.yaml")
	yaml := fmt.Sprintf("log:\n  level: warn\npostgres:\n  host: %s\n  port: %d\n  database: %s\n  user: %s\n  schema: %s\n  sslmode: %s\n  max_conns: 2\n  password_file: %s\n",
		cc.Host, cc.Port, cc.Database, cc.User, schema, sslmode, pw)
	if err := os.WriteFile(cfg, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOOELUO_CONFIG", "")
	t.Setenv("BOOELUO_POSTGRES_SCHEMA", "")
	os.Unsetenv("BOOELUO_POSTGRES_SCHEMA")

	steps := []struct {
		args   []string
		want   int
		exists bool
	}{
		{[]string{"-verify"}, 1, false}, // missing schema: not verified
		{nil, 1, false},                 // missing schema, no -create-schema: fails, creates nothing
		{[]string{"-create-schema=false"}, 1, false},
		{[]string{"-create-schema"}, 0, true}, // created and migrated
		{[]string{"-verify"}, 0, true},        // verified in the schema
		{[]string{"-create-schema"}, 0, true}, // idempotent on an existing schema
		{nil, 0, true},                        // and without the flag
	}
	for i, st := range steps {
		if got := run(append([]string{"-config", cfg}, st.args...)); got != st.want {
			t.Fatalf("step %d run(%q) = %d, want %d", i, st.args, got, st.want)
		}
		if got := exists(); got != st.exists {
			t.Fatalf("step %d run(%q): schema exists = %v, want %v", i, st.args, got, st.exists)
		}
	}
	var n int
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM "+pgx.Identifier{schema, "schema_migrations"}.Sanitize()).Scan(&n); err != nil || n == 0 {
		t.Fatalf("schema_migrations in %s: %d, %v", schema, n, err)
	}
}
