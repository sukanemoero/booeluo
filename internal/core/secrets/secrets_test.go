package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const testPEM = "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"

type fakeFS map[string]string

func (f fakeFS) read(p string) ([]byte, error) {
	v, ok := f[p]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: p, Err: fs.ErrNotExist}
	}
	return []byte(v), nil
}

type fakeEnv map[string]string

func (e fakeEnv) lookup(k string) (string, bool) { v, ok := e[k]; return v, ok }

func resolver(files fakeFS, env fakeEnv) *Resolver {
	return &Resolver{ReadFile: files.read, LookupEnv: env.lookup}
}

// writeDir creates files (name -> content) in a new directory.
func writeDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, v := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// writeKubeDir creates the layout of a mounted Kubernetes Secret volume:
// <dir>/..2026_12_06_00_00_00.000000001/<key> holds the data,
// <dir>/..data -> ..2026_12_06_..., <dir>/<key> -> ..data/<key>.
func writeKubeDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	ts := "..2026_12_06_00_00_00.000000001"
	if err := os.Mkdir(filepath.Join(dir, ts), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, v := range files {
		if err := os.WriteFile(filepath.Join(dir, ts, name), []byte(v), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join("..data", name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(ts, filepath.Join(dir, "..data")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestResolvePrecedence(t *testing.T) {
	files := fakeFS{"/f": "from-file\n", "/env-f": "from-env-file"}
	dir := writeDir(t, map[string]string{"password": "from-dir\n"})
	tests := []struct {
		name     string
		src      Source
		env      fakeEnv
		want     string
		warnings int
	}{
		{"nothing", Source{Name: "x"}, nil, "", 0},
		{"direct only", Source{Name: "x", Value: New("direct")}, nil, "direct", 0},
		{"file only", Source{Name: "x", File: "/f"}, nil, "from-file", 0},
		{"dir only", Source{Name: "x", Dir: dir, Key: "password"}, nil, "from-dir", 0},
		{"file wins over direct", Source{Name: "x", Value: New("direct"), File: "/f"}, nil, "from-file", 1},
		{"dir wins over direct", Source{Name: "x", Value: New("direct"), Dir: dir, Key: "password"}, nil, "from-dir", 1},
		{"file wins over dir and direct", Source{Name: "x", Value: New("direct"), File: "/f", Dir: dir, Key: "password"}, nil, "from-file", 1},
		{"env direct over yaml direct", Source{Name: "x", Value: New("direct"), Env: "E"}, fakeEnv{"E": "env-direct"}, "env-direct", 0},
		{"env file over yaml file", Source{Name: "x", File: "/f", FileEnv: "EF"}, fakeEnv{"EF": "/env-f"}, "from-env-file", 0},
		{"yaml file wins over env direct", Source{Name: "x", File: "/f", Env: "E"}, fakeEnv{"E": "env-direct"}, "from-file", 1},
		{"optional missing key falls back", Source{Name: "x", Value: New("direct"), Dir: dir, Key: "absent", Optional: true}, nil, "direct", 0},
		{"broken dir ignored when file wins", Source{Name: "x", File: "/f", Dir: dir, Key: "absent"}, nil, "from-file", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := resolver(files, tt.env)
			got, err := r.Resolve(tt.src, ModeLine)
			if err != nil {
				t.Fatal(err)
			}
			if got.Reveal() != tt.want {
				t.Fatalf("got %q, want %q", got.Reveal(), tt.want)
			}
			if w := r.Warnings(); len(w) != tt.warnings {
				t.Fatalf("warnings = %q, want %d", w, tt.warnings)
			}
			for _, w := range r.Warnings() {
				if !strings.Contains(w, "x:") || !strings.Contains(w, "using the") {
					t.Errorf("warning does not name the setting/source: %q", w)
				}
				for _, v := range []string{"from-file", "from-dir", "env-direct", "from-env-file"} {
					if strings.Contains(w, v) {
						t.Errorf("warning leaks a value: %q", w)
					}
				}
			}
		})
	}
}

func TestResolveWarningNamesSettingOnly(t *testing.T) {
	r := resolver(fakeFS{"/f": "s3cr3t-file"}, nil)
	if _, err := r.Resolve(Source{Name: "postgres.password", Value: New("s3cr3t-direct"), File: "/f"}, ModeLine); err != nil {
		t.Fatal(err)
	}
	w := r.Warnings()
	if len(w) != 1 || w[0] != "postgres.password: file and direct value are both configured; using the file" {
		t.Fatalf("warnings = %q", w)
	}
}

func TestResolveErrors(t *testing.T) {
	files := fakeFS{"/empty": "", "/multi": "line-one-s3cr3t\nline-two\n", "/big": strings.Repeat("x", MaxLineBytes+1),
		"/nul": "a\x00b", "/notpem": "just-s3cr3t-text"}
	tests := []struct {
		name string
		src  Source
		mode Mode
		env  fakeEnv
		want string
	}{
		{"missing file", Source{Name: "x", File: "/missing"}, ModeLine, nil, "x: read file"},
		{"empty file", Source{Name: "x", File: "/empty"}, ModeLine, nil, "x: value is empty"},
		{"multi-line", Source{Name: "x", File: "/multi"}, ModeLine, nil, "single line"},
		{"oversized", Source{Name: "x", File: "/big"}, ModeLine, nil, "exceeds 4096 bytes"},
		{"nul", Source{Name: "x", File: "/nul"}, ModeLine, nil, "single line"},
		{"direct multi-line", Source{Name: "x", Value: New("a\nline-one-s3cr3t")}, ModeLine, nil, "single line"},
		{"empty env", Source{Name: "x", Env: "E"}, ModeLine, fakeEnv{"E": ""}, "E is set but empty"},
		{"empty file env", Source{Name: "x", FileEnv: "EF"}, ModeLine, fakeEnv{"EF": ""}, "EF is set but empty"},
		{"not pem", Source{Name: "x", File: "/notpem"}, ModePEM, nil, "no PEM block"},
		{"pem nul", Source{Name: "x", Value: New(testPEM + "\x00")}, ModePEM, nil, "must be PEM text"},
		{"missing dir key", Source{Name: "x", Dir: t.TempDir(), Key: "password"}, ModeLine, nil, "x: secret directory"},
		{"missing dir", Source{Name: "x", Dir: "/nonexistent-booeluo-dir", Key: "password", Optional: true}, ModeLine, nil, "secret directory"},
		{"bad mode", Source{Name: "x"}, Mode(99), nil, "unknown secret mode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolver(files, tt.env).Resolve(tt.src, tt.mode)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", err, tt.want)
			}
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Fatalf("error leaks the value: %v", err)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{"pw\n": "pw", "pw\r\n": "pw", "pw": "pw", "p w": "p w"} {
		got, err := Normalize([]byte(in), ModeLine)
		if err != nil || got != want {
			t.Errorf("line %q = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := Normalize([]byte("pw\n\n"), ModeLine); err == nil {
		t.Error("two trailing newlines accepted as a single line")
	}
	got, err := Normalize([]byte("\n  "+testPEM+"\n\n"), ModePEM)
	if err != nil || got != testPEM {
		t.Fatalf("pem = %q, %v", got, err)
	}
	if _, err := Normalize([]byte(strings.Repeat("x", MaxPEMBytes+1)), ModePEM); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversized pem: %v", err)
	}
	if _, err := Normalize([]byte(testPEM+strings.Repeat(" ", MaxLineBytes)), ModePEM); err != nil {
		t.Fatalf("PEM larger than the line limit rejected: %v", err)
	}
}

func TestSecretNeverLeaks(t *testing.T) {
	s := New("hunter2-value")
	var buf strings.Builder
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", "secret", s, "struct", struct{ S Secret }{s})
	j, err := json.Marshal(struct{ S Secret }{s})
	if err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{
		"%v": fmt.Sprintf("%v", s), "%+v": fmt.Sprintf("%+v", struct{ S Secret }{s}), "%#v": fmt.Sprintf("%#v", s),
		"%s": fmt.Sprintf("%s", s), "%q": fmt.Sprintf("%q", s), "json": string(j), "slog": buf.String(),
	} {
		if strings.Contains(out, "hunter2") {
			t.Errorf("%s leaks: %s", name, out)
		}
	}
	if s.Reveal() != "hunter2-value" || s.Empty() || !(Secret{}).Empty() {
		t.Fatal("Reveal/Empty")
	}
	var d Secret
	if err := d.UnmarshalText([]byte("decoded")); err != nil || d.Reveal() != "decoded" {
		t.Fatal("UnmarshalText")
	}
}

func TestReadFileLimited(t *testing.T) {
	dir := writeDir(t, map[string]string{"ok": "abc", "big": strings.Repeat("x", 11)})
	if b, err := ReadFileLimited(filepath.Join(dir, "ok"), 10); err != nil || string(b) != "abc" {
		t.Fatalf("ok: %q %v", b, err)
	}
	if _, err := ReadFileLimited(filepath.Join(dir, "big"), 10); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("big: %v", err)
	}
	if _, err := ReadFileLimited(dir, 10); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("directory: %v", err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	if err := withinDeadline(t, func() error { _, err := ReadFileLimited(fifo, 10); return err }); err == nil ||
		!strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("fifo: %v", err)
	}
	if err := withinDeadline(t, func() error { _, err := ReadFileLimited("/dev/null", 10); return err }); err == nil ||
		!strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("device: %v", err)
	}
}

// withinDeadline runs fn and fails the test if it blocks (a FIFO opened
// without O_NONBLOCK and without a writer blocks forever).
func withinDeadline(t *testing.T, fn func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("read blocked on a non-regular file")
		return nil
	}
}

func TestReadDirKeyRejectsFIFO(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "password"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	// Also reached through an in-directory symlink.
	if err := os.Symlink("password", filepath.Join(dir, "linked")); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"password", "linked"} {
		err := withinDeadline(t, func() error { _, err := ReadDirKey(dir, key, 100); return err })
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("%s: %v", key, err)
		}
	}
	// And through Resolve with a FIFO as the plain file (default reader).
	r := &Resolver{LookupEnv: fakeEnv{}.lookup}
	err := withinDeadline(t, func() error {
		_, err := r.Resolve(Source{Name: "x", File: filepath.Join(dir, "password")}, ModeLine)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("resolve fifo: %v", err)
	}
}

func TestReadDirKey(t *testing.T) {
	plain := writeDir(t, map[string]string{"password": "pw\n", "tls.crt": testPEM})
	if b, err := ReadDirKey(plain, "password", 100); err != nil || string(b) != "pw\n" {
		t.Fatalf("plain: %q %v", b, err)
	}
	if _, err := ReadDirKey(plain, "password", 2); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("limit: %v", err)
	}
	if _, err := ReadDirKey(plain, "absent", 100); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing key: %v, want ErrNotExist", err)
	}
	if _, err := ReadDirKey(filepath.Join(plain, "nope"), "password", 100); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing directory must fail and not look like a missing key: %v", err)
	}

	// Kubernetes Secret volume layout with ..data symlinks.
	kube := writeKubeDir(t, map[string]string{"password": "kube-pw"})
	if b, err := ReadDirKey(kube, "password", 100); err != nil || string(b) != "kube-pw" {
		t.Fatalf("..data layout: %q %v", b, err)
	}

	for _, key := range []string{"..data", "..", ".", "", "../password", "a/b", "/etc/passwd", ".hidden", "..2026_12_06_00_00_00.000000001"} {
		if _, err := ReadDirKey(kube, key, 100); err == nil || !strings.Contains(err.Error(), "not a plain file name") {
			t.Errorf("key %q: %v", key, err)
		}
	}

	// Escapes: absolute symlink, relative symlink out of the directory,
	// and a ..data link pointing outside.
	outsideDir := writeDir(t, map[string]string{"secret": "outside-value"})
	outside := filepath.Join(outsideDir, "secret")
	esc := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(esc, "abs")); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(esc, outside)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, filepath.Join(esc, "rel")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(esc, "..data")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("..data/secret", filepath.Join(esc, "viadata")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(esc, "subdir"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"abs", "rel", "viadata"} {
		b, err := ReadDirKey(esc, key, 100)
		if err == nil || strings.Contains(string(b), "outside-value") {
			t.Errorf("escape via %s not rejected: %q %v", key, b, err)
		}
		if err != nil && strings.Contains(err.Error(), "outside-value") {
			t.Errorf("error leaks content: %v", err)
		}
	}
	if _, err := ReadDirKey(esc, "subdir", 100); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("directory key: %v", err)
	}
}

func TestReadCNPGAppSecret(t *testing.T) {
	full := map[string]string{
		"username": "app", "user": "app", "password": "cnpg-s3cr3t", "host": "cluster-rw", "port": "5432",
		"dbname": "app", "uri": "postgresql://app:cnpg-s3cr3t@cluster-rw.ns:5432/app", "pgpass": "cluster-rw:5432:app:app:cnpg-s3cr3t\n",
		"jdbc-uri": "jdbc:postgresql://cluster-rw.ns:5432/app?password=cnpg-s3cr3t&user=app",
		"fqdn-uri": "x", "fqdn-jdbc-uri": "y",
	}
	for name, dir := range map[string]string{"plain": writeDir(t, full), "kube ..data": writeKubeDir(t, full)} {
		s, err := ReadCNPGAppSecret(dir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if s.Username != "app" || s.Password.Reveal() != "cnpg-s3cr3t" || s.Host != "cluster-rw" || s.Port != 5432 ||
			s.DBName != "app" || !strings.HasPrefix(s.URI.Reveal(), "postgresql://") {
			t.Fatalf("%s: %+v", name, s)
		}
		if out := fmt.Sprintf("%+v", s); strings.Contains(out, "cnpg-s3cr3t") {
			t.Fatalf("formatted secret leaks: %s", out)
		}
	}

	// Minimal hand-made directory; "user" as a fallback for "username".
	s, err := ReadCNPGAppSecret(writeDir(t, map[string]string{"user": "u1", "password": "p\n"}))
	if err != nil || s.Username != "u1" || s.Password.Reveal() != "p" || s.Host != "" || s.Port != 0 {
		t.Fatalf("minimal: %+v %v", s, err)
	}

	bad := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"no password", map[string]string{"username": "u"}, "key password is required"},
		{"no username", map[string]string{"password": "cnpg-s3cr3t"}, "key username is required"},
		{"bad port", map[string]string{"username": "u", "password": "cnpg-s3cr3t", "port": "70000"}, "key port"},
		{"port text", map[string]string{"username": "u", "password": "cnpg-s3cr3t", "port": "abc"}, "key port"},
		{"bad host", map[string]string{"username": "u", "password": "cnpg-s3cr3t", "host": "a/b"}, "key host"},
		{"host list", map[string]string{"username": "u", "password": "cnpg-s3cr3t", "host": "a,b"}, "key host"},
		{"host semicolon", map[string]string{"username": "u", "password": "cnpg-s3cr3t", "host": "a;b"}, "key host"},
		{"space user", map[string]string{"username": "a b", "password": "cnpg-s3cr3t"}, "key username"},
		{"multi-line password", map[string]string{"username": "u", "password": "cnpg-s3cr3t\nx"}, "single line"},
		{"bad dbname", map[string]string{"username": "u", "password": "cnpg-s3cr3t", "dbname": "a b"}, "key dbname"},
	}
	for _, tt := range bad {
		_, err := ReadCNPGAppSecret(writeDir(t, tt.files))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: err = %v, want %q", tt.name, err, tt.want)
		} else if strings.Contains(err.Error(), "cnpg-s3cr3t") {
			t.Errorf("%s: error leaks the password: %v", tt.name, err)
		}
	}
	if _, err := ReadCNPGAppSecret("/nonexistent-booeluo-cnpg"); err == nil {
		t.Error("missing directory accepted")
	}
}

func TestReadTLSDir(t *testing.T) {
	keyPEM := "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"
	b, err := ReadTLSDir(writeKubeDir(t, map[string]string{"ca.crt": testPEM, "tls.crt": testPEM, "tls.key": keyPEM}))
	if err != nil || string(b.CA) != testPEM || string(b.Cert) != testPEM || b.Key.Reveal() != keyPEM {
		t.Fatalf("full: %+v %v", b, err)
	}
	b, err = ReadTLSDir(writeDir(t, map[string]string{"ca.crt": testPEM}))
	if err != nil || len(b.CA) == 0 || b.Cert != nil || !b.Key.Empty() {
		t.Fatalf("ca only: %+v %v", b, err)
	}
	if _, err := ReadTLSDir(writeDir(t, map[string]string{"tls.crt": testPEM})); err == nil || !strings.Contains(err.Error(), "together") {
		t.Fatalf("cert without key: %v", err)
	}
	if _, err := ReadTLSDir(writeDir(t, map[string]string{"tls.crt": testPEM, "tls.key": "not-pem-s3cr3t"})); err == nil ||
		!strings.Contains(err.Error(), "no PEM block") || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("bad key: %v", err)
	}
	if _, err := ReadTLSDir("/nonexistent-booeluo-tls"); err == nil {
		t.Fatal("missing directory accepted")
	}
	b, err = ReadTLSDir(t.TempDir())
	if err != nil || b.CA != nil || b.Cert != nil {
		t.Fatalf("empty dir: %+v %v", b, err)
	}
}

func TestValidHost(t *testing.T) {
	for _, h := range []string{"db", "db.example.test", "10.0.0.1", "::1", "fe80::1%eth0", "cluster-rw.ns.svc"} {
		if !ValidHost(h) {
			t.Errorf("%q rejected", h)
		}
	}
	for _, h := range []string{"", "a,b", "a, b", "a;b", "a b", "a\tb", "a/b", "a?b", "a#b", "u@h", "a\x00", "a\x7f", strings.Repeat("a", 254)} {
		if ValidHost(h) {
			t.Errorf("%q accepted", h)
		}
	}
}
