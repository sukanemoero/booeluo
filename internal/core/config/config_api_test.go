package config

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAPIConfigDefaultsAndTokens(t *testing.T) {
	cfg, err := loadRole(t, RoleAPI, validYAML, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	a := cfg.API
	if a.ListenAddress != "127.0.0.1:8080" || a.TLS.Enabled() || a.MaxBodyBytes != 16<<10 ||
		a.ReadHeaderTimeout != 5*time.Second || a.ReadTimeout != 15*time.Second || a.WriteTimeout != 30*time.Second ||
		a.IdleTimeout != time.Minute || a.RequestTimeout != 10*time.Second || a.DefaultPageSize != 20 || a.MaxPageSize != 100 {
		t.Fatalf("api defaults = %+v", a)
	}
	if a.SSE != (APISSEConfig{PollInterval: time.Second, KeepaliveInterval: 15 * time.Second, MaxDuration: 30 * time.Minute,
		MaxConnections: 64, BatchSize: 100}) {
		t.Fatalf("sse defaults = %+v", a.SSE)
	}
	if len(a.Principals) != 2 || a.Principals[0].Name != "admin" || a.Principals[0].Role != APIRoleAdmin ||
		a.Principals[0].Token.Reveal() != testAdminToken || a.Principals[1].Token.Reveal() != testClientToken {
		t.Fatalf("principals = %+v", a.Principals)
	}
	// The API requires PostgreSQL only.
	if cfg.Requires(DependencyNATS) || cfg.NATS != (NATSConfig{}) {
		t.Fatal("api must not require NATS")
	}
	// Tokens never appear in formatted output.
	for _, s := range []string{fmt.Sprintf("%v", cfg), fmt.Sprintf("%+v", cfg), fmt.Sprintf("%#v", cfg)} {
		if strings.Contains(s, testAdminToken) || strings.Contains(s, testClientToken) {
			t.Fatal("token leaked in formatted config")
		}
	}

	// Environment overrides, including a principal's token file.
	files := baseFS(validYAML)
	files["/other/token"] = "other-token-0123456789abcdefghijklmnopq"
	env := fakeEnv{
		"BOOELUO_API_LISTEN_ADDRESS":                "0.0.0.0:9090",
		"BOOELUO_API_PRINCIPAL_CLIENT_A_TOKEN_FILE": "/other/token",
		"BOOELUO_API_SSE_MAX_CONNECTIONS":           "3",
		"BOOELUO_API_MAX_PAGE_SIZE":                 "50",
		"BOOELUO_API_TLS_CERT_FILE":                 "/run/tls/api.pem",
		"BOOELUO_API_TLS_KEY_FILE":                  "/run/tls/api.key",
	}
	cfg, err = Load(LoadOptions{Role: RoleAPI, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: files.read})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.API.ListenAddress != "0.0.0.0:9090" || cfg.API.Principals[1].Token.Reveal() != files["/other/token"] ||
		cfg.API.SSE.MaxConnections != 3 || cfg.API.MaxPageSize != 50 || !cfg.API.TLS.Enabled() {
		t.Fatalf("env overrides not applied: %+v", cfg.API)
	}

	// Other roles neither read the token files nor validate the section.
	invalid := strings.Replace(validYAML, "role: client", "role: superuser", 1)
	for _, role := range []Role{RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate} {
		files := baseFS(invalid)
		delete(files, "/run/secrets/api_admin_token")
		delete(files, "/run/secrets/api_client_token")
		cfg, err := Load(LoadOptions{Role: role, Path: "/etc/booeluo/config.yaml", LookupEnv: fakeEnv{}.lookup, ReadFile: files.read})
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if len(cfg.API.Principals) != 0 || cfg.API.ListenAddress != "" {
			t.Errorf("%s: api = %+v, want zero", role, cfg.API)
		}
	}
}

func TestAPIConfigRejectsInvalid(t *testing.T) {
	principals := "api:\n  principals:\n    - name: admin\n      role: admin\n      token_file: /run/secrets/api_admin_token\n"
	base := strings.Replace(validYAML, "api:\n  principals:\n    - name: admin\n      role: admin\n      token_file: /run/secrets/api_admin_token\n    - name: client_a\n      role: client\n      token_file: /run/secrets/api_client_token\n", "", 1)
	if base == validYAML {
		t.Fatal("test fixture changed")
	}
	bad := []struct {
		name, api string
		files     fakeFS
		env       fakeEnv
		want      string
	}{
		{"no principals", "api:\n  listen_address: 127.0.0.1:8080\n", nil, nil, "api.principals must list"},
		{"bad listen", principals + "  listen_address: localhost\n", nil, nil, "api.listen_address"},
		{"bad port", principals + "  listen_address: 127.0.0.1:99999\n", nil, nil, "api.listen_address"},
		{"bad role", strings.Replace(principals, "role: admin", "role: root", 1), nil, nil, "must be client or admin"},
		{"bad name", strings.Replace(principals, "name: admin", "name: Admin-1", 1), nil, nil, "api.principals[0].name"},
		{"duplicate name", principals + "    - name: admin\n      role: client\n      token_file: /run/secrets/api_client_token\n", nil, nil, "duplicated"},
		{"shared token", principals + "    - name: other\n      role: client\n      token_file: /run/secrets/api_admin_token\n", nil, nil, "share a token"},
		{"missing token file", strings.Replace(principals, "/run/secrets/api_admin_token", "/missing", 1), nil, nil, "read api principal \"admin\" token secret file"},
		{"empty token file path", strings.Replace(principals, "      token_file: /run/secrets/api_admin_token\n", "", 1), nil, nil, "token_file must be a single file path"},
		{"short token", principals, fakeFS{"/run/secrets/api_admin_token": "short"}, nil, "printable ASCII"},
		{"token with space", principals, fakeFS{"/run/secrets/api_admin_token": strings.Repeat("a", 20) + " " + strings.Repeat("b", 20)}, nil, "printable ASCII"},
		{"inline token rejected", principals + "      token: abc\n", nil, nil, "field token not found"},
		{"tls half", principals + "  tls:\n    cert_file: /c.pem\n", nil, nil, "set together"},
		{"body too small", principals + "  max_body_bytes: 10\n", nil, nil, "api.max_body_bytes"},
		{"request timeout vs write", principals + "  request_timeout: 30s\n  write_timeout: 30s\n", nil, nil, "api.request_timeout"},
		{"read header > read", principals + "  read_header_timeout: 20s\n  read_timeout: 10s\n", nil, nil, "api.read_header_timeout"},
		{"page size", principals + "  max_page_size: 501\n", nil, nil, "api.max_page_size"},
		{"default > max", principals + "  default_page_size: 50\n  max_page_size: 10\n", nil, nil, "api.default_page_size"},
		{"sse poll", principals + "  sse:\n    poll_interval: 1ms\n", nil, nil, "api.sse.poll_interval"},
		{"sse duration", principals + "  sse:\n    max_duration: 1s\n", nil, nil, "api.sse.max_duration"},
		{"keepalive below poll", principals + "  sse:\n    poll_interval: 10s\n    keepalive_interval: 5s\n", nil, nil, "api.sse.keepalive_interval"},
		{"sse conns", principals + "  sse:\n    max_connections: 0\n", nil, nil, "api.sse.max_connections"},
		{"sse batch", principals + "  sse:\n    batch_size: 1001\n", nil, nil, "api.sse.batch_size"},
		{"bad env", principals, nil, fakeEnv{"BOOELUO_API_SSE_MAX_CONNECTIONS": "x"}, "BOOELUO_API_SSE_MAX_CONNECTIONS"},
		{"empty env token file", principals, nil, fakeEnv{"BOOELUO_API_PRINCIPAL_ADMIN_TOKEN_FILE": ""}, "set but empty"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			files := baseFS(base + tc.api)
			for k, v := range tc.files {
				files[k] = v
			}
			env := tc.env
			if env == nil {
				env = fakeEnv{}
			}
			_, err := Load(LoadOptions{Role: RoleAPI, Path: "/etc/booeluo/config.yaml", LookupEnv: env.lookup, ReadFile: files.read})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if strings.Contains(err.Error(), testAdminToken) {
				t.Fatal("error leaks a token")
			}
		})
	}
}

// The Compose configuration loads for the api role with the environment
// compose.yaml (and the TLS overlay) passes.
func TestAPIComposeConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, v string) string {
		p := dir + "/" + name
		if err := os.WriteFile(p, []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	env := fakeEnv{
		"BOOELUO_POSTGRES_PASSWORD_FILE":          write("pg", "test-only\n"),
		"BOOELUO_API_PRINCIPAL_ADMIN_TOKEN_FILE":  write("admin", testAdminToken+"\n"),
		"BOOELUO_API_PRINCIPAL_CLIENT_TOKEN_FILE": write("client", testClientToken+"\n"),
		"BOOELUO_API_LISTEN_ADDRESS":              "0.0.0.0:8080",
		"BOOELUO_API_TLS_CERT_FILE":               "/run/tls/api.pem",
		"BOOELUO_API_TLS_KEY_FILE":                "/run/tls/api.key",
	}
	cfg, err := Load(LoadOptions{Role: RoleAPI, Path: "../../../deploy/config/booeluo.compose.yaml", LookupEnv: env.lookup})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.API.ListenAddress != "0.0.0.0:8080" || len(cfg.API.Principals) != 2 || !cfg.API.TLS.Enabled() {
		t.Fatalf("api = %+v", cfg.API)
	}
}

// Copying a committed example token file can never yield a valid token.
func TestAPIExampleTokensAreInvalid(t *testing.T) {
	dir := t.TempDir()
	pg := dir + "/pg"
	if err := os.WriteFile(pg, []byte("test-only\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"api_admin_token.example", "api_client_token.example"} {
		example := "../../../deploy/secrets/" + name
		env := fakeEnv{
			"BOOELUO_POSTGRES_PASSWORD_FILE":          pg,
			"BOOELUO_API_PRINCIPAL_ADMIN_TOKEN_FILE":  example,
			"BOOELUO_API_PRINCIPAL_CLIENT_TOKEN_FILE": example,
		}
		_, err := Load(LoadOptions{Role: RoleAPI, Path: "../../../configs/booeluo.example.yaml", LookupEnv: env.lookup})
		if err == nil || !strings.Contains(err.Error(), "printable ASCII") {
			t.Fatalf("%s accepted as a token: %v", name, err)
		}
	}
}
