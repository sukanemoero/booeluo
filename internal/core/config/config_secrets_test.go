package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// yamlBlock renders v as a YAML literal block scalar for key at indent.
func yamlBlock(indent, key, v string) string {
	var b strings.Builder
	b.WriteString(indent + key + ": |\n")
	for _, line := range strings.Split(strings.TrimRight(v, "\n"), "\n") {
		b.WriteString(indent + "  " + line + "\n")
	}
	return b.String()
}

// secretCase is one secret setting configured directly, as a file, or both.
type secretCase struct {
	name string
	role Role
	// direct and file configure the setting on validYAML (YAML or env);
	// strip removes validYAML's own file setting for the direct-only run.
	direct, file func(y string, env fakeEnv) string
	strip        func(string) string
	get          func(*Config) string
	// wantDirect and wantFile are the resolved values.
	wantDirect, wantFile string
}

func TestEverySecretSettingDirectFileBoth(t *testing.T) {
	a, b := testPEMs()
	const pgTLS = "  sslmode: disable\n"
	// The helpers can be applied twice (file, then direct).
	pgYAML := func(y, extra string) string {
		y = strings.Replace(y, pgTLS, "  sslmode: verify-full\n", 1)
		return strings.Replace(y, "  sslmode: verify-full\n", "  sslmode: verify-full\n"+extra, 1)
	}
	natsYAML := func(y, extra string) string {
		if !strings.Contains(y, "url: tls://nats:4222") {
			y = strings.Replace(y, "url: nats://nats:4222", "url: tls://nats:4222", 1)
			y = strings.Replace(y, "  user: processing\n", "  user: processing\n  tls:\n", 1)
		}
		return strings.Replace(y, "  user: processing\n  tls:\n", "  user: processing\n  tls:\n"+extra, 1)
	}
	apiYAML := func(y, extra string) string {
		if !strings.Contains(y, "api:\n  tls:\n") {
			y = strings.Replace(y, "api:\n", "api:\n  tls:\n", 1)
		}
		return strings.Replace(y, "api:\n  tls:\n", "api:\n  tls:\n"+extra, 1)
	}
	noPGPasswordFile := func(y string) string {
		return strings.Replace(y, "  password_file: /run/secrets/postgres_password\n", "", 1)
	}
	noNATSPasswordFile := func(y string) string {
		return strings.Replace(y, "  password_file: /run/secrets/nats_password\n", "", 1)
	}
	noAdminTokenFile := func(y string) string {
		return strings.Replace(y, "      token_file: /run/secrets/api_admin_token\n", "", 1)
	}
	const directToken = "direct-token-0123456789abcdefghijklmnop"

	cases := []secretCase{
		{
			name: "postgres.password yaml", role: RoleMigrate,
			direct: func(y string, _ fakeEnv) string {
				return strings.Replace(y, "  user: booeluo_processing\n", "  user: booeluo_processing\n  password: pg-direct\n", 1)
			},
			strip: noPGPasswordFile,
			file:  func(y string, _ fakeEnv) string { return y },
			get:   func(c *Config) string { return c.Postgres.Password.Reveal() }, wantDirect: "pg-direct", wantFile: "pg-secret-value",
		},
		{
			name: "postgres.password env", role: RoleMigrate,
			direct: func(y string, env fakeEnv) string {
				env["BOOELUO_POSTGRES_PASSWORD"] = "pg-env"
				return noPGPasswordFile(y)
			},
			file: func(y string, env fakeEnv) string {
				env["BOOELUO_POSTGRES_PASSWORD_FILE"] = "/run/secrets/postgres_password"
				return noPGPasswordFile(y)
			},
			get: func(c *Config) string { return c.Postgres.Password.Reveal() }, wantDirect: "pg-env", wantFile: "pg-secret-value",
		},
		{
			name: "nats.password yaml", role: RoleOutbox,
			direct: func(y string, _ fakeEnv) string {
				return strings.Replace(y, "  user: processing\n", "  user: processing\n  password: nats-direct\n", 1)
			},
			strip: noNATSPasswordFile,
			file:  func(y string, _ fakeEnv) string { return y },
			get:   func(c *Config) string { return c.NATS.Password.Reveal() }, wantDirect: "nats-direct", wantFile: "nats-secret-value",
		},
		{
			name: "nats.password env", role: RoleOutbox,
			direct: func(y string, env fakeEnv) string {
				env["BOOELUO_NATS_PASSWORD"] = "nats-env"
				return noNATSPasswordFile(y)
			},
			file: func(y string, env fakeEnv) string {
				env["BOOELUO_NATS_PASSWORD_FILE"] = "/run/secrets/nats_password"
				return noNATSPasswordFile(y)
			},
			get: func(c *Config) string { return c.NATS.Password.Reveal() }, wantDirect: "nats-env", wantFile: "nats-secret-value",
		},
		{
			name: "api principal token yaml", role: RoleAPI,
			direct: func(y string, _ fakeEnv) string {
				return strings.Replace(y, "      role: admin\n", "      role: admin\n      token: "+directToken+"\n", 1)
			},
			strip: noAdminTokenFile,
			file:  func(y string, _ fakeEnv) string { return y },
			get:   func(c *Config) string { return c.API.Principals[0].Token.Reveal() }, wantDirect: directToken, wantFile: testAdminToken,
		},
		{
			name: "api principal token env", role: RoleAPI,
			direct: func(y string, env fakeEnv) string {
				env["BOOELUO_API_PRINCIPAL_ADMIN_TOKEN"] = directToken
				return y
			},
			strip: noAdminTokenFile,
			file: func(y string, env fakeEnv) string {
				env["BOOELUO_API_PRINCIPAL_ADMIN_TOKEN_FILE"] = "/run/secrets/api_admin_token"
				return noAdminTokenFile(y)
			},
			get: func(c *Config) string { return c.API.Principals[0].Token.Reveal() }, wantDirect: directToken, wantFile: testAdminToken,
		},
		{
			name: "postgres.sslrootcert", role: RoleMigrate,
			direct: func(y string, _ fakeEnv) string { return pgYAML(y, yamlBlock("  ", "sslrootcert_pem", b.cert)) },
			file:   func(y string, _ fakeEnv) string { return pgYAML(y, "  sslrootcert: /run/tls/ca.pem\n") },
			get:    func(c *Config) string { return string(c.Postgres.TLS.CA) }, wantDirect: b.cert, wantFile: a.cert,
		},
		{
			name: "postgres.sslrootcert env", role: RoleMigrate,
			direct: func(y string, env fakeEnv) string {
				env["BOOELUO_POSTGRES_SSLROOTCERT_PEM"] = b.cert
				return pgYAML(y, "")
			},
			file: func(y string, env fakeEnv) string {
				env["BOOELUO_POSTGRES_SSLROOTCERT"] = "/env/ca.pem"
				return pgYAML(y, "")
			},
			get: func(c *Config) string { return string(c.Postgres.TLS.CA) }, wantDirect: b.cert, wantFile: a.cert,
		},
		{
			name: "postgres.sslcert", role: RoleMigrate,
			direct: func(y string, _ fakeEnv) string {
				return pgYAML(y, yamlBlock("  ", "sslcert_pem", b.cert)+yamlBlock("  ", "sslkey_pem", b.key))
			},
			file: func(y string, _ fakeEnv) string {
				return pgYAML(y, "  sslcert: /run/tls/client.pem\n  sslkey: /run/tls/client.key\n")
			},
			get: func(c *Config) string { return string(c.Postgres.TLS.Cert) + c.Postgres.TLS.Key.Reveal() }, wantDirect: b.cert + b.key, wantFile: a.cert + a.key,
		},
		{
			name: "postgres.sslcert env", role: RoleMigrate,
			direct: func(y string, env fakeEnv) string {
				env["BOOELUO_POSTGRES_SSLCERT_PEM"], env["BOOELUO_POSTGRES_SSLKEY_PEM"] = b.cert, b.key
				return pgYAML(y, "")
			},
			file: func(y string, env fakeEnv) string {
				env["BOOELUO_POSTGRES_SSLCERT"], env["BOOELUO_POSTGRES_SSLKEY"] = "/env/client.pem", "/env/client.key"
				return pgYAML(y, "")
			},
			get: func(c *Config) string { return string(c.Postgres.TLS.Cert) + c.Postgres.TLS.Key.Reveal() }, wantDirect: b.cert + b.key, wantFile: a.cert + a.key,
		},
		{
			name: "nats.tls.ca", role: RoleOutbox,
			direct: func(y string, _ fakeEnv) string { return natsYAML(y, yamlBlock("    ", "ca", b.cert)) },
			file:   func(y string, _ fakeEnv) string { return natsYAML(y, "    ca_file: /run/tls/ca.pem\n") },
			get:    func(c *Config) string { return string(c.NATS.TLS.Material.CA) }, wantDirect: b.cert, wantFile: a.cert,
		},
		{
			name: "nats.tls cert/key env", role: RoleOutbox,
			direct: func(y string, env fakeEnv) string {
				env["BOOELUO_NATS_TLS_CERT"], env["BOOELUO_NATS_TLS_KEY"] = b.cert, b.key
				return natsYAML(y, "")
			},
			file: func(y string, env fakeEnv) string {
				env["BOOELUO_NATS_TLS_CERT_FILE"], env["BOOELUO_NATS_TLS_KEY_FILE"] = "/env/c.pem", "/env/c.key"
				return natsYAML(y, "    server_name: nats\n")
			},
			get: func(c *Config) string { return string(c.NATS.TLS.Material.Cert) + c.NATS.TLS.Material.Key.Reveal() }, wantDirect: b.cert + b.key, wantFile: a.cert + a.key,
		},
		{
			name: "api.tls cert/key yaml", role: RoleAPI,
			direct: func(y string, _ fakeEnv) string {
				return apiYAML(y, yamlBlock("    ", "cert", b.cert)+yamlBlock("    ", "key", b.key))
			},
			file: func(y string, _ fakeEnv) string {
				return apiYAML(y, "    cert_file: /run/tls/api.pem\n    key_file: /run/tls/api.key\n")
			},
			get: func(c *Config) string { return string(c.API.TLS.Material.Cert) + c.API.TLS.Material.Key.Reveal() }, wantDirect: b.cert + b.key, wantFile: a.cert + a.key,
		},
		{
			name: "api.tls cert/key env", role: RoleAPI,
			direct: func(y string, env fakeEnv) string {
				env["BOOELUO_API_TLS_CERT"], env["BOOELUO_API_TLS_KEY"] = b.cert, b.key
				return y
			},
			file: func(y string, env fakeEnv) string {
				env["BOOELUO_API_TLS_CERT_FILE"], env["BOOELUO_API_TLS_KEY_FILE"] = "/env/api.pem", "/env/api.key"
				return y
			},
			get: func(c *Config) string { return string(c.API.TLS.Material.Cert) + c.API.TLS.Material.Key.Reveal() }, wantDirect: b.cert + b.key, wantFile: a.cert + a.key,
		},
	}

	load := func(t *testing.T, role Role, y string, env fakeEnv) *Config {
		t.Helper()
		cfg, err := Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: baseFS(y).read})
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		return cfg
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := fakeEnv{}
			base := validYAML
			if tc.strip != nil {
				base = tc.strip(base)
			}
			cfg := load(t, tc.role, tc.direct(base, env), env)
			if got := tc.get(cfg); got != tc.wantDirect {
				t.Fatalf("direct: got %q", got)
			}
			if w := cfg.Warnings(); len(w) != 0 {
				t.Fatalf("direct: warnings %q", w)
			}

			env = fakeEnv{}
			cfg = load(t, tc.role, tc.file(validYAML, env), env)
			if got := tc.get(cfg); got != tc.wantFile {
				t.Fatalf("file: got %q", got)
			}
			if w := cfg.Warnings(); len(w) != 0 {
				t.Fatalf("file: warnings %q", w)
			}

			// Both: the file wins, one warning per overridden setting
			// naming it, never a value.
			env = fakeEnv{}
			y := tc.file(validYAML, env)
			y = tc.direct(y, env)
			cfg = load(t, tc.role, y, env)
			if got := tc.get(cfg); got != tc.wantFile {
				t.Fatalf("both: got %q, want the file's value", got)
			}
			w := cfg.Warnings()
			if len(w) == 0 {
				t.Fatal("both: no warning")
			}
			for _, msg := range w {
				if !strings.Contains(msg, "file and direct value are both configured; using the file") {
					t.Errorf("warning = %q", msg)
				}
				for _, v := range []string{tc.wantDirect, tc.wantFile, "BEGIN"} {
					if strings.Contains(msg, v) {
						t.Errorf("warning leaks a value: %q", msg)
					}
				}
			}
		})
	}
}

func TestInlineSecretsNeverLeak(t *testing.T) {
	a, _ := testPEMs()
	y := strings.Replace(validYAML, "  password_file: /run/secrets/postgres_password\n", "  password: inline-pg-s3cr3t\n", 1)
	y = strings.Replace(y, "  sslmode: disable\n", "  sslmode: require\n"+yamlBlock("  ", "sslcert_pem", a.cert)+yamlBlock("  ", "sslkey_pem", a.key), 1)
	cfg, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(y).read})
	if err != nil {
		t.Fatal(err)
	}
	var logBuf strings.Builder
	slog.New(slog.NewJSONHandler(&logBuf, nil)).Info("cfg", "config", cfg)
	j, _ := json.Marshal(cfg)
	keyBody := strings.Split(a.key, "\n")[1]
	for name, out := range map[string]string{"%+v": fmt.Sprintf("%+v", cfg), "%#v": fmt.Sprintf("%#v", cfg), "json": string(j), "slog": logBuf.String()} {
		if strings.Contains(out, "inline-pg-s3cr3t") || strings.Contains(out, keyBody) {
			t.Errorf("%s leaks a secret", name)
		}
	}
	// A malformed inline key never appears in the error.
	bad := strings.Replace(y, keyBody, "bm90LWEta2V5LXMzY3IzdA==", 1)
	_, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(bad).read})
	if err == nil || strings.Contains(err.Error(), "bm90LWEta2V5") {
		t.Fatalf("malformed key: %v", err)
	}
}

// writeCNPG creates a CloudNativePG-style app secret directory in the
// Kubernetes volume layout (..data symlinks).
func writeCNPG(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	ts := filepath.Join(dir, "..2026_12_06_00_00_00.000000001")
	if err := os.Mkdir(ts, 0o700); err != nil {
		t.Fatal(err)
	}
	for k, v := range files {
		if err := os.WriteFile(filepath.Join(ts, k), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join("..data", k), filepath.Join(dir, k)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Base(ts), filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCNPGSecretDir(t *testing.T) {
	dir := writeCNPG(t, map[string]string{
		"username": "app", "user": "app", "password": "cnpg-pw", "host": "cluster-rw", "port": "6432", "dbname": "appdb",
		"uri": "postgresql://app:cnpg-pw@cluster-rw:6432/appdb", "pgpass": "x", "jdbc-uri": "y", "fqdn-uri": "z", "fqdn-jdbc-uri": "w",
	})
	// Only the secret directory: everything comes from it.
	minimal := "postgres:\n  cnpg_secret_dir: " + dir + "\n"
	cfg, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(minimal).read})
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Postgres
	if p.Host != "cluster-rw" || p.Port != 6432 || p.Database != "appdb" || p.User != "app" || p.Password.Reveal() != "cnpg-pw" {
		t.Fatalf("filled = %+v", p)
	}
	if len(cfg.Warnings()) != 0 {
		t.Fatalf("warnings = %q", cfg.Warnings())
	}

	// Env variable for the directory.
	cfg, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml",
		LookupEnv: fakeEnv{"BOOELUO_POSTGRES_CNPG_SECRET_DIR": dir}.lookup, ReadFile: baseFS("log:\n  level: info\n").read})
	if err != nil || cfg.Postgres.Host != "cluster-rw" {
		t.Fatalf("env dir: %v", err)
	}

	// Explicit YAML wins over the directory (validYAML sets host, port,
	// database, user and password_file).
	withDir := strings.Replace(validYAML, "  max_conns: 4\n", "  max_conns: 4\n  cnpg_secret_dir: "+dir+"\n", 1)
	cfg, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(withDir).read})
	if err != nil {
		t.Fatal(err)
	}
	p = cfg.Postgres
	if p.Host != "postgres" || p.Port != 5432 || p.Database != "booeluo_processing" || p.User != "booeluo_processing" ||
		p.Password.Reveal() != "pg-secret-value" {
		t.Fatalf("explicit YAML must win: %+v", p)
	}

	// Explicit environment wins; unset settings come from the directory.
	cfg, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml",
		LookupEnv: fakeEnv{"BOOELUO_POSTGRES_HOST": "db.override", "BOOELUO_POSTGRES_PASSWORD": "env-pw"}.lookup,
		ReadFile:  baseFS(minimal).read})
	if err != nil {
		t.Fatal(err)
	}
	p = cfg.Postgres
	if p.Host != "db.override" || p.Port != 6432 || p.User != "app" || p.Password.Reveal() != "env-pw" {
		t.Fatalf("env precedence: %+v", p)
	}
	// An explicit default-valued port (5432) still wins over the directory.
	cfg, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup,
		ReadFile: baseFS(minimal + "  port: 5432\n").read})
	if err != nil || cfg.Postgres.Port != 5432 {
		t.Fatalf("explicit port: %v %+v", err, cfg)
	}

	// Errors: missing directory, invalid content; roles without PostgreSQL
	// never read it.
	for name, d := range map[string]string{
		"missing":     filepath.Join(dir, "nope"),
		"no password": writeCNPG(t, map[string]string{"username": "app"}),
		"bad port":    writeCNPG(t, map[string]string{"username": "app", "password": "x", "port": "0"}),
		"host list":   writeCNPG(t, map[string]string{"username": "app", "password": "x", "host": "a,b"}),
	} {
		_, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup,
			ReadFile: baseFS("postgres:\n  cnpg_secret_dir: " + d + "\n").read})
		if err == nil || !strings.Contains(err.Error(), "postgres.cnpg_secret_dir") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTLSDirectories(t *testing.T) {
	a, b := testPEMs()
	tlsDir := writeCNPG(t, map[string]string{"ca.crt": a.cert, "tls.crt": a.cert, "tls.key": a.key})

	// PostgreSQL: tls_dir provides all three; not file-only.
	y := strings.Replace(validYAML, "  sslmode: disable\n", "  sslmode: verify-full\n  tls_dir: "+tlsDir+"\n", 1)
	cfg, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(y).read})
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Postgres.TLS
	if string(m.CA) != a.cert || string(m.Cert) != a.cert || m.Key.Reveal() != a.key || m.FilesOnly() || len(cfg.Warnings()) != 0 {
		t.Fatalf("pg tls_dir = %+v %q", m, cfg.Warnings())
	}

	// A file setting wins over the directory key, which wins over inline.
	y2 := strings.Replace(y, "  tls_dir:", "  sslrootcert: /run/tls/other-ca.pem\n"+yamlBlock("  ", "sslrootcert_pem", b.cert)+"  tls_dir:", 1)
	files := baseFS(y2)
	files["/run/tls/other-ca.pem"] = b.cert
	cfg, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: files.read})
	if err != nil {
		t.Fatal(err)
	}
	if string(cfg.Postgres.TLS.CA) != b.cert || cfg.Postgres.TLS.CAFile != "/run/tls/other-ca.pem" || len(cfg.Warnings()) != 1 ||
		!strings.Contains(cfg.Warnings()[0], "postgres.sslrootcert: file and secret directory key ca.crt and direct value") {
		t.Fatalf("file over dir: %q", cfg.Warnings())
	}
	y3 := strings.Replace(y, "  tls_dir:", yamlBlock("  ", "sslrootcert_pem", b.cert)+"  tls_dir:", 1)
	cfg, err = Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(y3).read})
	if err != nil || string(cfg.Postgres.TLS.CA) != a.cert || len(cfg.Warnings()) != 1 {
		t.Fatalf("dir over inline: %v %q", err, cfg.Warnings())
	}

	// NATS and API via environment.
	env := fakeEnv{"BOOELUO_NATS_URL": "tls://nats:4222", "BOOELUO_NATS_TLS_DIR": tlsDir}
	cfg, err = Load(LoadOptions{Role: RoleOutbox, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: baseFS(validYAML).read})
	if err != nil || len(cfg.NATS.TLS.Material.CA) == 0 || len(cfg.NATS.TLS.Material.Cert) == 0 {
		t.Fatalf("nats dir: %v", err)
	}
	cfg, err = Load(LoadOptions{Role: RoleAPI, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{"BOOELUO_API_TLS_DIR": tlsDir}.lookup,
		ReadFile: baseFS(validYAML).read})
	if err != nil || !cfg.API.TLS.Enabled() || len(cfg.API.TLS.Material.Cert) == 0 || cfg.API.TLS.Material.CA != nil {
		t.Fatalf("api dir: %v", err)
	}

	// Invalid directories.
	caOnly := writeCNPG(t, map[string]string{"ca.crt": a.cert})
	for name, tc := range map[string]struct {
		role Role
		env  fakeEnv
		want string
	}{
		"missing dir":           {RoleAPI, fakeEnv{"BOOELUO_API_TLS_DIR": "/nonexistent-booeluo"}, "api.tls"},
		"empty dir":             {RoleAPI, fakeEnv{"BOOELUO_API_TLS_DIR": t.TempDir()}, "contains none of"},
		"api ca only":           {RoleAPI, fakeEnv{"BOOELUO_API_TLS_DIR": caOnly}, "contains none of tls.crt, tls.key (ca.crt is not used here)"},
		"cert without key":      {RoleAPI, fakeEnv{"BOOELUO_API_TLS_DIR": writeCNPG(t, map[string]string{"tls.crt": a.cert})}, "api.tls: certificate and key must be set together"},
		"mismatched in dir":     {RoleAPI, fakeEnv{"BOOELUO_API_TLS_DIR": writeCNPG(t, map[string]string{"tls.crt": a.cert, "tls.key": b.key})}, "certificate/key pair"},
		"pg dir with disable":   {RoleMigrate, fakeEnv{"BOOELUO_POSTGRES_TLS_DIR": caOnly}, "sslmode is disable"},
		"nats dir with nats://": {RoleOutbox, fakeEnv{"BOOELUO_NATS_TLS_DIR": caOnly}, "does not use the tls:// scheme"},
	} {
		_, err := Load(LoadOptions{Role: tc.role, Path: "/etc/booeluo/config.yaml", LookupEnv: tc.env.lookup, ReadFile: baseFS(validYAML).read})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
}

// TestLocalExampleConfig ensures the committed local Compose template
// (deploy/config/booeluo.local.example.yaml) stays loadable for every role.
func TestLocalExampleConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, v string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	env := fakeEnv{
		"BOOELUO_POSTGRES_PASSWORD_FILE":          write("pg", "test-only\n"),
		"BOOELUO_NATS_PASSWORD_FILE":              write("nats", "test-only\n"),
		"BOOELUO_API_PRINCIPAL_ADMIN_TOKEN_FILE":  write("admin", testAdminToken+"\n"),
		"BOOELUO_API_PRINCIPAL_CLIENT_TOKEN_FILE": write("client", testClientToken+"\n"),
	}
	for _, role := range []Role{RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate} {
		cfg, err := Load(LoadOptions{Role: role, Path: "../../../deploy/config/booeluo.local.example.yaml", LookupEnv: env.lookup})
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if len(cfg.Warnings()) != 0 {
			t.Fatalf("%s: warnings %q", role, cfg.Warnings())
		}
	}
}

// A numeric YAML scalar is a valid direct secret value (decoded as text).
func TestNumericDirectSecret(t *testing.T) {
	y := strings.Replace(validYAML, "  password_file: /run/secrets/postgres_password\n", "  password: 123456789\n", 1)
	cfg, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(y).read})
	if err != nil || cfg.Postgres.Password.Reveal() != "123456789" {
		t.Fatalf("numeric password: %v", err)
	}
}

// A half-populated TLS directory is accepted when file or inline settings
// supply the missing part (per-item precedence); pairing is checked on the
// final material only.
func TestTLSDirectoryHalfWithOverrides(t *testing.T) {
	a, _ := testPEMs()
	certOnly := writeCNPG(t, map[string]string{"tls.crt": a.cert})
	keyOnly := writeCNPG(t, map[string]string{"tls.key": a.key})
	for name, env := range map[string]fakeEnv{
		"dir cert + key file":    {"BOOELUO_API_TLS_DIR": certOnly, "BOOELUO_API_TLS_KEY_FILE": "/run/tls/api.key"},
		"dir key + cert file":    {"BOOELUO_API_TLS_DIR": keyOnly, "BOOELUO_API_TLS_CERT_FILE": "/run/tls/api.pem"},
		"dir cert + inline key":  {"BOOELUO_API_TLS_DIR": certOnly, "BOOELUO_API_TLS_KEY": a.key},
		"dir key + inline cert":  {"BOOELUO_API_TLS_DIR": keyOnly, "BOOELUO_API_TLS_CERT": a.cert},
		"files override all dir": {"BOOELUO_API_TLS_DIR": certOnly, "BOOELUO_API_TLS_CERT_FILE": "/run/tls/api.pem", "BOOELUO_API_TLS_KEY_FILE": "/run/tls/api.key"},
	} {
		cfg, err := Load(LoadOptions{Role: RoleAPI, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: baseFS(validYAML).read})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(cfg.API.TLS.Material.Cert) != a.cert || cfg.API.TLS.Material.Key.Reveal() != a.key {
			t.Fatalf("%s: material not combined", name)
		}
	}
	// PostgreSQL: CA from the directory, client pair from files.
	caOnly := writeCNPG(t, map[string]string{"ca.crt": a.cert, "tls.crt": a.cert})
	y := strings.Replace(validYAML, "  sslmode: disable\n", "  sslmode: verify-full\n  tls_dir: "+caOnly+"\n  sslkey: /run/tls/client.key\n", 1)
	cfg, err := Load(LoadOptions{Role: RoleMigrate, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: baseFS(y).read})
	if err != nil || len(cfg.Postgres.TLS.CA) == 0 || cfg.Postgres.TLS.Key.Empty() {
		t.Fatalf("pg half dir: %v", err)
	}
	// Still unpaired after all sources: rejected.
	_, err = Load(LoadOptions{Role: RoleAPI, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{"BOOELUO_API_TLS_DIR": certOnly}.lookup,
		ReadFile: baseFS(validYAML).read})
	if err == nil || !strings.Contains(err.Error(), "must be set together") {
		t.Fatalf("unpaired: %v", err)
	}
}

// A CA-only source for the api listener fails early with a clear message.
func TestAPITLSCAOnlyRejected(t *testing.T) {
	a, _ := testPEMs()
	caOnly := writeCNPG(t, map[string]string{"ca.crt": a.cert})
	_, err := Load(LoadOptions{Role: RoleAPI, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{"BOOELUO_API_TLS_DIR": caOnly}.lookup,
		ReadFile: baseFS(validYAML).read})
	if err == nil || !strings.Contains(err.Error(), "api.tls") || !strings.Contains(err.Error(), "ca.crt is not used") {
		t.Fatalf("ca-only api dir: %v", err)
	}
}
