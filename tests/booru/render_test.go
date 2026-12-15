package booru

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func testEngine() string {
	if e := os.Getenv("BOOELUO_BOORU_TEST_ENGINE"); e != "" {
		return e
	}
	return "podman"
}

func requireCompose(t *testing.T) {
	t.Helper()
	if err := exec.Command(testEngine(), "compose", "version").Run(); err != nil {
		t.Skipf("%s compose is unavailable (%v); set BOOELUO_BOORU_TEST_ENGINE", testEngine(), err)
	}
}

func requireMake(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make not found")
	}
}

// cleanEnv is the parent environment without anything that could steer the
// rendering (BOOELUO_*, COMPOSE_*, make variables).
func cleanEnv(extra map[string]string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "BOOELUO_") || strings.HasPrefix(k, "COMPOSE_") || strings.HasPrefix(k, "BOORU_") ||
			k == "POSTGRES_INSTANCES" || k == "NATS_INSTANCES" || k == "MAKEFLAGS" || k == "MFLAGS" ||
			k == "MAKELEVEL" || k == "MAKEOVERRIDES" || k == "CONTAINER_ENGINE" || k == "COMPOSE" {
			continue
		}
		out = append(out, kv)
	}
	set := map[string]string{
		"COMPOSE_PROJECT_NAME": "booeluo-b2dep-render",
		"BOOELUO_SECRETS_DIR":  "/nonexistent/booeluo-b2dep-secrets",
	}
	for k, v := range extra {
		set[k] = v
	}
	for k, v := range set {
		out = append(out, k+"="+v)
	}
	return out
}

var processingRoles = []string{"migrate", "api", "coordinator", "outbox", "worker-embedding"}

// render returns `compose config --format json` of compose.yaml plus the
// given overlays.
func render(t *testing.T, profiles string, extra map[string]string, overlays ...string) map[string]any {
	t.Helper()
	requireCompose(t)
	args := []string{"compose", "--env-file", "/dev/null", "-f", "deploy/compose.yaml"}
	for _, o := range overlays {
		args = append(args, "-f", o)
	}
	args = append(args, "config", "--format", "json")
	cmd := exec.Command(testEngine(), args...)
	cmd.Dir = repoRoot(t)
	cmd.Env = append(cleanEnv(extra), "COMPOSE_PROFILES="+profiles)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("compose config: %v\n%s", err, stderr.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func svc(t *testing.T, doc map[string]any, name string) map[string]any {
	t.Helper()
	s, ok := doc["services"].(map[string]any)[name].(map[string]any)
	if !ok {
		t.Fatalf("service %s not rendered (services: %v)", name, serviceNames(doc))
	}
	return s
}

func serviceNames(doc map[string]any) []string {
	var names []string
	for k := range doc["services"].(map[string]any) {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func secretNames(s map[string]any) []string {
	var out []string
	list, _ := s["secrets"].([]any)
	for _, x := range list {
		out = append(out, x.(map[string]any)["source"].(string))
	}
	sort.Strings(out)
	return out
}

func envOf(s map[string]any) map[string]any {
	if m, ok := s["environment"].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

const booruOverlay = "deploy/compose.booru.yaml"
const publishOverlay = "deploy/moebooru/compose.publish.yaml"

func TestOverlayIsOptIn(t *testing.T) {
	for _, profiles := range []string{"", "bundled", "bundled-postgres", "bundled,bundled-postgres-booru"} {
		base := render(t, profiles, nil)
		with := render(t, profiles, nil, booruOverlay)
		if got, want := strings.Join(serviceNames(with), ","), strings.Join(serviceNames(base), ","); got != want {
			t.Errorf("profiles %q: services with overlay %s, without %s", profiles, got, want)
		}
		for _, name := range serviceNames(base) {
			b, _ := json.Marshal(svc(t, base, name))
			w, _ := json.Marshal(svc(t, with, name))
			if !bytes.Equal(b, w) {
				t.Errorf("profiles %q: overlay changed service %s", profiles, name)
			}
		}
	}
	doc := render(t, "bundled,booru", nil, booruOverlay)
	for _, name := range []string{"moebooru", "moebooru-setup"} {
		svc(t, doc, name)
	}
	if _, ok := doc["services"].(map[string]any)["moebooru-provision"]; ok {
		t.Error("moebooru-provision must only render with profile booru-provision")
	}
	svc(t, render(t, "bundled,booru-provision", nil, booruOverlay), "moebooru-provision")
}

// The API BFF receives only the explicitly allowed Booru HTTP client
// settings and service key. Other base Processing roles receive none of
// them. No base Processing role receives native database credentials,
// direct API keys, Moebooru admin settings, mounts or service dependencies.
func TestProcessingRolesBooruCredentialIsolation(t *testing.T) {
	extra := map[string]string{
		"BOOELUO_BOORU_POSTGRES_HOST":                    "postgres-booru",
		"BOOELUO_BOORU_POSTGRES_PASSWORD_FILE":           "/run/secrets/moebooru_app_password",
		"BOOELUO_BOORU_POSTGRES_PASSWORD":                "test-native-password",
		"BOOELUO_BOORU_MIGRATION_POSTGRES_USER":          "moebooru_owner",
		"BOOELUO_BOORU_MIGRATION_POSTGRES_PASSWORD_FILE": "/run/secrets/moebooru_owner_password",
		"BOOELUO_BOORU_DB_ADMIN_USER":                    "booru_admin",
		"BOOELUO_MOEBOORU_ADMIN_NAME":                    "someone",
		"BOOELUO_MOEBOORU_HOST_PORT":                     "57190",
		"BOOELUO_BOORU_AUTH_API_KEY":                     "test-direct-key",
		"BOOELUO_BOORU_TLS_CA":                           "test-direct-ca",
	}
	clientEnv := map[string]string{}
	for _, field := range []string{
		"ENABLED", "ADAPTER", "INSTANCE_ID", "ENDPOINT", "PUBLIC_URL",
		"AUTH_USERNAME", "AUTH_API_KEY_FILE", "HTTP_CONNECT_TIMEOUT",
		"HTTP_REQUEST_TIMEOUT", "HTTP_UPLOAD_TIMEOUT", "HTTP_MAX_UPLOAD_BYTES",
		"HTTP_MAX_ORIGINAL_BYTES", "HTTP_MAX_RESPONSE_BYTES", "TLS_CA_FILE", "TLS_SERVER_NAME",
	} {
		k := "BOOELUO_BOORU_" + field
		clientEnv[k] = "test-" + field
		extra[k] = clientEnv[k]
	}
	doc := render(t, "bundled,bundled-postgres-booru,booru,booru-provision", extra, booruOverlay, publishOverlay)
	for _, role := range processingRoles {
		s := svc(t, doc, role)
		var serviceKey bool
		for _, sec := range secretNames(s) {
			if role == "api" && sec == "moebooru_service_api_key" {
				serviceKey = true
				continue
			}
			if strings.HasPrefix(sec, "moebooru_") || strings.HasPrefix(sec, "booru_") {
				t.Errorf("%s gets Booru secret %s", role, sec)
			}
		}
		env := envOf(s)
		if role == "api" {
			if !serviceKey {
				t.Error("api lacks the Booru service key")
			}
			for k, want := range clientEnv {
				if env[k] != want {
					t.Errorf("api lacks pass-through for %s", k)
				}
			}
		}
		for k := range env {
			if _, allowed := clientEnv[k]; role == "api" && allowed {
				continue
			}
			if strings.HasPrefix(k, "BOOELUO_BOORU_") || strings.HasPrefix(k, "MB_") || strings.HasPrefix(k, "BOOELUO_MOEBOORU_") {
				t.Errorf("%s gets Booru variable %s", role, k)
			}
		}
		vols, _ := s["volumes"].([]any)
		for _, v := range vols {
			src, _ := v.(map[string]any)["source"].(string)
			if strings.Contains(src, "moebooru") {
				t.Errorf("%s mounts %s", role, src)
			}
		}
		if deps, ok := s["depends_on"].(map[string]any); ok {
			for d := range deps {
				if strings.HasPrefix(d, "moebooru") || d == "postgres-booru" {
					t.Errorf("%s depends on %s", role, d)
				}
			}
		}
	}
}

// Each Booru service gets only the secrets it needs.
func TestBooruSecretScoping(t *testing.T) {
	doc := render(t, "bundled,booru,booru-provision", nil, booruOverlay)
	want := map[string]string{
		"moebooru":           "moebooru_app_password,moebooru_password_salt,moebooru_secret_key_base",
		"moebooru-setup":     "moebooru_admin_password,moebooru_app_password,moebooru_owner_password,moebooru_password_salt,moebooru_secret_key_base,moebooru_service_api_key",
		"moebooru-provision": "booru_db_admin_password,moebooru_app_password,moebooru_owner_password",
	}
	for name, w := range want {
		if got := strings.Join(secretNames(svc(t, doc, name)), ","); got != w {
			t.Errorf("%s secrets = %s, want %s", name, got, w)
		}
	}
	files := doc["secrets"].(map[string]any)
	adm := files["booru_db_admin_password"].(map[string]any)["file"].(string)
	if !strings.HasSuffix(adm, "/booru_postgres_password") {
		t.Errorf("default admin secret file %s", adm)
	}
	doc = render(t, "bundled,booru-provision", map[string]string{"BOOELUO_BOORU_DB_ADMIN_SECRET": "postgres_password", "BOOELUO_BOORU_DB_ADMIN_USER": "booeluo_processing"}, booruOverlay)
	adm = doc["secrets"].(map[string]any)["booru_db_admin_password"].(map[string]any)["file"].(string)
	if !strings.HasSuffix(adm, "/postgres_password") {
		t.Errorf("shared-server admin secret file %s", adm)
	}
	if u := envOf(svc(t, doc, "moebooru-provision"))["MB_PROVISION_ADMIN_USER"]; u != "booeluo_processing" {
		t.Errorf("MB_PROVISION_ADMIN_USER = %v", u)
	}
}

func TestMoebooruExposureAndHardening(t *testing.T) {
	doc := render(t, "bundled,booru", nil, booruOverlay)
	m := svc(t, doc, "moebooru")
	if p := m["ports"]; p != nil {
		t.Errorf("moebooru publishes ports by default: %v", p)
	}
	for _, name := range []string{"moebooru", "moebooru-setup"} {
		s := svc(t, doc, name)
		nets := s["networks"].(map[string]any)
		if _, ok := nets["backend"]; !ok || len(nets) != 1 {
			t.Errorf("%s networks %v, want backend only", name, nets)
		}
		if s["read_only"] != true {
			t.Errorf("%s root file system is writable", name)
		}
		if caps, _ := s["cap_drop"].([]any); len(caps) != 1 || caps[0] != "ALL" {
			t.Errorf("%s cap_drop %v", name, caps)
		}
		lim := s["deploy"].(map[string]any)["resources"].(map[string]any)["limits"].(map[string]any)
		if lim["memory"] == nil || lim["pids"] == nil {
			t.Errorf("%s limits %v", name, lim)
		}
		if s["pull_policy"] != "never" {
			t.Errorf("%s pull_policy %v", name, s["pull_policy"])
		}
		if img := s["image"].(string); !strings.HasPrefix(img, "localhost/booeluo/moebooru:") || strings.HasSuffix(img, ":latest") {
			t.Errorf("%s image %s", name, img)
		}
	}
	hc := strings.Join(toStrings(m["healthcheck"].(map[string]any)["test"]), " ")
	if !strings.Contains(hc, "http://127.0.0.1:3000/post.json?limit=1") {
		t.Errorf("readiness %s", hc)
	}
	var data bool
	for _, v := range m["volumes"].([]any) {
		v := v.(map[string]any)
		if v["target"] == "/var/lib/moebooru" && v["type"] == "volume" && v["source"] == "moebooru-data" {
			data = true
		}
		if v["target"] == "/etc/booeluo/config.yaml" && v["read_only"] != true {
			t.Error("booeluo configuration is mounted writable")
		}
	}
	if !data {
		t.Error("moebooru-data volume not mounted at /var/lib/moebooru")
	}
	deps := m["depends_on"].(map[string]any)
	if c := deps["moebooru-setup"].(map[string]any)["condition"]; c != "service_completed_successfully" {
		t.Errorf("moebooru starts on setup condition %v", c)
	}

	pub := render(t, "bundled,booru", map[string]string{"BOOELUO_MOEBOORU_HOST_PORT": "57190"}, booruOverlay, publishOverlay)
	ports := svc(t, pub, "moebooru")["ports"].([]any)
	if len(ports) != 1 || ports[0].(map[string]any)["host_ip"] != "127.0.0.1" || ports[0].(map[string]any)["published"] != "57190" {
		t.Errorf("publish overlay ports %v, want 127.0.0.1:57190 only", ports)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// BOOELUO_BOORU_POSTGRES_* reach the Moebooru containers only when set.
func TestNativeEnvPassThrough(t *testing.T) {
	doc := render(t, "bundled,booru", nil, booruOverlay)
	if v, ok := envOf(svc(t, doc, "moebooru"))["BOOELUO_BOORU_POSTGRES_HOST"]; ok && v != nil {
		t.Errorf("unset BOOELUO_BOORU_POSTGRES_HOST rendered as %v", v)
	}
	doc = render(t, "bundled-postgres-booru,booru", map[string]string{"BOOELUO_BOORU_POSTGRES_HOST": "postgres-booru"}, booruOverlay)
	for _, name := range []string{"moebooru", "moebooru-setup"} {
		if v := envOf(svc(t, doc, name))["BOOELUO_BOORU_POSTGRES_HOST"]; v != "postgres-booru" {
			t.Errorf("%s BOOELUO_BOORU_POSTGRES_HOST = %v", name, v)
		}
	}
}

// makeRun runs `make -f Makefile -f deploy/moebooru/booru.mk` with a clean
// environment.
func makeRun(t *testing.T, extra map[string]string, args ...string) (string, int) {
	t.Helper()
	requireMake(t)
	cmd := exec.Command("make", append([]string{"-s", "--no-print-directory", "-f", "Makefile", "-f", "deploy/moebooru/booru.mk", "DOTENV_FILE=/dev/null", "COMPOSE_OVERRIDE="}, args...)...)
	cmd.Dir = repoRoot(t)
	cmd.Env = cleanEnv(extra)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.String(), ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return out.String(), 0
}

func TestPlanSelectsServerFromBootstrapState(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	secrets := filepath.Join(dir, "secrets")
	// No recorded topology: shared bundled server.
	out, code := makeRun(t, map[string]string{"BOOELUO_BOOTSTRAP_STATE": state, "BOOELUO_SECRETS_DIR": secrets}, "booru-plan")
	if code != 0 || !strings.Contains(out, "database server  postgres\n") || !strings.Contains(out, "admin role       booeluo_processing (secret "+secrets+"/postgres_password)") ||
		!strings.Contains(out, "published        no") {
		t.Errorf("plan without state (code %d):\n%s", code, out)
	}
	if err := os.WriteFile(state, []byte("version=1\npostgres_instances=2\nprofiles=bundled,bundled-postgres-booru\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code = makeRun(t, map[string]string{"BOOELUO_BOOTSTRAP_STATE": state, "BOOELUO_SECRETS_DIR": secrets, "BOOELUO_MOEBOORU_HOST_PORT": "57191"}, "booru-plan")
	for _, want := range []string{"database server  postgres-booru (bootstrap recorded POSTGRES_INSTANCES=2)", "admin role       booru_admin (secret " + secrets + "/booru_postgres_password)",
		"with BOOELUO_BOORU_POSTGRES_HOST=postgres-booru", "profiles         bundled,bundled-postgres-booru,booru", "published        127.0.0.1:57191", "moebooru_service_api_key (missing)"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan with POSTGRES_INSTANCES=2 lacks %q (code %d):\n%s", want, code, out)
		}
	}
	// An explicit host is kept.
	out, _ = makeRun(t, map[string]string{"BOOELUO_BOOTSTRAP_STATE": state, "BOOELUO_SECRETS_DIR": secrets, "BOOELUO_BOORU_POSTGRES_HOST": "postgres-booru"}, "booru-plan")
	if strings.Contains(out, "with BOOELUO_BOORU_POSTGRES_HOST") {
		t.Errorf("plan overrides an explicit host:\n%s", out)
	}
	out, code = makeRun(t, nil, "booru-plan", "BOORU_DB_SERVER=elsewhere")
	if code == 0 || !strings.Contains(out, "BOORU_DB_SERVER must be postgres, postgres-booru or external") {
		t.Errorf("invalid server accepted (code %d):\n%s", code, out)
	}
}

// External servers need an explicit administrative credential; refused
// before any container command runs.
func TestProvisionRefusesBeforeCompose(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "compose-called")
	fake := "sh -c 'touch " + marker + "' --"
	out, code := makeRun(t, map[string]string{"BOOELUO_SECRETS_DIR": dir}, "booru-provision", "BOORU_DB_SERVER=external", "COMPOSE="+fake)
	if code == 0 || !strings.Contains(out, "needs BOORU_DB_ADMIN_USER and BOORU_DB_ADMIN_SECRET") {
		t.Errorf("external without admin (code %d):\n%s", code, out)
	}
	out, code = makeRun(t, map[string]string{"BOOELUO_SECRETS_DIR": dir}, "booru-provision", "BOORU_DB_SERVER=postgres", "COMPOSE="+fake)
	if code == 0 || !strings.Contains(out, "postgres_password is missing") {
		t.Errorf("missing admin secret (code %d):\n%s", code, out)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("compose was called although provisioning was refused")
	}
}

func TestSecretsInitIsAddOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	if out, code := makeRun(t, map[string]string{"BOOELUO_SECRETS_DIR": dir}, "booru-secrets-init"); code != 0 {
		t.Fatalf("secrets-init: %d\n%s", code, out)
	}
	formats := map[string]*regexp.Regexp{
		"moebooru_secret_key_base": regexp.MustCompile(`^[a-f0-9]{128}\n$`),
		"moebooru_service_api_key": regexp.MustCompile(`^[A-Za-z0-9]{43}\n$`),
		"moebooru_password_salt":   regexp.MustCompile(`^p[A-Za-z0-9]{47}\n$`),
		"moebooru_owner_password":  regexp.MustCompile(`^p[A-Za-z0-9]{47}\n$`),
		"moebooru_app_password":    regexp.MustCompile(`^p[A-Za-z0-9]{47}\n$`),
		"moebooru_admin_password":  regexp.MustCompile(`^p[A-Za-z0-9]{47}\n$`),
	}
	before := map[string]string{}
	for name, re := range formats {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !re.Match(b) {
			t.Errorf("%s has an unexpected format", name)
		}
		before[name] = string(b)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("secrets dir mode %v", st.Mode().Perm())
	}
	// A pre-existing (user-provided) file is kept, the rest unchanged.
	if err := os.WriteFile(filepath.Join(dir, "moebooru_admin_password"), []byte("chosen-by-admin\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before["moebooru_admin_password"] = "chosen-by-admin\n"
	out, code := makeRun(t, map[string]string{"BOOELUO_SECRETS_DIR": dir}, "booru-secrets-init")
	if code != 0 || strings.Contains(out, "created") {
		t.Errorf("rerun created files (code %d):\n%s", code, out)
	}
	for name, v := range before {
		if b, _ := os.ReadFile(filepath.Join(dir, name)); string(b) != v {
			t.Errorf("%s changed on rerun", name)
		}
	}
}

func readRepo(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot(t), rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Pinning rules of the Moebooru image (decisions recorded in docs/booru.md).
func TestContainerfilePins(t *testing.T) {
	cf := readRepo(t, "deploy/moebooru/Containerfile")
	for _, re := range []string{
		`(?m)^ARG RUBY_IMAGE=docker\.io/library/ruby:3\.4\.\d+-trixie@sha256:[0-9a-f]{64}$`,
		`(?m)^ARG GO_IMAGE=\S+@sha256:[0-9a-f]{64}$`,
		`(?m)^ARG MOEBOORU_COMMIT=fc5b4e2810d799075cfc28b350d6a819ea8f3100$`,
		`(?m)^ARG DEBIAN_SNAPSHOT=\d{8}T\d{6}Z$`,
		`test "\$\(git rev-parse HEAD\)" = "\$\{MOEBOORU_COMMIT\}"`,
		`https://snapshot\.debian\.org/archive/debian/\$\{DEBIAN_SNAPSHOT\}`,
		`https://snapshot\.debian\.org/archive/debian-security/\$\{DEBIAN_SNAPSHOT\}`,
		`Signed-By: /usr/share/keyrings/debian-archive-keyring\.pgp`,
		`dpkg-query -W`,
		`npm ci `,
		`BUNDLE_FROZEN=1`,
		`(?m)^USER 1000:1000$`,
	} {
		if !regexp.MustCompile(re).MatchString(cf) {
			t.Errorf("Containerfile lacks %s", re)
		}
	}
	for _, bad := range []string{"trusted=yes", "allow-unauthenticated", "AllowInsecureRepositories", "--allow-insecure", "deb.debian.org", ":latest", "mbspike"} {
		if strings.Contains(cf, bad) {
			t.Errorf("Containerfile contains %q", bad)
		}
	}
	if n := strings.Count(cf, "FROM --platform=linux/amd64 "); n != 3 {
		t.Errorf("%d stages pinned to linux/amd64, want 3", n)
	}
	// The booru-config build uses the repository's pinned Go image.
	goImage := regexp.MustCompile(`(?m)^ARG GO_IMAGE=(\S+)$`)
	d := goImage.FindStringSubmatch(readRepo(t, "Dockerfile"))
	c := goImage.FindStringSubmatch(cf)
	if d == nil || c == nil || d[1] != c[1] {
		t.Errorf("GO_IMAGE differs from the repository Dockerfile: %v vs %v", c, d)
	}
}

func TestNativeConfigDisablesSignups(t *testing.T) {
	lc := readRepo(t, "deploy/moebooru/local_config.rb")
	for _, want := range []string{`CONFIG["enable_signups"] = false`, `CONFIG["enable_account_email_activation"] = false`, `"MB_PASSWORD_SALT_FILE"`, `"MB_SECRET_KEY_BASE_FILE"`} {
		if !strings.Contains(lc, want) {
			t.Errorf("local_config.rb lacks %s", want)
		}
	}
	if regexp.MustCompile(`(?i)password_salt"\]\s*=\s*"`).MatchString(lc) {
		t.Error("local_config.rb hard-codes a password salt")
	}
	g := readRepo(t, "deploy/moebooru/booeluo_signup_guard.rb")
	if !strings.Contains(g, "prepend_before_action :booeluo_refuse_signup, only: GUARDED_ACTIONS") || !strings.Contains(g, "%i[create signup]") {
		t.Error("signup guard does not prepend a callback for create and signup")
	}
}
