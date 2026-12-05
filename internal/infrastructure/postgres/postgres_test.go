package postgres

import (
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sukanemoero/booeluo/internal/core/config"
)

func TestFormatVector(t *testing.T) {
	got := FormatVector([]float32{1, -0.5, 3e-7, float32(math.Pi)})
	if got != "[1,-0.5,3e-07,3.1415927]" {
		t.Errorf("FormatVector = %q", got)
	}
	if FormatVector(nil) != "[]" {
		t.Error("empty vector")
	}
}

func TestLoadMigrations(t *testing.T) {
	ms, err := Migrations()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) == 0 || ms[0].Version != 1 || len(ms[0].Checksum) != 64 {
		t.Fatalf("embedded migrations = %+v", ms)
	}
	ok := fstest.MapFS{
		"0002_b.sql": {Data: []byte("SELECT 2")},
		"0001_a.sql": {Data: []byte("SELECT 1")},
	}
	got, err := LoadMigrations(ok)
	if err != nil || len(got) != 2 || got[0].Name != "a" || got[1].Version != 2 {
		t.Fatalf("LoadMigrations = %+v, %v", got, err)
	}
	for name, fsys := range map[string]fstest.MapFS{
		"gap":       {"0001_a.sql": {Data: []byte("x")}, "0003_c.sql": {Data: []byte("x")}},
		"not one":   {"0002_b.sql": {Data: []byte("x")}},
		"bad name":  {"0001_a.sql": {Data: []byte("x")}, "readme.md": {Data: []byte("x")}},
		"duplicate": {"0001_a.sql": {Data: []byte("x")}, "0001_b.sql": {Data: []byte("x")}},
		"empty":     {},
	} {
		if _, err := LoadMigrations(fsys); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPoolConfig(t *testing.T) {
	cfg := config.PostgresConfig{Host: "db", Port: 5432, Database: "d", User: "u", SSLMode: "disable",
		MaxConns: 7, Password: config.NewSecret("s3cr3t-value")}
	pc, err := PoolConfig(cfg, "booeluo-test")
	if err != nil {
		t.Fatal(err)
	}
	if pc.MaxConns != 7 || pc.ConnConfig.Password != "s3cr3t-value" || pc.ConnConfig.Host != "db" ||
		pc.ConnConfig.RuntimeParams["application_name"] != "booeluo-test" || pc.ConnConfig.RuntimeParams["timezone"] != "UTC" {
		t.Errorf("pool config = %+v", pc)
	}
	if strings.Contains(pc.ConnString(), "s3cr3t-value") {
		t.Error("connection string contains the password")
	}
	cfg.MaxConns = 0
	if _, err := PoolConfig(cfg, ""); err == nil {
		t.Error("unbounded pool accepted")
	}
}
