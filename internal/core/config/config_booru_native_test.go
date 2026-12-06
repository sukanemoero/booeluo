package config

import (
	"net/url"
	"strings"
	"testing"
)

// Tests of the deployment-only boundary: LoadBooruNative,
// resolveBooruMigration and NativeDatabaseURL.

const nativeYAML = `postgres:
  host: postgres
  port: 6432
  database: booeluo_processing
  user: booeluo_processing
  sslmode: verify-full
  sslrootcert: /run/tls/pg-ca.pem
  password_file: /run/secrets/postgres_password
  sslcert: /run/tls/pg-client.pem
  sslkey: /run/tls/pg-client.key
nats:
  url: nats://nats:4222
  user: processing
  password_file: /run/secrets/nats_password
api:
  principals:
    - name: admin
      role: admin
      token_file: /run/secrets/api_admin_token
booru:
  enabled: true
  instance_id: main
  public_url: https://booru.example.org
  endpoint: http://moebooru:3000
  auth:
    username: bot
    api_key_file: /run/secrets/booru_api_key
  postgres:
    database: moebooru
    user: moebooru
    password_file: /run/secrets/booru_password
  migration:
    postgres:
      user: moebooru_owner
      password_file: /run/secrets/booru_migration_password
`

// processingSecrets are never read by the native boundary.
var processingSecrets = []string{"/run/secrets/postgres_password", "/run/secrets/nats_password", "/run/secrets/api_admin_token",
	"/run/tls/pg-client.pem", "/run/tls/pg-client.key", "/run/secrets/booru_api_key"}

func nativeSpy(yaml string) *spyFS {
	a, _ := testPEMs()
	return &spyFS{files: fakeFS{
		"/etc/booeluo/config.yaml":               yaml,
		"/run/secrets/postgres_password":         "processing-secret\n",
		"/run/secrets/nats_password":             "nats-secret\n",
		"/run/secrets/api_admin_token":           testAdminToken,
		"/run/secrets/booru_api_key":             "api-key\n",
		"/run/secrets/booru_password":            "booru-runtime-secret\n",
		"/run/secrets/booru_migration_password":  "booru-migration-secret\n",
		"/run/secrets/booru_migration_password2": "other-migration-secret\n",
		"/run/tls/pg-ca.pem":                     a.cert,
		"/run/tls/booru-ca.pem":                  a.cert,
		"/run/tls/pg-client.pem":                 a.cert,
		"/run/tls/pg-client.key":                 a.key,
	}}
}

func loadNative(t *testing.T, yaml string, env fakeEnv, migration bool) (*BooruNative, *spyFS, *spyEnv, error) {
	t.Helper()
	spy := nativeSpy(yaml)
	if env == nil {
		env = fakeEnv{}
	}
	se := &spyEnv{env: env}
	n, err := LoadBooruNative(BooruNativeOptions{Path: "/etc/booeluo/config.yaml", LookupEnv: se.lookup, ReadFile: spy.read, Migration: migration})
	return n, spy, se, err
}

func TestLoadBooruNativeRuntime(t *testing.T) {
	n, spy, env, err := loadNative(t, nativeYAML, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	r := n.Runtime
	if n.InstanceID != "main" || n.PublicURL != "https://booru.example.org" || n.Migration != nil ||
		r.Host != "postgres" || r.Port != 6432 || r.Database != "moebooru" || r.User != "moebooru" || r.Schema != "public" ||
		r.SSLMode != "verify-full" || r.Password.Reveal() != "booru-runtime-secret" || r.TLS.CAFile != "/run/tls/pg-ca.pem" ||
		len(r.TLS.Cert) != 0 || !r.TLS.Key.Empty() {
		t.Fatalf("native = %+v", n)
	}
	for _, f := range append(processingSecrets, "/run/secrets/booru_migration_password") {
		if spy.didRead(f) {
			t.Errorf("read %s", f)
		}
	}
	for _, name := range env.looked {
		for _, forbidden := range []string{"BOOELUO_POSTGRES_PASSWORD", "BOOELUO_POSTGRES_USER", "BOOELUO_POSTGRES_DATABASE",
			"BOOELUO_NATS_", "BOOELUO_API_", "BOOELUO_BOORU_AUTH_", "BOOELUO_BOORU_MIGRATION_"} {
			if strings.HasPrefix(name, forbidden) {
				t.Errorf("looked up %s", name)
			}
		}
	}
	if n.Sources["host"] != "inherited:postgres.host" || n.Sources["password"] != "yaml:booru.postgres.password_file" {
		t.Errorf("sources = %v", n.Sources)
	}

	// Baseline endpoint settings from the environment are inherited; the
	// baseline credentials from the environment are not even looked up.
	n, _, _, err = loadNative(t, nativeYAML, fakeEnv{"BOOELUO_POSTGRES_HOST": "pg-env", "BOOELUO_POSTGRES_PORT": "7000",
		"BOOELUO_POSTGRES_SSLMODE": "require", "BOOELUO_POSTGRES_SSLROOTCERT": "/run/tls/booru-ca.pem"}, false)
	if err != nil || n.Runtime.Host != "pg-env" || n.Runtime.Port != 7000 || n.Runtime.SSLMode != "require" || n.Runtime.TLS.CAFile != "/run/tls/booru-ca.pem" {
		t.Fatalf("env baseline: %v %+v", err, n)
	}
	_, _, _, err = loadNative(t, nativeYAML, fakeEnv{"BOOELUO_POSTGRES_PORT": "x"}, false)
	if err == nil || !strings.Contains(err.Error(), "BOOELUO_POSTGRES_PORT") {
		t.Fatalf("bad port: %v", err)
	}
	// Runtime env overrides of booru.postgres.
	n, _, _, err = loadNative(t, nativeYAML, fakeEnv{"BOOELUO_BOORU_POSTGRES_HOST": "db-booru"}, false)
	if err != nil || n.Runtime.Host != "db-booru" {
		t.Fatalf("booru env: %v", err)
	}
}

func TestLoadBooruNativeErrors(t *testing.T) {
	for _, tc := range []struct{ yaml, want string }{
		{strings.Replace(nativeYAML, "    user: moebooru\n", "    user: moebooru\n    schema: booru\n", 1), "booru.postgres.schema \"booru\" is not supported"},
		{strings.Replace(nativeYAML, "    database: moebooru\n", "", 1), "booru.postgres.database is required"},
		{nativeYAML + "unknown: 1\n", "parse"},
		{"", "parse"},
	} {
		_, _, _, err := loadNative(t, tc.yaml, nil, false)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q: %v", tc.want, err)
		}
	}
	if _, err := LoadBooruNative(BooruNativeOptions{}); err == nil {
		t.Error("no path accepted")
	}
	if _, err := LoadBooruNative(BooruNativeOptions{Path: "/nonexistent/booeluo.yaml", LookupEnv: fakeEnv{}.lookup}); err == nil {
		t.Error("missing file accepted")
	}
}

func TestLoadBooruNativeMigration(t *testing.T) {
	n, spy, _, err := loadNative(t, nativeYAML, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	m := n.Migration
	if m == nil || m.User != "moebooru_owner" || m.Password.Reveal() != "booru-migration-secret" || m.Host != "postgres" || m.Port != 6432 ||
		m.Database != "moebooru" || m.Schema != "public" || m.SSLMode != "verify-full" || m.TLS.CAFile != "/run/tls/pg-ca.pem" {
		t.Fatalf("migration = %+v", m)
	}
	for _, f := range processingSecrets {
		if spy.didRead(f) {
			t.Errorf("read %s", f)
		}
	}
	// Environment, own TLS group (CA not inherited).
	n, spy, _, err = loadNative(t, nativeYAML, fakeEnv{"BOOELUO_BOORU_MIGRATION_POSTGRES_USER": "owner2",
		"BOOELUO_BOORU_MIGRATION_POSTGRES_PASSWORD_FILE": "/run/secrets/booru_migration_password2",
		"BOOELUO_BOORU_MIGRATION_POSTGRES_SSLROOTCERT":   "/run/tls/booru-ca.pem"}, true)
	if err != nil || n.Migration.User != "owner2" || n.Migration.Password.Reveal() != "other-migration-secret" ||
		n.Migration.TLS.CAFile != "/run/tls/booru-ca.pem" || spy.didRead("/run/secrets/booru_migration_password") {
		t.Fatalf("env: %v %+v", err, n)
	}
	// CloudNativePG directory supplies user and password.
	dir := writeCNPG(t, map[string]string{"username": "cnpg_owner", "password": "cnpg-pw"})
	y := strings.Replace(nativeYAML, "      user: moebooru_owner\n      password_file: /run/secrets/booru_migration_password\n",
		"      cnpg_secret_dir: "+dir+"\n", 1)
	n, _, _, err = loadNative(t, y, nil, true)
	if err != nil || n.Migration.User != "cnpg_owner" || n.Migration.Password.Reveal() != "cnpg-pw" {
		t.Fatalf("cnpg: %v %+v", err, n)
	}

	for _, tc := range []struct {
		yaml string
		env  fakeEnv
		want string
	}{
		{strings.Replace(nativeYAML, "      user: moebooru_owner\n", "", 1), nil, "booru.migration.postgres.user is required"},
		{strings.Replace(nativeYAML, "      user: moebooru_owner\n", "      user: moebooru\n", 1), nil, "must differ from booru.postgres.user"},
		{strings.Replace(nativeYAML, "      password_file: /run/secrets/booru_migration_password\n", "", 1), nil, "booru.migration.postgres password is required"},
		{strings.Replace(nativeYAML, "      user: moebooru_owner\n", "      user: moebooru_owner\n      database: other\n", 1), nil, "must use the database and schema of booru.postgres"},
		{nativeYAML, fakeEnv{"BOOELUO_BOORU_MIGRATION_POSTGRES_PORT": "x"}, "booru.migration.postgres.port"},
		{strings.Replace(nativeYAML, "/run/secrets/booru_migration_password", "/run/secrets/absent", 1), nil, "booru.migration.postgres.password: read file"},
	} {
		_, _, _, err := loadNative(t, tc.yaml, tc.env, true)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q: %v", tc.want, err)
		}
		if err != nil && (strings.Contains(err.Error(), "booru-migration-secret") || strings.Contains(err.Error(), "booru-runtime-secret")) {
			t.Errorf("error leaks a password: %v", err)
		}
	}
	// Without -migration a broken migration block is not even resolved.
	if _, _, _, err := loadNative(t, strings.Replace(nativeYAML, "      user: moebooru_owner\n", "", 1), nil, false); err != nil {
		t.Errorf("migration resolved without Migration: %v", err)
	}
}

func TestResolveBooruMigrationDirect(t *testing.T) {
	rt := PostgresConfig{Host: "h", Port: 5432, Database: "moebooru", Schema: "public", SSLMode: "disable", User: "moebooru"}
	s := func(v string) *string { return &v }
	pw := NewSecret("inline-pw")
	m, err := resolveBooruMigration(rt, PostgresOverride{User: s("owner"), Password: &pw}, fakeEnv{}.lookup, fakeFS{}.read)
	if err != nil || m.User != "owner" || m.Password.Reveal() != "inline-pw" || m.Host != "h" || m.MaxConns != 0 || m.TLSDir != "" {
		t.Fatalf("%+v %v", m, err)
	}
	// Credentials are never inherited from the runtime connection.
	rt.Password = NewSecret("runtime-pw")
	if _, err := resolveBooruMigration(rt, PostgresOverride{User: s("owner")}, fakeEnv{}.lookup, fakeFS{}.read); err == nil ||
		!strings.Contains(err.Error(), "password is required") {
		t.Fatalf("inherited password: %v", err)
	}
}

func TestNativeDatabaseURL(t *testing.T) {
	p := PostgresConfig{Host: "db-booru", Port: 5433, Database: "moebooru", User: "moe booru", SSLMode: "verify-full",
		Password: NewSecret("p@ss:w/rd?#%"), TLS: TLSMaterial{CA: []byte("x"), CAFile: "/run/tls/ca.pem"}}
	s, err := NativeDatabaseURL(p)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	pw, _ := u.User.Password()
	q := u.Query()
	if u.Scheme != "postgres" || u.Host != "db-booru:5433" || u.Path != "/moebooru" || u.User.Username() != "moe booru" || pw != "p@ss:w/rd?#%" ||
		q.Get("sslmode") != "verify-full" || q.Get("sslrootcert") != "/run/tls/ca.pem" || q.Has("sslcert") || q.Has("sslkey") {
		t.Fatalf("url = %v", u.Redacted())
	}
	p.TLS.Cert, p.TLS.CertFile, p.TLS.Key, p.TLS.KeyFile = []byte("c"), "/run/tls/c.pem", NewSecret("k"), "/run/tls/c.key"
	s, _ = NativeDatabaseURL(p)
	u, _ = url.Parse(s)
	if u.Query().Get("sslcert") != "/run/tls/c.pem" || u.Query().Get("sslkey") != "/run/tls/c.key" {
		t.Fatalf("client cert: %v", u.Redacted())
	}
	// IPv6 host.
	s, _ = NativeDatabaseURL(PostgresConfig{Host: "::1", Port: 5432, Database: "d", User: "u", SSLMode: "disable", Password: NewSecret("p")})
	if u, err := url.Parse(s); err != nil || u.Hostname() != "::1" {
		t.Errorf("ipv6: %v %v", s != "", err)
	}
	// Inline PEM is refused (the native client reads files).
	for name, tlsm := range map[string]TLSMaterial{
		"ca":   {CA: []byte("x")},
		"cert": {Cert: []byte("c"), Key: NewSecret("k"), KeyFile: "/k"},
		"key":  {Cert: []byte("c"), CertFile: "/c", Key: NewSecret("k")},
	} {
		p := PostgresConfig{Host: "h", Port: 1, Database: "d", User: "u", SSLMode: "require", Password: NewSecret("secret-pw"), TLS: tlsm}
		if _, err := NativeDatabaseURL(p); err == nil || strings.Contains(err.Error(), "secret-pw") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
