package config

// S7a: browser sessions, CORS, static UI hosting, the Booru BFF, media
// artifact reads and the admin system views of the api role. Every part is
// off by default: an existing configuration behaves exactly as before.

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// APISessionConfig configures browser sessions (POST /v1/session): an
// opaque HttpOnly SameSite=Strict cookie exchanged for a principal's token.
type APISessionConfig struct {
	// Enabled turns the session endpoints and cookie authentication on.
	Enabled bool `yaml:"enabled"`
	// TTL is the absolute lifetime of a client session (default 12h).
	TTL time.Duration `yaml:"ttl"`
	// IdleTimeout ends a session unused for this long (default 2h).
	IdleTimeout time.Duration `yaml:"idle_timeout"`
	// AllowAdmin permits administrator browser sessions (default false):
	// administrators otherwise use bearer tokens from the CLI only.
	AllowAdmin bool `yaml:"allow_admin"`
	// AdminTTL is the absolute lifetime of an administrator session
	// (default 1h, at most TTL).
	AdminTTL time.Duration `yaml:"admin_ttl"`
	// SecureCookie sets the cookie's Secure attribute and the __Host-
	// prefix (default true). Only a loopback development listener may set
	// false.
	SecureCookie *bool `yaml:"secure_cookie"`
	// MaxSessions bounds the in-memory session table (default 1024).
	MaxSessions int `yaml:"max_sessions"`
	// MaxLoginFailures per remote address and minute (default 10).
	MaxLoginFailures int `yaml:"max_login_failures"`
}

// Secure reports the effective secure_cookie setting (default true).
func (s APISessionConfig) Secure() bool { return s.SecureCookie == nil || *s.SecureCookie }

// APICORSConfig restricts cross-origin browser access. Empty (the default)
// allows same-origin use only: no CORS headers are ever sent.
type APICORSConfig struct {
	// AllowedOrigins are exact origins (scheme://host[:port]) that may call
	// the API with credentials.
	AllowedOrigins []string `yaml:"allowed_origins"`
}

// APIUIConfig optionally serves a built single-page application.
type APIUIConfig struct {
	// Dir is the directory holding index.html and the built assets
	// (empty: off, the default).
	Dir string `yaml:"dir"`
}

// APIBooruConfig configures the Booru BFF routes (/v1/booru/...).
type APIBooruConfig struct {
	// Enabled serves the BFF through the Moebooru adapter (needs the booru
	// client section).
	Enabled bool `yaml:"enabled"`
	// Edits: off (default), guarded (only with a detected and verified
	// writeback guard), unguarded (documented lost-update race; refused
	// while writeback.production is true).
	Edits string `yaml:"edits"`
}

// Booru edit modes.
const (
	BooruEditsOff       = "off"
	BooruEditsGuarded   = "guarded"
	BooruEditsUnguarded = "unguarded"
)

// EditMode returns the effective edit mode (default off).
func (b APIBooruConfig) EditMode() string {
	if b.Edits == "" {
		return BooruEditsOff
	}
	return b.Edits
}

// APIMediaConfig configures media served from Processing artifacts.
type APIMediaConfig struct {
	// ArtifactRoot is the content-addressed artifact store (read only):
	// asset samples and region crops (empty: those variants answer
	// media_unavailable).
	ArtifactRoot string `yaml:"artifact_root"`
	// MaxBytes bounds one served media body (default 64 MiB).
	MaxBytes int64 `yaml:"max_bytes"`
}

// APINATSMonitor names the NATS monitoring endpoint of one messaging
// backend (read-only /jsz).
type APINATSMonitor struct {
	Backend string `yaml:"backend"`
	URL     string `yaml:"url"`
}

// APISystemConfig configures the admin system views.
type APISystemConfig struct {
	// NATSMonitors lists monitoring endpoints per backend (optional).
	NATSMonitors []APINATSMonitor `yaml:"nats_monitors"`
}

func defaultAPIWeb(a *APIConfig) {
	a.Session = APISessionConfig{TTL: 12 * time.Hour, IdleTimeout: 2 * time.Hour, AdminTTL: time.Hour,
		MaxSessions: 1024, MaxLoginFailures: 10}
	a.Booru = APIBooruConfig{Edits: BooruEditsOff}
	a.Media = APIMediaConfig{MaxBytes: 64 << 20}
}

// NeedsBooruForAPI reports whether the api role needs the Booru HTTP
// client (S5 writeback/lifecycle or the S7a BFF).
func (c *Config) NeedsBooruForAPI() bool { return c.NeedsBooruForS5() || c.API.Booru.Enabled }

func (a APIConfig) validateWeb(writebackProduction bool) []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if a.Docs.TryItOut && !a.Docs.Enabled {
		add("api.docs.try_it_out requires api.docs.enabled")
	}
	if a.Docs.Enabled && !a.Session.Enabled {
		add("api.docs.enabled requires api.session.enabled for browser authentication")
	}
	s := a.Session
	if s.Enabled {
		if s.TTL < time.Minute || s.TTL > 30*24*time.Hour {
			add("api.session.ttl %s must be between 1m and 720h", s.TTL)
		}
		if s.IdleTimeout < time.Minute || s.IdleTimeout > s.TTL {
			add("api.session.idle_timeout %s must be between 1m and api.session.ttl", s.IdleTimeout)
		}
		if s.AdminTTL < time.Minute || s.AdminTTL > s.TTL {
			add("api.session.admin_ttl %s must be between 1m and api.session.ttl", s.AdminTTL)
		}
		if s.MaxSessions < 1 || s.MaxSessions > 100000 {
			add("api.session.max_sessions %d must be between 1 and 100000", s.MaxSessions)
		}
		if s.MaxLoginFailures < 1 || s.MaxLoginFailures > 1000 {
			add("api.session.max_login_failures %d must be between 1 and 1000", s.MaxLoginFailures)
		}
		if !s.Secure() && !a.TLS.Enabled() && !loopbackListen(a.ListenAddress) {
			add("api.session.secure_cookie false is allowed only on a loopback listener")
		}
	}
	for i, o := range a.CORS.AllowedOrigins {
		if err := validateOrigin(o); err != nil {
			add("api.cors.allowed_origins[%d] %q: %v", i, o, err)
		}
	}
	if d := a.UI.Dir; d != "" && (!filepath.IsAbs(d) || strings.ContainsAny(d, "\x00\n\r")) {
		add("api.ui.dir must be an absolute directory path")
	}
	switch a.Booru.EditMode() {
	case BooruEditsOff, BooruEditsGuarded:
	case BooruEditsUnguarded:
		if writebackProduction {
			add("api.booru.edits unguarded is refused while writeback.production is true (disposable Booru only)")
		}
	default:
		add("api.booru.edits must be off, guarded or unguarded")
	}
	if a.Booru.EditMode() != BooruEditsOff && !a.Booru.Enabled {
		add("api.booru.edits requires api.booru.enabled")
	}
	if d := a.Media.ArtifactRoot; d != "" && (!filepath.IsAbs(d) || strings.ContainsAny(d, "\x00\n\r")) {
		add("api.media.artifact_root must be an absolute directory path")
	}
	if a.Media.MaxBytes < 1<<20 || a.Media.MaxBytes > 1<<30 {
		add("api.media.max_bytes %d must be between 1 MiB and 1 GiB", a.Media.MaxBytes)
	}
	seen := map[string]bool{}
	if len(a.System.NATSMonitors) > 16 {
		add("api.system.nats_monitors lists at most 16 backends")
	}
	for i, m := range a.System.NATSMonitors {
		if !backendNameRe.MatchString(m.Backend) || seen[m.Backend] {
			add("api.system.nats_monitors[%d].backend %q must be a unique backend name", i, m.Backend)
		}
		seen[m.Backend] = true
		if err := validateMonitorURL(m.URL); err != nil {
			add("api.system.nats_monitors[%d].url: %v", i, err)
		}
	}
	return errs
}

var backendNameRe = identRe

func loopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// validateOrigin accepts scheme://host[:port] without path, query or user.
func validateOrigin(o string) error {
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an http or https origin")
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(o, "/") {
		return errors.New("must be exactly scheme://host[:port]")
	}
	if o != strings.ToLower(o) {
		return errors.New("must be lower case")
	}
	return nil
}

// validateMonitorURL accepts an http(s) URL of a loopback or private host
// without credentials, query or fragment (the NATS monitoring port is
// unauthenticated and must never be a public address).
func validateMonitorURL(raw string) error {
	u, err := ValidateBooruURL(raw)
	if err != nil {
		return err
	}
	host := u.Hostname()
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		// A service name on a private network (container DNS).
		if strings.Contains(host, ".") {
			return errors.New("must be a loopback/private IP address or a single-label service name")
		}
		return nil
	}
	if !ip.IsLoopback() && !ip.IsPrivate() {
		return errors.New("must be a loopback or private address")
	}
	return nil
}
