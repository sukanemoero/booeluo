package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// Tests of per-module PostgreSQL overrides (PostgresOverride) and the
// Booru database resolver.

var processingRoles = []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding}

var allRoles = []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate}

// moduleOf is the YAML module of a Processing role's override block.
var moduleOf = map[Role]string{RoleAPI: "api", RoleCoordinator: "coordinator", RoleOutbox: "outbox", RoleWorkerEmbedding: "embedding"}

// envModuleOf is the environment variable module of a role's override.
var envModuleOf = map[Role]string{RoleAPI: "API", RoleCoordinator: "COORDINATOR", RoleOutbox: "OUTBOX", RoleWorkerEmbedding: "EMBEDDING"}

// withModule adds a <module>.postgres block to base (a validYAML-style
// document whose api section exists and whose other module sections do
// not). body is "{}", "null" (an empty value) or settings indented by four
// spaces.
func withModule(base, module, body string) string {
	block := "  postgres:\n" + body
	switch body {
	case "{}":
		block = "  postgres: {}\n"
	case "null":
		block = "  postgres:\n"
	}
	if module == "api" && strings.Contains(base, "\napi:\n") {
		return strings.Replace(base, "\napi:\n", "\napi:\n"+block, 1)
	}
	return base + module + ":\n" + block
}

// spyFS is a fake file system recording every read.
type spyFS struct {
	files fakeFS
	mu    sync.Mutex
	reads []string
}

func (s *spyFS) read(p string) ([]byte, error) {
	s.mu.Lock()
	s.reads = append(s.reads, p)
	s.mu.Unlock()
	return s.files.read(p)
}

func (s *spyFS) didRead(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.reads {
		if r == p {
			return true
		}
	}
	return false
}

// spyEnv records every looked-up variable.
type spyEnv struct {
	env    fakeEnv
	mu     sync.Mutex
	looked []string
}

func (s *spyEnv) lookup(k string) (string, bool) {
	s.mu.Lock()
	s.looked = append(s.looked, k)
	s.mu.Unlock()
	return s.env.lookup(k)
}

func loadSpy(role Role, files *spyFS, env fakeEnv) (*Config, error) {
	if env == nil {
		env = fakeEnv{}
	}
	return Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: files.read})
}

func newSpy(yaml string) *spyFS {
	f := baseFS(yaml)
	f["/run/secrets/api_pg_password"] = "api-pg-secret\n"
	f["/run/secrets/booru_password"] = "booru-secret\n"
	return &spyFS{files: f}
}

// The legacy configuration (no module blocks) resolves exactly as before,
// and a missing, empty ({}) or null module block changes nothing for any
// role: effective settings, resolved secrets/TLS material and warnings.
func TestModulePostgresLegacyIdentical(t *testing.T) {
	cnpg := writeCNPG(t, map[string]string{"username": "app", "password": "cnpg-pw", "host": "cluster-rw", "port": "6432", "dbname": "appdb"})
	a, _ := testPEMs()
	tlsDir := writeCNPG(t, map[string]string{"ca.crt": a.cert, "tls.crt": a.cert, "tls.key": a.key})
	fixtures := map[string]struct {
		yaml string
		env  fakeEnv
	}{
		"valid": {validYAML, nil},
		"env overrides": {validYAML, fakeEnv{"BOOELUO_POSTGRES_HOST": "db.env", "BOOELUO_POSTGRES_MAX_CONNS": "9",
			"BOOELUO_POSTGRES_SCHEMA": "env_b", "BOOELUO_POSTGRES_PASSWORD": "env-pw"}},
		"file and direct password": {strings.Replace(validYAML, "  max_conns: 4\n", "  max_conns: 4\n  password: direct-pw\n", 1), nil},
		"cnpg only": {strings.Replace(validYAML, "postgres:\n  host: postgres\n  port: 5432\n  database: booeluo_processing\n  user: booeluo_processing\n",
			"postgres:\n  cnpg_secret_dir: "+cnpg+"\n", 1) + "", nil},
		"tls files": {strings.Replace(validYAML, "  sslmode: disable\n",
			"  sslmode: verify-full\n  sslrootcert: /run/tls/ca.pem\n  sslcert: /run/tls/client.pem\n  sslkey: /run/tls/client.key\n", 1), nil},
		"tls dir": {strings.Replace(validYAML, "  sslmode: disable\n", "  sslmode: verify-full\n  tls_dir: "+tlsDir+"\n", 1), nil},
	}
	for name, fx := range fixtures {
		// The cnpg-only fixture keeps the password file: drop it so the
		// directory supplies the password.
		y := fx.yaml
		if name == "cnpg only" {
			y = strings.Replace(y, "  password_file: /run/secrets/postgres_password\n", "", 1)
		}
		for _, role := range allRoles {
			want, err := loadSpy(role, newSpy(y), fx.env)
			if err != nil {
				t.Fatalf("%s/%s: %v", name, role, err)
			}
			variants := map[string]string{}
			for _, m := range []string{"api", "coordinator", "outbox", "embedding", "booru"} {
				variants["{} "+m] = withModule(y, m, "{}")
				variants["null "+m] = withModule(y, m, "null")
			}
			all := y
			for _, m := range []string{"api", "coordinator", "outbox", "embedding", "booru"} {
				all = withModule(all, m, "{}")
			}
			variants["all {}"] = all
			for vn, vy := range variants {
				got, err := loadSpy(role, newSpy(vy), fx.env)
				if err != nil {
					t.Fatalf("%s/%s/%s: %v", name, role, vn, err)
				}
				if !reflect.DeepEqual(got.Postgres, want.Postgres) {
					t.Errorf("%s/%s/%s: postgres differs:\n got %+v\nwant %+v", name, role, vn, got.Postgres, want.Postgres)
				}
				if !reflect.DeepEqual(got.Warnings(), want.Warnings()) {
					t.Errorf("%s/%s/%s: warnings %q, want %q", name, role, vn, got.Warnings(), want.Warnings())
				}
				if !reflect.DeepEqual(got.PostgresSources(), want.PostgresSources()) {
					t.Errorf("%s/%s/%s: sources differ", name, role, vn)
				}
			}
		}
	}

	// Legacy provenance uses the baseline forms only.
	cfg, err := loadSpy(RoleAPI, newSpy(validYAML), fakeEnv{"BOOELUO_POSTGRES_MAX_CONNS": "9"})
	if err != nil {
		t.Fatal(err)
	}
	src := cfg.PostgresSources()
	for key, want := range map[string]Source{"host": "yaml:postgres.host", "max_conns": "env:BOOELUO_POSTGRES_MAX_CONNS",
		"schema": "default", "password": "yaml:postgres.password_file", "sslcert": "default"} {
		if src[key] != want {
			t.Errorf("legacy source %s = %q, want %q", key, src[key], want)
		}
	}
	cnpgYAML := "postgres:\n  cnpg_secret_dir: " + cnpg + "\n"
	cfg, err = loadSpy(RoleMigrate, newSpy(cnpgYAML), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"host", "port", "database", "user", "password"} {
		if got := cfg.PostgresSources()[key]; got != Source("cnpg:"+cnpg) {
			t.Errorf("cnpg source %s = %q", key, got)
		}
	}
}

// TestModulePostgresResolutionMatrix covers missing versus explicit
// settings, environment versus YAML per scope, validation with module paths
// and the same-database rule, for every Processing role.
func TestModulePostgresResolutionMatrix(t *testing.T) {
	type tc struct {
		name    string
		body    string // module block body ("" = no block)
		env     map[string]string
		want    map[string]string // effective value by setting
		wantSrc map[string]string
		wantErr []string
	}
	cases := []tc{
		{name: "missing block", want: map[string]string{"max_conns": "4", "host": "postgres"},
			wantSrc: map[string]string{"max_conns": "yaml:postgres.max_conns", "host": "yaml:postgres.host"}},
		{name: "empty block", body: "{}", want: map[string]string{"max_conns": "4"},
			wantSrc: map[string]string{"max_conns": "yaml:postgres.max_conns"}},
		{name: "module yaml max_conns", body: "    max_conns: 20\n",
			want:    map[string]string{"max_conns": "20", "host": "postgres", "user": "booeluo_processing", "password": "pg-secret-value"},
			wantSrc: map[string]string{"max_conns": "yaml:@.max_conns", "host": "inherited:postgres.host", "password": "inherited:postgres.password"}},
		{name: "module env over module yaml", body: "    max_conns: 20\n", env: map[string]string{"BOOELUO_@_MAX_CONNS": "30"},
			want: map[string]string{"max_conns": "30"}, wantSrc: map[string]string{"max_conns": "env:BOOELUO_@_MAX_CONNS"}},
		{name: "module env without block", env: map[string]string{"BOOELUO_@_MAX_CONNS": "31"},
			want: map[string]string{"max_conns": "31"}, wantSrc: map[string]string{"max_conns": "env:BOOELUO_@_MAX_CONNS"}},
		{name: "module yaml over baseline env", body: "    max_conns: 20\n", env: map[string]string{"BOOELUO_POSTGRES_MAX_CONNS": "7"},
			want: map[string]string{"max_conns": "20"}},
		{name: "baseline env inherited", body: "    sslmode: require\n", env: map[string]string{"BOOELUO_POSTGRES_MAX_CONNS": "7"},
			want:    map[string]string{"max_conns": "7", "sslmode": "require"},
			wantSrc: map[string]string{"max_conns": "inherited:postgres.max_conns", "sslmode": "yaml:@.sslmode"}},
		{name: "explicit zero-like default kept", body: "    port: 5432\n", want: map[string]string{"port": "5432"},
			wantSrc: map[string]string{"port": "yaml:@.port"}},
		{name: "host alias", body: "    host: pg-alias.internal\n    port: 6543\n",
			want: map[string]string{"host": "pg-alias.internal", "port": "6543", "database": "booeluo_processing"}},
		{name: "same database and schema allowed", body: "    database: booeluo_processing\n    schema: public\n",
			want: map[string]string{"database": "booeluo_processing", "schema": "public"}},
		{name: "module user only", body: "    user: booeluo_api\n",
			want: map[string]string{"user": "booeluo_api", "password": "pg-secret-value"}},
		{name: "module password file replaces credential group", body: "    password_file: /run/secrets/api_pg_password\n",
			env:     map[string]string{"BOOELUO_POSTGRES_PASSWORD": "baseline-env-pw"},
			want:    map[string]string{"password": "api-pg-secret", "password_file": "/run/secrets/api_pg_password"},
			wantSrc: map[string]string{"password": "yaml:@.password_file", "cnpg_secret_dir": "default"}},
		{name: "module direct password env", env: map[string]string{"BOOELUO_@_PASSWORD": "module-env-pw"},
			want:    map[string]string{"password": "module-env-pw", "password_file": ""},
			wantSrc: map[string]string{"password": "env:BOOELUO_@_PASSWORD", "password_file": "default"}},
		{name: "module password file env over yaml", body: "    password_file: /missing\n",
			env:  map[string]string{"BOOELUO_@_PASSWORD_FILE": "/run/secrets/api_pg_password"},
			want: map[string]string{"password": "api-pg-secret"}},

		{name: "empty host", body: "    host: \"\"\n", wantErr: []string{"@.host is set but empty"}},
		{name: "null host", body: "    host:\n", wantErr: []string{"@.host is set but empty"}},
		{name: "empty env", env: map[string]string{"BOOELUO_@_HOST": ""}, wantErr: []string{"@.host (BOOELUO_@_HOST) is set but empty"}},
		{name: "empty password", body: "    password: \"\"\n", wantErr: []string{"@.password is set but empty"}},
		{name: "host list", body: "    host: a,b\n", wantErr: []string{"@.host \"a,b\" must be a single host"}},
		{name: "port zero", body: "    port: 0\n", wantErr: []string{"@.port \"0\" must be an integer between 1 and 65535"}},
		{name: "port env not a number", env: map[string]string{"BOOELUO_@_PORT": "x"}, wantErr: []string{"@.port (BOOELUO_@_PORT)"}},
		{name: "max_conns too large", body: "    max_conns: 101\n", wantErr: []string{"@.max_conns \"101\" must be an integer between 1 and 100"}},
		{name: "bad sslmode", body: "    sslmode: sometimes\n", wantErr: []string{"@.sslmode \"sometimes\""}},
		{name: "bad schema", body: "    schema: Public\n", wantErr: []string{"@.schema"}},
		{name: "multi-line path", body: "    password_file: \"/a\\n/b\"\n", wantErr: []string{"@.password_file must be a single path"}},
		{name: "other database", body: "    database: other_db\n",
			wantErr: []string{"@.database \"other_db\" must equal postgres.database \"booeluo_processing\""}},
		{name: "other schema", body: "    schema: other\n", wantErr: []string{"@.schema \"other\" must equal postgres.schema \"public\""}},
		{name: "baseline env schema vs module yaml schema", body: "    schema: public\n", env: map[string]string{"BOOELUO_POSTGRES_SCHEMA": "env_b"},
			wantErr: []string{"@.schema \"public\" must equal postgres.schema \"env_b\""}},
		{name: "module password file missing", body: "    password_file: /run/secrets/nope\n", wantErr: []string{"@.password: read file"}},
	}
	for _, role := range processingRoles {
		mod := moduleOf[role]
		path := mod + ".postgres"
		envMod := envModuleOf[role] + "_POSTGRES"
		sub := func(s string) string {
			s = strings.ReplaceAll(s, "BOOELUO_@", "BOOELUO_"+envMod)
			return strings.ReplaceAll(s, "@", path)
		}
		for _, c := range cases {
			t.Run(string(role)+"/"+c.name, func(t *testing.T) {
				y := validYAML
				if c.body != "" {
					y = withModule(y, mod, c.body)
				}
				env := fakeEnv{}
				for k, v := range c.env {
					env[sub(k)] = v
				}
				// Large enough for the worker rule (2 x concurrency + 1).
				cfg, err := loadSpy(role, newSpy(y), env)
				if len(c.wantErr) > 0 {
					if err == nil {
						t.Fatalf("no error, want %q", c.wantErr)
					}
					for _, w := range c.wantErr {
						if !strings.Contains(err.Error(), sub(w)) {
							t.Errorf("err = %v\nwant it to contain %q", err, sub(w))
						}
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				for key, want := range c.want {
					got := postgresValue(cfg.Postgres, key)
					if key == "password" {
						got = cfg.Postgres.Password.Reveal()
					}
					if got != want {
						t.Errorf("%s = %q, want %q", key, got, want)
					}
				}
				src := cfg.PostgresSources()
				for key, want := range c.wantSrc {
					if string(src[key]) != sub(want) {
						t.Errorf("source %s = %q, want %q", key, src[key], sub(want))
					}
				}
				// The override block is merged and dropped.
				if !cfg.API.Postgres.IsZero() || !cfg.Coordinator.Postgres.IsZero() || !cfg.Outbox.Postgres.IsZero() ||
					!cfg.Embedding.Postgres.IsZero() || !cfg.Booru.Postgres.IsZero() {
					t.Error("override blocks not zeroed")
				}
			})
		}
	}
}

// A role reads only its own module block and environment; migrate reads
// none and keeps the baseline.
func TestModulePostgresPerRoleIndependence(t *testing.T) {
	y := withModule(validYAML, "api", "    max_conns: 20\n")
	y = withModule(y, "coordinator", "    max_conns: 3\n")
	y = withModule(y, "outbox", "    max_conns: 5\n")
	y = withModule(y, "embedding", "    max_conns: 7\n")
	env := fakeEnv{"BOOELUO_OUTBOX_POSTGRES_MAX_CONNS": "6"}
	want := map[Role]int{RoleAPI: 20, RoleCoordinator: 3, RoleOutbox: 6, RoleWorkerEmbedding: 7, RoleMigrate: 4}
	for role, n := range want {
		cfg, err := loadSpy(role, newSpy(y), env)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if cfg.Postgres.MaxConns != n {
			t.Errorf("%s: max_conns = %d, want %d", role, cfg.Postgres.MaxConns, n)
		}
	}
	// Invalid settings of another role's block or environment do not
	// affect a role (each role validates only its own).
	bad := withModule(validYAML, "coordinator", "    host: \"\"\n")
	badEnv := fakeEnv{"BOOELUO_API_POSTGRES_HOST": "", "BOOELUO_EMBEDDING_POSTGRES_PORT": "x"}
	for _, role := range []Role{RoleOutbox, RoleMigrate} {
		if _, err := loadSpy(role, newSpy(bad), badEnv); err != nil {
			t.Errorf("%s: %v", role, err)
		}
	}
	if _, err := loadSpy(RoleCoordinator, newSpy(bad), nil); err == nil || !strings.Contains(err.Error(), "coordinator.postgres.host is set but empty") {
		t.Errorf("coordinator: %v", err)
	}
}

// The worker rule max_conns >= 2 x concurrency + 1 applies to the effective
// value and names the module setting that supplied it.
func TestModulePostgresWorkerMaxConns(t *testing.T) {
	y := withModule(validYAML, "embedding", "    max_conns: 2\n")
	_, err := loadSpy(RoleWorkerEmbedding, newSpy(y), nil)
	if err == nil || !strings.Contains(err.Error(), "embedding.postgres.max_conns 2 must be at least 2 x worker.concurrency + 1 (3)") {
		t.Fatalf("err = %v", err)
	}
	// The baseline value 2 is fine for the api, and overridden for the worker.
	y = strings.Replace(validYAML, "  max_conns: 4\n", "  max_conns: 2\n", 1)
	if _, err := loadSpy(RoleAPI, newSpy(y), nil); err != nil {
		t.Fatal(err)
	}
	_, err = loadSpy(RoleWorkerEmbedding, newSpy(y), nil)
	if err == nil || !strings.Contains(err.Error(), "postgres.max_conns 2 must be at least") || strings.Contains(err.Error(), "embedding.postgres") {
		t.Fatalf("baseline err = %v", err)
	}
	if _, err := loadSpy(RoleWorkerEmbedding, newSpy(withModule(y, "embedding", "    max_conns: 3\n")), nil); err != nil {
		t.Fatal(err)
	}
}

// Replacing a group never resolves or reads any baseline source of that
// group; a role without a replacement still reads them.
func TestModulePostgresGroupReplacementReads(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "absent")

	// Credential group: baseline password file, direct env password and
	// secret directory (missing: reading it would fail).
	y := strings.Replace(validYAML, "  max_conns: 4\n", "  max_conns: 4\n  cnpg_secret_dir: "+missingDir+"\n", 1)
	env := fakeEnv{"BOOELUO_POSTGRES_PASSWORD": "baseline-env-pw"}
	if _, err := loadSpy(RoleAPI, newSpy(y), env); err == nil || !strings.Contains(err.Error(), "postgres.cnpg_secret_dir") {
		t.Fatalf("legacy must read the baseline directory: %v", err)
	}
	for _, role := range processingRoles {
		spy := newSpy(withModule(y, moduleOf[role], "    password_file: /run/secrets/api_pg_password\n"))
		cfg, err := loadSpy(role, spy, env)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if spy.didRead("/run/secrets/postgres_password") || !spy.didRead("/run/secrets/api_pg_password") {
			t.Errorf("%s: reads = %q", role, spy.reads)
		}
		if cfg.Postgres.Password.Reveal() != "api-pg-secret" || cfg.Postgres.CNPGSecretDir != "" || len(cfg.Warnings()) != 0 {
			t.Errorf("%s: postgres = %+v warnings %q", role, cfg.Postgres, cfg.Warnings())
		}
	}
	// Without a replacement the baseline password file is read.
	spy := newSpy(validYAML)
	if _, err := loadSpy(RoleAPI, spy, nil); err != nil || !spy.didRead("/run/secrets/postgres_password") {
		t.Fatalf("baseline read: %v %q", err, spy.reads)
	}

	// TLS group: the baseline CA file and TLS directory are not read when
	// the module sets its own CA.
	ty := strings.Replace(validYAML, "  sslmode: disable\n",
		"  sslmode: verify-full\n  sslrootcert: /run/tls/pg-ca.pem\n  tls_dir: "+missingDir+"\n", 1)
	if _, err := loadSpy(RoleAPI, newSpy(ty), nil); err == nil || !strings.Contains(err.Error(), "postgres TLS") {
		t.Fatalf("legacy must read the baseline TLS directory: %v", err)
	}
	for _, role := range processingRoles {
		spy := newSpy(withModule(ty, moduleOf[role], "    sslrootcert: /run/tls/ca.pem\n"))
		cfg, err := loadSpy(role, spy, fakeEnv{"BOOELUO_POSTGRES_SSLKEY_PEM": "-----BEGIN not a key"})
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if spy.didRead("/run/tls/pg-ca.pem") || !spy.didRead("/run/tls/ca.pem") {
			t.Errorf("%s: reads = %q", role, spy.reads)
		}
		if cfg.Postgres.TLSDir != "" || len(cfg.Postgres.TLS.CA) == 0 || len(cfg.Postgres.TLS.Cert) != 0 {
			t.Errorf("%s: TLS = %+v", role, cfg.Postgres)
		}
		if got := cfg.PostgresSources()["sslrootcert"]; got != Source("yaml:"+moduleOf[role]+".postgres.sslrootcert") {
			t.Errorf("%s: sslrootcert source %q", role, got)
		}
	}

	// Baseline taking connection settings only from its secret directory:
	// a module replacing the credential group must supply them itself.
	cy := "postgres:\n  cnpg_secret_dir: " + missingDir + "\napi:\n  principals:\n    - name: admin\n      role: admin\n      token_file: /run/secrets/api_admin_token\n" +
		"  postgres:\n    password_file: /run/secrets/api_pg_password\n"
	_, err := loadSpy(RoleAPI, newSpy(cy), nil)
	for _, want := range []string{"api.postgres.host must be set", "api.postgres.user must be set", "api.postgres.port must be set",
		"postgres.database must be set explicitly"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
}

// A module secret directory fills module-unset settings above the
// baseline; module YAML still wins over it.
func TestModulePostgresCNPGDir(t *testing.T) {
	dir := writeCNPG(t, map[string]string{"username": "api_app", "password": "api-cnpg-pw", "host": "api-rw", "port": "6432",
		"dbname": "booeluo_processing"})
	y := withModule(validYAML, "api", "    cnpg_secret_dir: "+dir+"\n    host: pinned-host\n")
	spy := newSpy(y)
	cfg, err := loadSpy(RoleAPI, spy, fakeEnv{"BOOELUO_POSTGRES_HOST": "baseline-env-host"})
	if err != nil {
		t.Fatal(err)
	}
	p, src := cfg.Postgres, cfg.PostgresSources()
	if p.Host != "pinned-host" || p.Port != 6432 || p.User != "api_app" || p.Password.Reveal() != "api-cnpg-pw" || p.Database != "booeluo_processing" {
		t.Fatalf("postgres = %+v", p)
	}
	cnpg := Source("cnpg:" + dir)
	if src["host"] != "yaml:api.postgres.host" || src["port"] != cnpg || src["user"] != cnpg || src["password"] != cnpg || src["database"] != cnpg {
		t.Fatalf("sources = %v", src)
	}
	if spy.didRead("/run/secrets/postgres_password") {
		t.Fatal("baseline password file read")
	}
	// Env for the module directory, and a contradictory dbname.
	other := writeCNPG(t, map[string]string{"username": "u", "password": "p", "dbname": "other_db"})
	_, err = loadSpy(RoleCoordinator, newSpy(validYAML), fakeEnv{"BOOELUO_COORDINATOR_POSTGRES_CNPG_SECRET_DIR": other})
	if err == nil || !strings.Contains(err.Error(), `coordinator.postgres.database "other_db" must equal postgres.database`) {
		t.Fatalf("err = %v", err)
	}
	_, err = loadSpy(RoleAPI, newSpy(withModule(validYAML, "api", "    cnpg_secret_dir: "+filepath.Join(dir, "nope")+"\n")), nil)
	if err == nil || !strings.Contains(err.Error(), "api.postgres.cnpg_secret_dir") {
		t.Fatalf("missing module dir: %v", err)
	}
}

// A client certificate/key is never carried to a changed target.
func TestModulePostgresIdentityBoundTLS(t *testing.T) {
	clientTLS := strings.Replace(validYAML, "  sslmode: disable\n",
		"  sslmode: verify-full\n  sslrootcert: /run/tls/ca.pem\n  sslcert: /run/tls/c.pem\n  sslkey: /run/tls/c.key\n", 1)
	caOnly := strings.Replace(validYAML, "  sslmode: disable\n", "  sslmode: verify-full\n  sslrootcert: /run/tls/ca.pem\n", 1)
	for _, tt := range []struct {
		name, base, body string
		wantErr          bool
	}{
		{"host change inherits client cert", clientTLS, "    host: other-host\n", true},
		{"port change inherits client cert", clientTLS, "    port: 6543\n", true},
		{"user change inherits client cert", clientTLS, "    user: other_user\n", true},
		{"same host keeps client cert", clientTLS, "    host: postgres\n    max_conns: 9\n", false},
		{"host change with own TLS group", clientTLS, "    host: other-host\n    sslrootcert: /run/tls/ca.pem\n", false},
		{"host change with own client cert", clientTLS, "    host: other-host\n    sslcert: /env/c.pem\n    sslkey: /env/c.key\n", false},
		{"host change with CA only", caOnly, "    host: other-host\n", false},
	} {
		for _, role := range processingRoles {
			cfg, err := loadSpy(role, newSpy(withModule(tt.base, moduleOf[role], tt.body)), nil)
			if tt.wantErr {
				want := moduleOf[role] + ".postgres changes host, port, database or user but would inherit the postgres client certificate"
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s/%s: err = %v", tt.name, role, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s/%s: %v", tt.name, role, err)
				continue
			}
			if tt.name == "host change with own TLS group" && len(cfg.Postgres.TLS.Cert) != 0 {
				t.Errorf("%s/%s: client certificate carried over", tt.name, role)
			}
		}
	}
}

// Load never looks up booru environment variables or reads booru secret
// sources, for any role; it checks only the shape of booru.postgres.
func TestBooruPostgresNeverResolvedByLoad(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "absent")
	body := "    host: db-booru.internal\n    database: moebooru\n    user: moebooru\n    password_file: /run/secrets/booru_password\n" +
		"    cnpg_secret_dir: " + missingDir + "\n    tls_dir: " + missingDir + "\n    sslrootcert: /run/tls/booru-ca.pem\n" +
		"    sslkey_pem: not-a-key\n    password: booru-direct-secret\n    sslmode: verify-full\n"
	y := withModule(validYAML, "booru", body)
	for _, role := range allRoles {
		spy := newSpy(y)
		env := &spyEnv{env: fakeEnv{"BOOELUO_BOORU_POSTGRES_PASSWORD": "", "BOOELUO_BOORU_POSTGRES_HOST": ""}}
		cfg, err := Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: spy.read})
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if spy.didRead("/run/secrets/booru_password") || spy.didRead("/run/tls/booru-ca.pem") {
			t.Errorf("%s: booru file read: %q", role, spy.reads)
		}
		for _, n := range env.looked {
			if strings.HasPrefix(n, "BOOELUO_BOORU_") {
				t.Errorf("%s: looked up %s", role, n)
			}
		}
		if !reflect.DeepEqual(cfg.Booru, BooruConfig{}) {
			t.Errorf("%s: booru section not zeroed", role)
		}
		if cfg.Postgres.Host != "postgres" || cfg.Postgres.Database != "booeluo_processing" {
			t.Errorf("%s: booru leaked into postgres: %+v", role, cfg.Postgres)
		}
	}
	// Shape errors are reported for every role.
	for _, tt := range []struct{ body, want string }{
		{"    host: \"\"\n", "booru.postgres.host is set but empty"},
		{"    database:\n", "booru.postgres.database is set but empty"},
		{"    port: 0\n", "booru.postgres.port \"0\" must be an integer"},
		{"    sslmode: sometimes\n", "booru.postgres.sslmode"},
	} {
		for _, role := range allRoles {
			if _, err := loadSpy(role, newSpy(withModule(validYAML, "booru", tt.body)), nil); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%s %q: err = %v", role, tt.body, err)
			}
		}
	}
}

func TestResolveBooruPostgres(t *testing.T) {
	a, _ := testPEMs()
	files := fakeFS{
		"/run/secrets/booru_password":    "booru-secret\n",
		"/run/secrets/postgres_password": "processing-secret\n",
		"/run/tls/pg-ca.pem":             a.cert,
		"/run/tls/booru-ca.pem":          a.cert,
		"/run/tls/c.pem":                 a.cert,
		"/run/tls/c.key":                 a.key,
	}
	spy := &spyFS{files: files}
	base := PostgresConfig{Host: "postgres", Port: 6432, Database: "booeluo_processing", User: "booeluo_processing", Schema: "proc",
		SSLMode: "verify-full", SSLRootCert: "/run/tls/pg-ca.pem", SSLCert: "/run/tls/c.pem", SSLKey: "/run/tls/c.key",
		TLSDir: "/run/tls-dir", MaxConns: 40, PasswordFile: "/run/secrets/postgres_password", Password: NewSecret("processing-secret"),
		CNPGSecretDir: "/run/cnpg"}
	s := func(v string) *string { return &v }
	o := PostgresOverride{Database: s("moebooru"), User: s("moebooru"), PasswordFile: s("/run/secrets/booru_password")}
	p, src, warn, err := ResolveBooruPostgres(base, o, BooruResolveOptions{ReadFile: spy.read})
	if err != nil {
		t.Fatal(err)
	}
	if p.Host != "postgres" || p.Port != 6432 || p.SSLMode != "verify-full" || p.SSLRootCert != "/run/tls/pg-ca.pem" ||
		p.Database != "moebooru" || p.User != "moebooru" || p.Schema != "public" || p.MaxConns != 0 ||
		p.Password.Reveal() != "booru-secret" || p.SSLCert != "" || p.SSLKey != "" || p.TLSDir != "" || p.CNPGSecretDir != "" ||
		len(p.TLS.CA) == 0 || len(p.TLS.Cert) != 0 || !p.TLS.Key.Empty() || len(warn) != 0 {
		t.Fatalf("booru = %+v", p)
	}
	if spy.didRead("/run/secrets/postgres_password") || spy.didRead("/run/tls/c.key") || spy.didRead("/run/tls/c.pem") {
		t.Fatalf("processing secrets read: %q", spy.reads)
	}
	for key, want := range map[string]Source{"host": "inherited:postgres.host", "port": "inherited:postgres.port",
		"sslmode": "inherited:postgres.sslmode", "sslrootcert": "inherited:postgres.sslrootcert", "database": "yaml:booru.postgres.database",
		"user": "yaml:booru.postgres.user", "password": "yaml:booru.postgres.password_file", "schema": "default", "max_conns": "default",
		"sslcert": "default", "tls_dir": "default", "cnpg_secret_dir": "default"} {
		if src[key] != want {
			t.Errorf("source %s = %q, want %q", key, src[key], want)
		}
	}

	// Own TLS group: the baseline CA is not inherited; environment wins.
	o2 := o
	o2.SSLRootCert = s("/run/tls/booru-ca.pem")
	env := fakeEnv{"BOOELUO_BOORU_POSTGRES_HOST": "db-booru.internal", "BOOELUO_BOORU_POSTGRES_MAX_CONNS": "5"}
	spy = &spyFS{files: files}
	p, src, warn, err = ResolveBooruPostgres(base, o2, BooruResolveOptions{ReadFile: spy.read, LookupEnv: env.lookup})
	if err != nil {
		t.Fatal(err)
	}
	// A different host with an inherited sslmode is flagged (names only).
	if len(warn) != 1 || !strings.Contains(warn[0], "booru.postgres.sslmode is inherited from postgres") {
		t.Fatalf("warnings = %q", warn)
	}
	if p.Host != "db-booru.internal" || p.MaxConns != 5 || p.SSLRootCert != "/run/tls/booru-ca.pem" || spy.didRead("/run/tls/pg-ca.pem") ||
		src["host"] != "env:BOOELUO_BOORU_POSTGRES_HOST" {
		t.Fatalf("booru = %+v %v", p, src)
	}

	// Booru secret directory.
	dir := writeCNPG(t, map[string]string{"username": "mb", "password": "mb-pw", "host": "booru-rw", "dbname": "moebooru"})
	p, src, _, err = ResolveBooruPostgres(base, PostgresOverride{CNPGSecretDir: &dir}, BooruResolveOptions{ReadFile: files.read})
	if err != nil || p.Host != "booru-rw" || p.User != "mb" || p.Password.Reveal() != "mb-pw" || p.Database != "moebooru" ||
		src["host"] != Source("cnpg:"+dir) {
		t.Fatalf("cnpg: %v %+v", err, p)
	}

	// Required settings are never inherited.
	_, _, _, err = ResolveBooruPostgres(base, PostgresOverride{}, BooruResolveOptions{ReadFile: files.read})
	for _, want := range []string{"booru.postgres.database is required", "booru.postgres.user is required", "booru.postgres password is required"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	_, _, _, err = ResolveBooruPostgres(PostgresConfig{}, o, BooruResolveOptions{ReadFile: files.read})
	if err == nil || !strings.Contains(err.Error(), "booru.postgres.host is required") {
		t.Errorf("no host: %v", err)
	}
	_, _, _, err = ResolveBooruPostgres(base, o, BooruResolveOptions{ReadFile: files.read, LookupEnv: fakeEnv{"BOOELUO_BOORU_POSTGRES_USER": ""}.lookup})
	if err == nil || !strings.Contains(err.Error(), "booru.postgres.user (BOOELUO_BOORU_POSTGRES_USER) is set but empty") {
		t.Errorf("empty env: %v", err)
	}
}

// No secret value appears in Effective output, log arguments, warnings or
// errors.
func TestModulePostgresNoSecretLeak(t *testing.T) {
	a, _ := testPEMs()
	const marker = "leak-marker-7f3a"
	y := withModule(validYAML, "api", "    password: "+marker+"-direct\n    password_file: /run/secrets/api_pg_password\n")
	y = withModule(y, "booru", "    database: moebooru\n    user: moebooru\n    password: "+marker+"-booru\n")
	files := newSpy(y)
	files.files["/run/secrets/api_pg_password"] = marker + "-file\n"
	env := fakeEnv{"BOOELUO_POSTGRES_PASSWORD": marker + "-baseline"}
	cfg, err := loadSpy(RoleAPI, files, env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Postgres.Password.Reveal() != marker+"-file" || len(cfg.Warnings()) != 1 {
		t.Fatalf("password/warnings: %q", cfg.Warnings())
	}
	eff, err := cfg.Effective()
	if err != nil {
		t.Fatal(err)
	}
	var logBuf strings.Builder
	slog.New(slog.NewJSONHandler(&logBuf, nil)).Info("postgres configuration", cfg.PostgresLogArgs()...)
	js, _ := json.Marshal(cfg.EffectivePostgres())
	outs := map[string]string{"effective": string(eff), "log": logBuf.String(), "json": string(js),
		"warnings": strings.Join(cfg.Warnings(), "\n"), "%+v": fmt.Sprintf("%+v", cfg)}
	for name, out := range outs {
		if strings.Contains(out, marker) {
			t.Errorf("%s leaks a secret: %s", name, out)
		}
	}
	for _, want := range []string{"role: api", "source: yaml:api.postgres.password_file", "[REDACTED]"} {
		if !strings.Contains(string(eff), want) {
			t.Errorf("effective output lacks %q:\n%s", want, eff)
		}
	}
	// Top-level sections only: api.booru (the S7a BFF switch) is an api
	// setting, not the booru client section.
	if regexp.MustCompile(`(?m)^(nats|booru):`).Match(eff) {
		t.Errorf("effective output has sections the api does not use:\n%s", eff)
	}
	if !strings.Contains(cfg.Warnings()[0], "api.postgres.password") {
		t.Errorf("warning does not name the module setting: %q", cfg.Warnings())
	}

	// Errors: invalid module secret file content, inline PEM and env.
	bad := newSpy(withModule(validYAML, "api", "    password_file: /run/secrets/api_pg_password\n"))
	bad.files["/run/secrets/api_pg_password"] = marker + "-line1\nline2"
	_, err = loadSpy(RoleAPI, bad, nil)
	if err == nil || strings.Contains(err.Error(), marker) {
		t.Errorf("error leaks or is nil: %v", err)
	}
	_, err = loadSpy(RoleAPI, newSpy(withModule(validYAML, "api", "    sslmode: require\n    sslkey_pem: "+marker+"-pem\n")), nil)
	if err == nil || strings.Contains(err.Error(), marker) {
		t.Errorf("PEM error leaks or is nil: %v", err)
	}
	_, _, _, err = ResolveBooruPostgres(PostgresConfig{Host: "h"}, PostgresOverride{}, BooruResolveOptions{
		LookupEnv: fakeEnv{"BOOELUO_BOORU_POSTGRES_SSLKEY_PEM": marker + "-booru-pem", "BOOELUO_BOORU_POSTGRES_SSLCERT_PEM": a.cert}.lookup})
	if err == nil || strings.Contains(err.Error(), marker) {
		t.Errorf("booru error leaks or is nil: %v", err)
	}
}

// PostgresSources returns a copy; a role without PostgreSQL has none.
func TestPostgresSourcesCopy(t *testing.T) {
	cfg, err := loadSpy(RoleCoordinator, newSpy(validYAML), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.PostgresSources()
	s["host"] = "tampered"
	if cfg.PostgresSources()["host"] != "yaml:postgres.host" {
		t.Fatal("PostgresSources returned shared state")
	}
	if len(cfg.EffectivePostgres()) != len(postgresFields) {
		t.Fatalf("effective settings = %d", len(cfg.EffectivePostgres()))
	}
	if (&Config{}).PostgresSources() != nil || (&Config{}).EffectivePostgres() != nil {
		t.Fatal("zero config has sources")
	}
}
