package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const validYAML = `
log:
  level: debug
  format: text
shutdown:
  timeout: 15s
api:
  principals:
    - name: admin
      role: admin
      token_file: /run/secrets/api_admin_token
    - name: client_a
      role: client
      token_file: /run/secrets/api_client_token
postgres:
  host: postgres
  port: 5432
  database: booeluo_processing
  user: booeluo_processing
  sslmode: disable
  max_conns: 4
  password_file: /run/secrets/postgres_password
nats:
  url: nats://nats:4222
  user: processing
  password_file: /run/secrets/nats_password
worker:
  drain_deadline: 4s
`

type fakeFS map[string]string

func (f fakeFS) read(path string) ([]byte, error) {
	v, ok := f[path]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	return []byte(v), nil
}

type fakeEnv map[string]string

func (e fakeEnv) lookup(k string) (string, bool) {
	v, ok := e[k]
	return v, ok
}

func baseFS(yaml string) fakeFS {
	f := fakeFS{
		"/etc/booeluo/config.yaml":       yaml,
		"/run/secrets/postgres_password": "pg-secret-value\n",
		"/run/secrets/nats_password":     "nats-secret-value",
		"/run/secrets/api_admin_token":   testAdminToken + "\n",
		"/run/secrets/api_client_token":  testClientToken,
	}
	addTestTLSFiles(f)
	return f
}

const (
	testAdminToken  = "admin-token-0123456789abcdefghijklmnop"
	testClientToken = "client-token-0123456789abcdefghijklmnop"
)

func load(t *testing.T, files fakeFS, env fakeEnv) (*Config, error) {
	t.Helper()
	return Load(LoadOptions{
		Role:      RoleWorkerEmbedding,
		Path:      "/etc/booeluo/config.yaml",
		LookupEnv: env.lookup,
		ReadFile:  files.read,
	})
}

func TestLoadValid(t *testing.T) {
	cfg, err := load(t, baseFS(validYAML), fakeEnv{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Role != RoleWorkerEmbedding {
		t.Errorf("Role = %q", cfg.Role)
	}
	if cfg.Log.SlogLevel() != slog.LevelDebug || cfg.Log.Format != "text" {
		t.Errorf("Log = %+v", cfg.Log)
	}
	if cfg.Shutdown.Timeout != 15*time.Second {
		t.Errorf("Shutdown.Timeout = %s", cfg.Shutdown.Timeout)
	}
	if cfg.Postgres.MaxConns != 4 || cfg.Postgres.Host != "postgres" {
		t.Errorf("Postgres = %+v", cfg.Postgres)
	}
	if got := cfg.Postgres.Password.Reveal(); got != "pg-secret-value" {
		t.Errorf("postgres password = %q, want trailing newline trimmed", got)
	}
	if got := cfg.NATS.Password.Reveal(); got != "nats-secret-value" {
		t.Errorf("nats password = %q", got)
	}
}

func TestLoadAppliesDefaults(t *testing.T) {
	minimal := `
postgres:
  host: localhost
  database: db
  user: u
  sslmode: require
  password_file: /run/secrets/postgres_password
nats:
  url: nats://localhost:4222
  user: processing
  password_file: /run/secrets/nats_password
`
	cfg, err := load(t, baseFS(minimal), fakeEnv{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Log.Level != "info" || cfg.Log.Format != "json" {
		t.Errorf("log defaults = %+v", cfg.Log)
	}
	if cfg.Shutdown.Timeout != 30*time.Second {
		t.Errorf("shutdown default = %s", cfg.Shutdown.Timeout)
	}
	if cfg.Postgres.Port != 5432 || cfg.Postgres.MaxConns != 10 {
		t.Errorf("postgres defaults = %+v", cfg.Postgres)
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	env := fakeEnv{
		"BOOELUO_LOG_LEVEL":              "warn",
		"BOOELUO_LOG_FORMAT":             "json",
		"BOOELUO_SHUTDOWN_TIMEOUT":       "45s",
		"BOOELUO_POSTGRES_HOST":          "db.internal",
		"BOOELUO_POSTGRES_PORT":          "6543",
		"BOOELUO_POSTGRES_MAX_CONNS":     "20",
		"BOOELUO_POSTGRES_PASSWORD_FILE": "/other/pg",
		"BOOELUO_NATS_URL":               "tls://nats.internal:4222",
		"BOOELUO_NATS_PASSWORD_FILE":     "/other/nats",
	}
	files := baseFS(validYAML)
	files["/other/pg"] = "override-pg"
	files["/other/nats"] = "override-nats"
	cfg, err := load(t, files, env)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Log.Level != "warn" || cfg.Log.Format != "json" || cfg.Shutdown.Timeout != 45*time.Second {
		t.Errorf("log/shutdown not overridden: %+v %+v", cfg.Log, cfg.Shutdown)
	}
	if cfg.Postgres.Host != "db.internal" || cfg.Postgres.Port != 6543 || cfg.Postgres.MaxConns != 20 {
		t.Errorf("postgres not overridden: %+v", cfg.Postgres)
	}
	if cfg.Postgres.Password.Reveal() != "override-pg" || cfg.NATS.Password.Reveal() != "override-nats" {
		t.Error("secret file env override not applied")
	}
	if cfg.NATS.URL != "tls://nats.internal:4222" {
		t.Errorf("nats url = %q", cfg.NATS.URL)
	}
}

func TestLoadDirectPasswordEnv(t *testing.T) {
	yaml := strings.ReplaceAll(validYAML, "  password_file: /run/secrets/postgres_password\n", "")
	cfg, err := load(t, baseFS(yaml), fakeEnv{"BOOELUO_POSTGRES_PASSWORD": "from-env"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Postgres.Password.Reveal() != "from-env" {
		t.Error("direct password env not applied")
	}
}

func TestLoadRejectsInvalid(t *testing.T) {
	replace := func(old, new string) string {
		if !strings.Contains(validYAML, old) {
			t.Fatalf("fixture does not contain %q", old)
		}
		return strings.Replace(validYAML, old, new, 1)
	}

	tests := []struct {
		name    string
		yaml    string
		env     fakeEnv
		files   map[string]string
		role    Role
		wantErr string
	}{
		{name: "unknown role", yaml: validYAML, role: "scheduler", wantErr: `role "scheduler"`},
		{name: "empty role", yaml: validYAML, role: "", wantErr: "role"},
		{name: "empty file", yaml: "  \n", wantErr: "file is empty"},
		{name: "malformed yaml", yaml: "log: [", wantErr: "parse"},
		{name: "unknown key", yaml: validYAML + "extra: 1\n", wantErr: "field extra not found"},
		{name: "multiple documents", yaml: validYAML + "---\nlog: {}\n", wantErr: "multiple YAML documents"},
		{name: "bad log level", yaml: replace("level: debug", "level: verbose"), wantErr: "log.level"},
		{name: "bad log format", yaml: replace("format: text", "format: xml"), wantErr: "log.format"},
		{name: "shutdown too short", yaml: replace("timeout: 15s", "timeout: 100ms"), wantErr: "shutdown.timeout"},
		{name: "shutdown too long", yaml: replace("timeout: 15s", "timeout: 1h"), wantErr: "shutdown.timeout"},
		{name: "shutdown not duration", yaml: replace("timeout: 15s", "timeout: soon"), wantErr: "parse"},
		{name: "empty host", yaml: replace("host: postgres", `host: ""`), wantErr: "postgres.host"},
		{name: "host with path", yaml: replace("host: postgres", "host: postgres/x"), wantErr: "postgres.host"},
		{name: "host list", yaml: replace("host: postgres", "host: a,b"), wantErr: "postgres.host"},
		{name: "host list env", yaml: validYAML, env: fakeEnv{"BOOELUO_POSTGRES_HOST": "db1:5432,db2"}, wantErr: "postgres.host"},
		{name: "port zero", yaml: replace("port: 5432", "port: 0"), wantErr: "postgres.port"},
		{name: "port too high", yaml: replace("port: 5432", "port: 70000"), wantErr: "postgres.port"},
		{name: "bad database", yaml: replace("database: booeluo_processing", "database: 'x; drop'"), wantErr: "postgres.database"},
		{name: "bad sslmode", yaml: replace("sslmode: disable", "sslmode: maybe"), wantErr: "postgres.sslmode"},
		{name: "max conns zero", yaml: replace("max_conns: 4", "max_conns: 0"), wantErr: "postgres.max_conns"},
		{name: "max conns too high", yaml: replace("max_conns: 4", "max_conns: 1000"), wantErr: "postgres.max_conns"},
		{name: "nats bad scheme", yaml: replace("url: nats://nats:4222", "url: http://nats:4222"), wantErr: "nats.url"},
		{name: "nats credentials in url", yaml: replace("url: nats://nats:4222", "url: nats://u:p@nats:4222"), wantErr: "must not embed credentials"},
		{name: "nats multiple urls", yaml: replace("url: nats://nats:4222", "url: nats://a:4222,nats://b:4222"), wantErr: "multiple server URLs"},
		{name: "nats missing host", yaml: replace("url: nats://nats:4222", "url: nats://:4222"), wantErr: "must include a host"},
		{name: "nats bad user", yaml: replace("user: processing", "user: ''"), wantErr: "nats.user"},
		{name: "missing postgres secret file", yaml: validYAML, files: map[string]string{"/run/secrets/postgres_password": ""}, wantErr: "postgres.password: value is empty"},
		{name: "multi-line secret", yaml: validYAML, files: map[string]string{"/run/secrets/nats_password": "a\nb\n"}, wantErr: "single line"},
		{name: "oversized secret", yaml: validYAML, files: map[string]string{"/run/secrets/nats_password": strings.Repeat("x", maxSecretFileBytes+1)}, wantErr: "exceeds"},
		{name: "no postgres password", yaml: replace("  password_file: /run/secrets/postgres_password\n", ""), wantErr: "postgres password is required"},
		{name: "empty direct password env", yaml: validYAML, env: fakeEnv{"BOOELUO_NATS_PASSWORD": ""}, wantErr: "BOOELUO_NATS_PASSWORD is set but empty"},
		{name: "empty env override", yaml: validYAML, env: fakeEnv{"BOOELUO_POSTGRES_HOST": ""}, wantErr: "BOOELUO_POSTGRES_HOST is set but empty"},
		{name: "non-integer env", yaml: validYAML, env: fakeEnv{"BOOELUO_POSTGRES_PORT": "abc"}, wantErr: "BOOELUO_POSTGRES_PORT: must be an integer"},
		{name: "bad duration env", yaml: validYAML, env: fakeEnv{"BOOELUO_SHUTDOWN_TIMEOUT": "forever"}, wantErr: "BOOELUO_SHUTDOWN_TIMEOUT"},
		{name: "invalid env value", yaml: validYAML, env: fakeEnv{"BOOELUO_LOG_LEVEL": "loud"}, wantErr: "log.level"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := baseFS(tt.yaml)
			for k, v := range tt.files {
				files[k] = v
			}
			env := tt.env
			if env == nil {
				env = fakeEnv{}
			}
			role := RoleWorkerEmbedding
			if tt.role != "" || strings.HasPrefix(tt.name, "empty role") {
				role = tt.role
			}
			_, err := Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: files.read})
			if err == nil {
				t.Fatal("Load succeeded, want error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadMissingFiles(t *testing.T) {
	files := baseFS(validYAML)
	delete(files, "/run/secrets/nats_password")
	_, err := load(t, files, fakeEnv{})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing secret file: err = %v, want ErrNotExist", err)
	}

	_, err = Load(LoadOptions{Role: RoleAPI, Path: "/nope.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: fakeFS{}.read})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing config file: err = %v, want ErrNotExist", err)
	}

	if _, err := Load(LoadOptions{Role: RoleAPI}); err == nil {
		t.Fatal("empty path accepted")
	}
}

func TestErrorsReportAllProblems(t *testing.T) {
	yaml := strings.NewReplacer("level: debug", "level: loud", "port: 5432", "port: -1").Replace(validYAML)
	_, err := load(t, baseFS(yaml), fakeEnv{})
	if err == nil || !strings.Contains(err.Error(), "log.level") || !strings.Contains(err.Error(), "postgres.port") {
		t.Fatalf("want both problems reported, got %v", err)
	}
}

func TestSecretsNeverLeak(t *testing.T) {
	cfg, err := load(t, baseFS(validYAML), fakeEnv{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var logBuf strings.Builder
	slog.New(slog.NewJSONHandler(&logBuf, nil)).Info("cfg", "config", cfg, "pw", cfg.Postgres.Password)
	jsonOut, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	outputs := map[string]string{
		"%v":   fmt.Sprintf("%v", cfg),
		"%+v":  fmt.Sprintf("%+v", cfg),
		"%#v":  fmt.Sprintf("%#v", cfg),
		"json": string(jsonOut),
		"slog": logBuf.String(),
	}
	for name, out := range outputs {
		for _, secret := range []string{"pg-secret-value", "nats-secret-value"} {
			if strings.Contains(out, secret) {
				t.Errorf("%s output leaks secret: %s", name, out)
			}
		}
	}

	// Errors from a failing load must not include secret file content.
	files := baseFS(validYAML)
	files["/run/secrets/nats_password"] = "line-one-secret\nline-two"
	_, err = load(t, files, fakeEnv{})
	if err == nil || strings.Contains(err.Error(), "line-one-secret") {
		t.Fatalf("error leaks secret or is nil: %v", err)
	}
}

func TestRoleValid(t *testing.T) {
	for _, r := range []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate} {
		if !r.Valid() {
			t.Errorf("%q should be valid", r)
		}
	}
	for _, r := range []Role{"", "worker", "API"} {
		if r.Valid() {
			t.Errorf("%q should be invalid", r)
		}
	}
}

// TestExampleConfig ensures the committed example stays loadable.
func TestExampleConfig(t *testing.T) {
	dir := t.TempDir()
	pg := filepath.Join(dir, "pg")
	nats := filepath.Join(dir, "nats")
	for _, p := range []string{pg, nats} {
		if err := os.WriteFile(p, []byte("test-only\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	adminTok := filepath.Join(dir, "admin")
	clientTok := filepath.Join(dir, "client")
	if err := os.WriteFile(adminTok, []byte(testAdminToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clientTok, []byte(testClientToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := fakeEnv{
		"BOOELUO_POSTGRES_PASSWORD_FILE":          pg,
		"BOOELUO_NATS_PASSWORD_FILE":              nats,
		"BOOELUO_API_PRINCIPAL_ADMIN_TOKEN_FILE":  adminTok,
		"BOOELUO_API_PRINCIPAL_CLIENT_TOKEN_FILE": clientTok,
	}
	for _, role := range []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate} {
		if _, err := Load(LoadOptions{Role: role, Path: "../../../configs/booeluo.example.yaml", LookupEnv: env.lookup}); err != nil {
			t.Fatalf("example config for %s: %v", role, err)
		}
	}
}

func TestRoleDependencies(t *testing.T) {
	tests := []struct {
		role     Role
		postgres bool
		nats     bool
	}{
		{RoleAPI, true, false},
		{RoleCoordinator, true, false},
		{RoleOutbox, true, true},
		{RoleWorkerEmbedding, true, true},
		{RoleMigrate, true, false},
		{"unknown", false, false},
	}
	for _, tt := range tests {
		if got := tt.role.Requires(DependencyPostgres); got != tt.postgres {
			t.Errorf("%s requires postgres = %v, want %v", tt.role, got, tt.postgres)
		}
		if got := tt.role.Requires(DependencyNATS); got != tt.nats {
			t.Errorf("%s requires nats = %v, want %v", tt.role, got, tt.nats)
		}
	}
	for _, r := range []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate} {
		if len(r.Dependencies()) == 0 {
			t.Errorf("%s has no dependencies declared", r)
		}
	}
	deps := RoleMigrate.Dependencies()
	deps[0] = DependencyNATS
	if RoleMigrate.Requires(DependencyNATS) {
		t.Fatal("Dependencies returned a shared slice")
	}
}

// A role that does not require NATS must load without any NATS section,
// secret or environment, must not read the NATS secret file, and must not
// expose NATS settings it never validated.
func TestLoadSkipsUnrequiredNATS(t *testing.T) {
	noNATS := validYAML[:strings.Index(validYAML, "nats:")]
	for _, role := range []Role{RoleAPI, RoleCoordinator, RoleMigrate} {
		t.Run(string(role)+"/absent", func(t *testing.T) {
			files := baseFS(noNATS)
			delete(files, "/run/secrets/nats_password")
			cfg, err := Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: files.read})
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Postgres.Password.Reveal() != "pg-secret-value" {
				t.Error("postgres password not resolved")
			}
			if !reflect.DeepEqual(cfg.NATS, NATSConfig{}) {
				t.Errorf("NATS = %+v, want zero", cfg.NATS)
			}
		})
		t.Run(string(role)+"/present-but-invalid", func(t *testing.T) {
			bad := strings.Replace(validYAML, "url: nats://nats:4222", "url: http://bad", 1)
			files := baseFS(bad)
			delete(files, "/run/secrets/nats_password")  // must not be read
			env := fakeEnv{"BOOELUO_NATS_PASSWORD": "x"} // must not conflict
			cfg, err := Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: files.read})
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !reflect.DeepEqual(cfg.NATS, NATSConfig{}) {
				t.Errorf("NATS = %+v, want zero", cfg.NATS)
			}
		})
	}
}

func TestLoadRequiresNATSForMessagingRoles(t *testing.T) {
	noNATS := validYAML[:strings.Index(validYAML, "nats:")]
	for _, role := range []Role{RoleOutbox, RoleWorkerEmbedding} {
		files := baseFS(noNATS)
		_, err := Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: files.read})
		if err == nil {
			t.Fatalf("%s: Load succeeded without NATS configuration", role)
		}
		for _, want := range []string{"nats.url", "nats.user", "nats password is required"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q does not contain %q", role, err, want)
			}
		}
	}
}

func TestLoadRequiresPostgresForEveryRole(t *testing.T) {
	for _, role := range []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate} {
		files := baseFS(strings.Replace(validYAML, "  password_file: /run/secrets/postgres_password\n", "", 1))
		_, err := Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: files.read})
		if err == nil || !strings.Contains(err.Error(), "postgres password is required") {
			t.Errorf("%s: err = %v, want postgres password required", role, err)
		}
	}
}

func TestPostgresTLSDefaultsAndValidation(t *testing.T) {
	noSSL := strings.Replace(validYAML, "  sslmode: disable\n", "", 1)
	cfg, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(noSSL).read})
	if err != nil {
		t.Fatalf("Load without sslmode: %v", err)
	}
	if cfg.Postgres.SSLMode != "disable" || cfg.Postgres.SSLRootCert != "" || cfg.Postgres.SSLCert != "" || cfg.Postgres.SSLKey != "" {
		t.Fatalf("TLS must be off by default: %+v", cfg.Postgres)
	}

	withTLS := strings.Replace(validYAML, "  sslmode: disable\n",
		"  sslmode: verify-full\n  sslrootcert: /run/tls/ca.pem\n  sslcert: /run/tls/client.pem\n  sslkey: /run/tls/client.key\n", 1)
	cfg, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(withTLS).read})
	if err != nil {
		t.Fatalf("Load with TLS: %v", err)
	}
	if cfg.Postgres.SSLRootCert != "/run/tls/ca.pem" || cfg.Postgres.SSLCert != "/run/tls/client.pem" || cfg.Postgres.SSLKey != "/run/tls/client.key" {
		t.Fatalf("TLS settings not loaded: %+v", cfg.Postgres)
	}

	// verify-full without a CA file uses the system trust store.
	sysTrust := strings.Replace(validYAML, "sslmode: disable", "sslmode: verify-full", 1)
	if _, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(sysTrust).read}); err != nil {
		t.Fatalf("verify-full with system trust store: %v", err)
	}

	env := fakeEnv{
		"BOOELUO_POSTGRES_SSLMODE":     "verify-ca",
		"BOOELUO_POSTGRES_SSLROOTCERT": "/env/ca.pem",
	}
	cfg, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: baseFS(validYAML).read})
	if err != nil || cfg.Postgres.SSLMode != "verify-ca" || cfg.Postgres.SSLRootCert != "/env/ca.pem" {
		t.Fatalf("env TLS override: %+v %v", cfg, err)
	}

	bad := []struct{ name, yaml, want string }{
		{"cert without key", strings.Replace(validYAML, "sslmode: disable", "sslmode: require\n  sslcert: /run/tls/c.pem", 1), "must be set together"},
		{"key without cert", strings.Replace(validYAML, "sslmode: disable", "sslmode: require\n  sslkey: /run/tls/c.key", 1), "must be set together"},
		{"files with disable", strings.Replace(validYAML, "sslmode: disable", "sslmode: disable\n  sslrootcert: /run/tls/ca.pem", 1), "sslmode is disable"},
		{"multi-line path", strings.Replace(validYAML, "sslmode: disable", "sslmode: require\n  sslrootcert: \"/a\\n/b\"", 1), "postgres.sslrootcert"},
	}
	for _, tt := range bad {
		_, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(tt.yaml).read})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		}
	}
}
