package config

import (
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Tests of the Booru HTTP client settings (booru.* except the native
// database blocks), resolved only for roles requiring DependencyBooru.

const booruKeyValue = "booru-api-key-LEAKMARKER"

// booruClientYAML is a booru block with every client setting plus the
// native database blocks (which no role may resolve).
const booruClientYAML = `booru:
  enabled: true
  adapter: moebooru
  instance_id: main-booru
  endpoint: https://booru.internal:3443/mb
  public_url: https://booru.example.org
  auth:
    username: booeluo_bot
    api_key_file: /run/secrets/booru_api_key
  http:
    connect_timeout: 3s
    request_timeout: 20s
    upload_timeout: 2m
    max_upload_bytes: 1048576
    max_original_bytes: 2097152
    max_response_bytes: 65536
  tls:
    ca_file: /run/tls/booru-ca.pem
    server_name: booru.internal
  postgres:
    host: db-booru
    database: moebooru
    user: moebooru
    password_file: /run/secrets/booru_password
  migration:
    postgres:
      user: moebooru_owner
      password_file: /run/secrets/booru_migration_password
`

func booruSpy(yaml string) *spyFS {
	s := newSpy(yaml)
	a, _ := testPEMs()
	s.files["/run/secrets/booru_api_key"] = booruKeyValue + "\n"
	s.files["/run/secrets/booru_api_key_env"] = "env-file-key\n"
	s.files["/run/secrets/booru_migration_password"] = "migration-secret\n"
	s.files["/run/tls/booru-ca.pem"] = a.cert
	return s
}

func loadBooru(role Role, files *spyFS, env *spyEnv, also ...Dependency) (*Config, error) {
	if env == nil {
		env = &spyEnv{env: fakeEnv{}}
	}
	return Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: files.read, AlsoRequire: also})
}

var booruSecretFiles = []string{"/run/secrets/booru_api_key", "/run/secrets/booru_api_key_env", "/run/secrets/booru_password",
	"/run/secrets/booru_migration_password", "/run/tls/booru-ca.pem"}

// No role requires the Booru yet: Load never looks up a BOOELUO_BOORU_*
// variable, reads a Booru secret or keeps a Booru setting.
func TestBooruClientNotResolvedWithoutDependency(t *testing.T) {
	for _, role := range allRoles {
		spy := booruSpy(validYAML + booruClientYAML)
		env := &spyEnv{env: fakeEnv{"BOOELUO_BOORU_ENABLED": "", "BOOELUO_BOORU_AUTH_API_KEY": "", "BOOELUO_BOORU_ENDPOINT": "x"}}
		cfg, err := loadBooru(role, spy, env)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		for _, f := range booruSecretFiles {
			if spy.didRead(f) {
				t.Errorf("%s: read %s", role, f)
			}
		}
		for _, n := range env.looked {
			if strings.HasPrefix(n, "BOOELUO_BOORU_") {
				t.Errorf("%s: looked up %s", role, n)
			}
		}
		if !reflect.DeepEqual(cfg.Booru, BooruConfig{}) || cfg.Requires(DependencyBooru) {
			t.Errorf("%s: booru kept: %+v", role, cfg.Booru)
		}
	}
}

// With DependencyBooru the client settings are resolved; the native
// database blocks are still never resolved, looked up or read.
func TestBooruClientResolved(t *testing.T) {
	for _, role := range allRoles {
		spy := booruSpy(validYAML + booruClientYAML)
		env := &spyEnv{env: fakeEnv{}}
		cfg, err := loadBooru(role, spy, env, DependencyBooru)
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		b := cfg.Booru
		if !b.Enabled || b.Adapter != "moebooru" || b.InstanceID != "main-booru" || b.Endpoint != "https://booru.internal:3443/mb" ||
			b.PublicURL != "https://booru.example.org" || b.Auth.Username != "booeluo_bot" || b.Auth.APIKey.Reveal() != booruKeyValue ||
			b.Auth.APIKeyFile != "/run/secrets/booru_api_key" ||
			b.HTTP != (BooruHTTPConfig{3 * time.Second, 20 * time.Second, 2 * time.Minute, 1 << 20, 2 << 20, 64 << 10}) ||
			b.TLS.CAFile != "/run/tls/booru-ca.pem" || !strings.Contains(b.TLS.CA.Reveal(), "BEGIN CERTIFICATE") || b.TLS.ServerName != "booru.internal" {
			t.Fatalf("%s: booru = %+v", role, b)
		}
		if !reflect.DeepEqual(b.Postgres, PostgresOverride{}) || !reflect.DeepEqual(b.Migration, BooruMigrationConfig{}) {
			t.Fatalf("%s: native blocks kept", role)
		}
		for _, f := range []string{"/run/secrets/booru_password", "/run/secrets/booru_migration_password"} {
			if spy.didRead(f) {
				t.Errorf("%s: read %s", role, f)
			}
		}
		for _, n := range env.looked {
			if strings.HasPrefix(n, "BOOELUO_BOORU_POSTGRES_") || strings.HasPrefix(n, "BOOELUO_BOORU_MIGRATION_") {
				t.Errorf("%s: looked up %s", role, n)
			}
		}
		if !cfg.Requires(DependencyBooru) {
			t.Fatal("Requires")
		}
	}
}

func minimalBooru(extra string) string {
	return validYAML + "booru:\n  enabled: true\n  instance_id: b\n  endpoint: http://moebooru:3000\n  auth:\n    username: bot\n" + extra
}

func TestBooruClientDefaults(t *testing.T) {
	cfg, err := loadBooru(RoleWorkerEmbedding, booruSpy(minimalBooru("")), &spyEnv{env: fakeEnv{"BOOELUO_BOORU_AUTH_API_KEY": "k1"}}, DependencyBooru)
	if err != nil {
		t.Fatal(err)
	}
	b := cfg.Booru
	want := BooruHTTPConfig{DefaultBooruConnectTimeout, DefaultBooruRequestTimeout, DefaultBooruUploadTimeout,
		DefaultBooruMaxUploadBytes, DefaultBooruMaxOriginalBytes, DefaultBooruMaxResponseBytes}
	if b.Adapter != BooruAdapterMoebooru || b.HTTP != want || b.Auth.APIKey.Reveal() != "k1" || !b.TLS.CA.Empty() || b.PublicURL != "" {
		t.Fatalf("booru = %+v", b)
	}
}

func TestBooruClientEnvOverrides(t *testing.T) {
	a, _ := testPEMs()
	env := fakeEnv{
		"BOOELUO_BOORU_ADAPTER": "moebooru", "BOOELUO_BOORU_INSTANCE_ID": "env-id", "BOOELUO_BOORU_ENDPOINT": "https://env.internal",
		"BOOELUO_BOORU_PUBLIC_URL": "https://pub.example", "BOOELUO_BOORU_AUTH_USERNAME": "env_bot",
		"BOOELUO_BOORU_AUTH_API_KEY_FILE":    "/run/secrets/booru_api_key_env",
		"BOOELUO_BOORU_HTTP_CONNECT_TIMEOUT": "1s", "BOOELUO_BOORU_HTTP_REQUEST_TIMEOUT": "2s", "BOOELUO_BOORU_HTTP_UPLOAD_TIMEOUT": "3s",
		"BOOELUO_BOORU_HTTP_MAX_UPLOAD_BYTES": "10", "BOOELUO_BOORU_HTTP_MAX_ORIGINAL_BYTES": "20", "BOOELUO_BOORU_HTTP_MAX_RESPONSE_BYTES": "8192",
		"BOOELUO_BOORU_TLS_CA": a.cert, "BOOELUO_BOORU_TLS_SERVER_NAME": "sni.internal",
	}
	cfg, err := loadBooru(RoleAPI, booruSpy(minimalBooru("")), &spyEnv{env: env}, DependencyBooru)
	if err != nil {
		t.Fatal(err)
	}
	b := cfg.Booru
	if b.InstanceID != "env-id" || b.Endpoint != "https://env.internal" || b.PublicURL != "https://pub.example" || b.Auth.Username != "env_bot" ||
		b.Auth.APIKey.Reveal() != "env-file-key" || b.HTTP != (BooruHTTPConfig{time.Second, 2 * time.Second, 3 * time.Second, 10, 20, 8192}) ||
		strings.TrimSpace(b.TLS.CA.Reveal()) != strings.TrimSpace(a.cert) || b.TLS.ServerName != "sni.internal" {
		t.Fatalf("booru = %+v", b)
	}

	// enabled from the environment; disabled from the environment.
	y := strings.Replace(minimalBooru(""), "enabled: true", "enabled: false", 1)
	cfg, err = loadBooru(RoleAPI, booruSpy(y), &spyEnv{env: fakeEnv{"BOOELUO_BOORU_ENABLED": "true", "BOOELUO_BOORU_AUTH_API_KEY": "k"}}, DependencyBooru)
	if err != nil || !cfg.Booru.Enabled || cfg.Booru.InstanceID != "b" {
		t.Fatalf("env enable: %v %+v", err, cfg)
	}

	for name, want := range map[string]string{
		"BOOELUO_BOORU_ENABLED":               "must be true or false",
		"BOOELUO_BOORU_HTTP_CONNECT_TIMEOUT":  "must be a Go duration",
		"BOOELUO_BOORU_HTTP_MAX_UPLOAD_BYTES": "must be an integer",
	} {
		_, err := loadBooru(RoleAPI, booruSpy(minimalBooru("")), &spyEnv{env: fakeEnv{name: "nope", "BOOELUO_BOORU_AUTH_API_KEY": "k"}}, DependencyBooru)
		if err == nil || !strings.Contains(err.Error(), name+": "+want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"BOOELUO_BOORU_ENDPOINT", "BOOELUO_BOORU_AUTH_API_KEY", "BOOELUO_BOORU_ENABLED", "BOOELUO_BOORU_TLS_CA"} {
		_, err := loadBooru(RoleAPI, booruSpy(minimalBooru("")), &spyEnv{env: fakeEnv{name: "", "BOOELUO_BOORU_AUTH_API_KEY_FILE": "/run/secrets/booru_api_key"}}, DependencyBooru)
		if err == nil || !strings.Contains(err.Error(), name+" is set but empty") {
			t.Errorf("%s empty: %v", name, err)
		}
	}
}

// A disabled Booru resolves nothing, and a role (or tool) that requires
// the Booru refuses it instead of starting without it.
func TestBooruClientDisabled(t *testing.T) {
	y := strings.Replace(validYAML+booruClientYAML, "enabled: true", "enabled: false", 1)
	y = strings.Replace(y, "instance_id: main-booru", "instance_id: INVALID!", 1)
	spy := booruSpy(y)
	env := &spyEnv{env: fakeEnv{"BOOELUO_BOORU_AUTH_API_KEY": ""}}
	_, err := loadBooru(RoleAPI, spy, env, DependencyBooru)
	if err == nil || !strings.Contains(err.Error(), "booru.enabled must be true") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "instance_id") {
		t.Fatalf("disabled config was validated further: %v", err)
	}
	for _, f := range booruSecretFiles {
		if spy.didRead(f) {
			t.Errorf("read %s", f)
		}
	}
	for _, n := range env.looked {
		if strings.HasPrefix(n, "BOOELUO_BOORU_") && n != "BOOELUO_BOORU_ENABLED" {
			t.Errorf("looked up %s", n)
		}
	}
	// No booru section at all: disabled too, and refused.
	if _, err := loadBooru(RoleAPI, booruSpy(validYAML), nil, DependencyBooru); err == nil || !strings.Contains(err.Error(), "booru.enabled must be true") {
		t.Fatalf("absent: %v", err)
	}
	// Without DependencyBooru a disabled (or absent) section is fine.
	if _, err := loadBooru(RoleAPI, booruSpy(y), nil); err != nil {
		t.Fatalf("not required: %v", err)
	}
}

// API key: api_key_file > api_key, environment over YAML in each; CA:
// ca_file > ca.
func TestBooruClientSecretPrecedence(t *testing.T) {
	a, b := testPEMs()
	inlineKey := minimalBooru("    api_key: yaml-direct-key\n")
	both := minimalBooru("    api_key: yaml-direct-key\n    api_key_file: /run/secrets/booru_api_key\n")
	cases := []struct {
		name, yaml string
		env        fakeEnv
		want       string
	}{
		{"yaml direct", inlineKey, nil, "yaml-direct-key"},
		{"env direct over yaml direct", inlineKey, fakeEnv{"BOOELUO_BOORU_AUTH_API_KEY": "env-direct-key"}, "env-direct-key"},
		{"yaml file", minimalBooru("    api_key_file: /run/secrets/booru_api_key\n"), nil, booruKeyValue},
		{"file over direct", both, nil, booruKeyValue},
		{"yaml file over env direct", both, fakeEnv{"BOOELUO_BOORU_AUTH_API_KEY": "env-direct-key"}, booruKeyValue},
		{"env file over yaml file", both, fakeEnv{"BOOELUO_BOORU_AUTH_API_KEY_FILE": "/run/secrets/booru_api_key_env"}, "env-file-key"},
	}
	for _, tc := range cases {
		if tc.env == nil {
			tc.env = fakeEnv{}
		}
		cfg, err := loadBooru(RoleAPI, booruSpy(tc.yaml), &spyEnv{env: tc.env}, DependencyBooru)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if cfg.Booru.Auth.APIKey.Reveal() != tc.want {
			t.Errorf("%s: key mismatch", tc.name)
		}
		// Load captures resolver warnings before it resolves the Booru
		// client (load.go), so a "both configured" warning is not
		// reported yet (contract change request); none may leak a key.
		w := strings.Join(cfg.Warnings(), "\n")
		if strings.Contains(w, tc.want) {
			t.Errorf("%s: warning leaks the key", tc.name)
		}
	}

	// CA: file wins over inline (warning); inline from YAML or env.
	https := strings.Replace(minimalBooru("    api_key: k\n"), "http://moebooru:3000", "https://moebooru", 1)
	inline := "  tls:\n    ca: |\n" + indent(b.cert, "      ")
	spy := booruSpy(https + inline + "    ca_file: /run/tls/booru-ca.pem\n")
	cfg, err := loadBooru(RoleAPI, spy, nil, DependencyBooru)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(cfg.Booru.TLS.CA.Reveal()) != strings.TrimSpace(a.cert) || cfg.Booru.TLS.CAFile != "/run/tls/booru-ca.pem" {
		t.Fatal("CA file did not win")
	}
	cfg, err = loadBooru(RoleAPI, booruSpy(https+inline), nil, DependencyBooru)
	if err != nil || strings.TrimSpace(cfg.Booru.TLS.CA.Reveal()) != strings.TrimSpace(b.cert) || cfg.Booru.TLS.CAFile != "" {
		t.Fatalf("inline CA: %v", err)
	}
	// A CA that is not PEM is rejected.
	_, err = loadBooru(RoleAPI, booruSpy(https+"  tls:\n    ca: not-pem\n"), nil, DependencyBooru)
	if err == nil || !strings.Contains(err.Error(), "booru.tls.ca") {
		t.Fatalf("bad CA: %v", err)
	}
	// A missing key file is an error naming the setting.
	_, err = loadBooru(RoleAPI, booruSpy(minimalBooru("    api_key_file: /run/secrets/absent\n")), nil, DependencyBooru)
	if err == nil || !strings.Contains(err.Error(), "booru.auth.api_key: read file") {
		t.Fatalf("missing file: %v", err)
	}
}

func indent(s, prefix string) string {
	var b strings.Builder
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString(prefix + l + "\n")
	}
	return b.String()
}

func TestBooruClientValidation(t *testing.T) {
	base := func(mut string) string { return minimalBooru("    api_key: k\n" + mut) }
	repl := func(old, new string) string { return strings.Replace(base(""), old, new, 1) }
	cases := []struct {
		yaml, want string
	}{
		{repl("enabled: true", "enabled: true\n  adapter: danbooru"), `booru.adapter "danbooru" is not supported`},
		{repl("instance_id: b", "instance_id: B"), "booru.instance_id is required and must match"},
		{repl("instance_id: b", "instance_id: 1abc"), "booru.instance_id"},
		{repl("instance_id: b", "instance_id: a"+strings.Repeat("x", 63)), "booru.instance_id"},
		{repl("  instance_id: b\n", ""), "booru.instance_id is required"},
		{repl("  endpoint: http://moebooru:3000\n", ""), "booru.endpoint is required"},
		{repl("http://moebooru:3000", "ftp://moebooru"), "booru.endpoint: must be an absolute http or https URL"},
		{repl("http://moebooru:3000", "/relative"), "booru.endpoint: must be an absolute http or https URL"},
		{repl("http://moebooru:3000", "http://"), "booru.endpoint: must be an absolute http or https URL with a host"},
		{repl("http://moebooru:3000", "http://bot:SECRETPW@moebooru"), "booru.endpoint: must not contain credentials"},
		{repl("http://moebooru:3000", "http://moebooru/?api_key=x"), "booru.endpoint: must not contain a query"},
		{repl("http://moebooru:3000", "http://moebooru/?"), "booru.endpoint: must not contain a query"},
		{repl("http://moebooru:3000", "'http://moebooru/#x'"), "booru.endpoint: must not contain a fragment"},
		{repl("http://moebooru:3000", "http://moebooru:99999"), "booru.endpoint"},
		{repl("http://moebooru:3000", "http://moebooru:0"), "booru.endpoint: must have a port between 1 and 65535"},
		{repl("endpoint:", "public_url: ftp://x\n  endpoint:"), "booru.public_url: must be an absolute http or https URL"},
		{repl("endpoint:", "public_url: https://u:p@x\n  endpoint:"), "booru.public_url: must not contain credentials"},
		{repl("    username: bot\n", ""), "booru.auth.username is required"},
		{repl("username: bot", "username: 'bo t'"), "booru.auth.username must be 2..20 characters"},
		{repl("username: bot", "username: "+strings.Repeat("u", 21)), "booru.auth.username must be 2..20 characters"},
		{repl("username: bot", "username: b"), "booru.auth.username must be 2..20 characters"},
		{repl("username: bot", "username: 'b;ot'"), "booru.auth.username must be 2..20 characters"},
		{repl("username: bot", "username: 'b,ot'"), "booru.auth.username must be 2..20 characters"},
		{strings.Replace(base(""), "    api_key: k\n", "", 1), "booru.auth.api_key is required"},
		{strings.Replace(base(""), "api_key: k", "api_key: 'a b'", 1), "booru.auth.api_key must not contain whitespace"},
		{base("  http:\n    connect_timeout: 10ms\n"), "booru.http.connect_timeout 10ms must be between 100ms and 1m0s"},
		{base("  http:\n    connect_timeout: 2m\n"), "booru.http.connect_timeout"},
		{base("  http:\n    request_timeout: 11m\n"), "booru.http.request_timeout"},
		{base("  http:\n    request_timeout: -1s\n"), "booru.http.request_timeout"},
		{base("  http:\n    upload_timeout: 2h\n"), "booru.http.upload_timeout"},
		{base("  http:\n    max_upload_bytes: -1\n"), "booru.http.max_upload_bytes -1 must be between 1 and"},
		{base("  http:\n    max_upload_bytes: 1073741825\n"), "booru.http.max_upload_bytes"},
		{base("  http:\n    max_original_bytes: 1073741825\n"), "booru.http.max_original_bytes"},
		{base("  http:\n    max_response_bytes: 100\n"), "booru.http.max_response_bytes 100 must be between 4096"},
		{base("  http:\n    max_response_bytes: 67108865\n"), "booru.http.max_response_bytes"},
		{base("  tls:\n    server_name: booru.internal\n"), "booru.tls settings require an https booru.endpoint"},
		{base("  tls:\n    ca_file: /run/tls/booru-ca.pem\n"), "booru.tls settings require an https booru.endpoint"},
		{strings.Replace(base("  tls:\n    server_name: 'a b'\n"), "http://moebooru:3000", "https://m", 1), "booru.tls.server_name must be a host name"},
	}
	for _, tc := range cases {
		_, err := loadBooru(RoleWorkerEmbedding, booruSpy(tc.yaml), nil, DependencyBooru)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want %q, got %v\n%s", tc.want, err, tc.yaml)
			continue
		}
		if strings.Contains(err.Error(), "SECRETPW") || strings.Contains(err.Error(), "api_key=x") {
			t.Errorf("error echoes the URL: %v", err)
		}
	}
	// Several problems are reported together.
	_, err := loadBooru(RoleAPI, booruSpy(repl("instance_id: b", "instance_id: B")+"  http:\n    max_upload_bytes: -1\n"), nil, DependencyBooru)
	if err == nil || !strings.Contains(err.Error(), "booru.instance_id") || !strings.Contains(err.Error(), "booru.http.max_upload_bytes") {
		t.Fatalf("joined: %v", err)
	}
	// Valid edge values.
	for _, y := range []string{
		repl("instance_id: b", "instance_id: a"+strings.Repeat("_", 62)),
		repl("http://moebooru:3000", "https://[::1]:3443/prefix/"),
		base("  http:\n    connect_timeout: 100ms\n    request_timeout: 10m\n    upload_timeout: 1h\n    max_upload_bytes: 1\n    max_response_bytes: 4096\n"),
	} {
		if _, err := loadBooru(RoleAPI, booruSpy(y), nil, DependencyBooru); err != nil {
			t.Errorf("valid rejected: %v\n%s", err, y)
		}
	}
	// Strict YAML: unknown keys are rejected.
	if _, err := loadBooru(RoleAPI, booruSpy(base("  proxy: http://x\n")), nil, DependencyBooru); err == nil {
		t.Error("unknown key accepted")
	}
}

func TestValidateBooruURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"http://a": true, "https://a:1/p/q": true, "http://[::1]:80": true, "HTTP://A": true,
		"": false, "a": false, "http:a": false, "//a": false, "http://a?": false, "http://a#": false, "http://:80": false,
		"http://a b": false, "https://a:65536": false, "javascript:alert(1)": false,
	} {
		if _, err := ValidateBooruURL(raw); (err == nil) != ok {
			t.Errorf("%q: %v", raw, err)
		}
	}
}

// The API key appears in no error, warning, Effective output, log value
// or formatted configuration.
func TestBooruClientNoSecretLeak(t *testing.T) {
	spy := booruSpy(validYAML + strings.Replace(booruClientYAML, "    api_key_file: /run/secrets/booru_api_key\n",
		"    api_key_file: /run/secrets/booru_api_key\n    api_key: "+booruKeyValue+"-direct\n", 1))
	cfg, err := loadBooru(RoleAPI, spy, nil, DependencyBooru)
	if err != nil {
		t.Fatal(err)
	}
	eff, err := cfg.Effective()
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	slog.New(slog.NewTextHandler(&logged, nil)).Info("cfg", "booru", cfg.Booru, "key", cfg.Booru.Auth.APIKey)
	for name, s := range map[string]string{
		"warnings": strings.Join(cfg.Warnings(), "\n"), "effective": string(eff), "log": logged.String(),
		"%+v": fmt.Sprintf("%+v", cfg.Booru), "%#v": fmt.Sprintf("%#v", cfg.Booru),
	} {
		if strings.Contains(s, "LEAKMARKER") {
			t.Errorf("%s leaks the key", name)
		}
	}
	// Invalid settings and env errors never echo the key either.
	for _, env := range []fakeEnv{
		{"BOOELUO_BOORU_AUTH_API_KEY": "has space LEAKMARKER", "BOOELUO_BOORU_AUTH_API_KEY_FILE": ""},
		{"BOOELUO_BOORU_AUTH_API_KEY": "bad LEAKMARKER"},
	} {
		_, err := loadBooru(RoleAPI, booruSpy(minimalBooru("")), &spyEnv{env: env}, DependencyBooru)
		if err == nil || strings.Contains(err.Error(), "LEAKMARKER") {
			t.Errorf("err = %v", err)
		}
	}
}

// A Booru secret configured as both a file and a direct value warns (names
// only), like every other secret.
func TestBooruClientSecretWarnings(t *testing.T) {
	env := &spyEnv{env: fakeEnv{"BOOELUO_BOORU_AUTH_API_KEY": "leak-marker-direct-key"}}
	cfg, err := loadBooru(RoleAPI, booruSpy(validYAML+booruClientYAML), env, DependencyBooru)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, w := range cfg.Warnings() {
		if strings.Contains(w, "leak-marker") {
			t.Fatalf("warning leaks the value: %q", w)
		}
		if strings.Contains(w, "booru.auth.api_key") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no booru.auth.api_key warning in %q", cfg.Warnings())
	}
}
