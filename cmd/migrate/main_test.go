package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunFlags(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want int
	}{
		"help":           {[]string{"-h"}, 0},
		"long help":      {[]string{"-help"}, 0},
		"unknown flag":   {[]string{"-nope"}, 2},
		"no config":      {[]string{"-config", ""}, 2},
		"extra argument": {[]string{"-config", "x.yaml", "extra"}, 2},
		"bad timeout":    {[]string{"-config", "x.yaml", "-lock-timeout", "0s"}, 2},
		"seed verify":    {[]string{"-config", "x.yaml", "-verify", "-seed-profiles"}, 2},
		"fixture verify": {[]string{"-config", "x.yaml", "-verify", "-fixture-root", "d", "-register-fixture", "a.png"}, 2},
		"create verify":  {[]string{"-config", "x.yaml", "-verify", "-create-schema"}, 2},
		"create bad":     {[]string{"-config", "x.yaml", "-create-schema=maybe"}, 2},
		// Valid flags reach configuration loading, which fails (exit 1)
		// because the file does not exist.
		"create schema":       {[]string{"-config", "/nonexistent/booeluo.yaml", "-create-schema"}, 1},
		"create schema false": {[]string{"-config", "/nonexistent/booeluo.yaml", "-create-schema=false"}, 1},
		"create schema true":  {[]string{"-config", "/nonexistent/booeluo.yaml", "-create-schema=true"}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("BOOELUO_CONFIG", "")
			if got := run(tc.args); got != tc.want {
				t.Errorf("run(%q) = %d, want %d", tc.args, got, tc.want)
			}
		})
	}
}

// An invalid postgres.schema is a configuration error (exit 1) before any
// connection is attempted.
func TestRunRejectsInvalidSchema(t *testing.T) {
	dir := t.TempDir()
	pw := filepath.Join(dir, "pw")
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(pw, []byte("pw\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	yaml := "postgres:\n  host: 127.0.0.1\n  port: 1\n  database: x\n  user: x\n  password_file: " + pw + "\n"
	if err := os.WriteFile(cfg, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOOELUO_CONFIG", "")
	t.Setenv("BOOELUO_POSTGRES_SCHEMA", "pg_catalog")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr := os.Stderr
	os.Stderr = w
	got := run([]string{"-config", cfg, "-create-schema"})
	os.Stderr = stderr
	_ = w.Close()
	out, _ := io.ReadAll(r)
	if got != 1 || !strings.Contains(string(out), "postgres.schema") {
		t.Errorf("run = %d, stderr %q; want 1 and a postgres.schema error", got, out)
	}
}
