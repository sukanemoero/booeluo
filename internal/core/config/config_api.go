package config

import (
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DefaultAPIListenAddress binds the API to the loopback interface. A
// container sets BOOELUO_API_LISTEN_ADDRESS=0.0.0.0:8080 and publishes the
// port on the host loopback only.
const DefaultAPIListenAddress = "127.0.0.1:8080"

// API role bounds.
const (
	MinAPIMaxBodyBytes      = 1 << 10
	MaxAPIMaxBodyBytes      = 1 << 20
	MinAPITimeout           = time.Second
	MaxAPIReadHeaderTimeout = time.Minute
	MaxAPIReadTimeout       = 5 * time.Minute
	MaxAPIWriteTimeout      = 5 * time.Minute
	MaxAPIIdleTimeout       = 10 * time.Minute
	MaxAPIRequestTimeout    = 2 * time.Minute
	MinAPIPageSize          = 1
	// MaxAPIPageSize matches the job listing limit of the persistence
	// adapter (postgres.MaxJobPage; checked by a unit test there).
	MaxAPIPageSize          = 500
	MinAPISSEPollInterval   = 100 * time.Millisecond
	MaxAPISSEPollInterval   = 30 * time.Second
	MinAPISSEKeepalive      = time.Second
	MaxAPISSEKeepalive      = 5 * time.Minute
	MinAPISSEMaxDuration    = time.Minute
	MaxAPISSEMaxDuration    = 24 * time.Hour
	MinAPISSEMaxConnections = 1
	MaxAPISSEMaxConnections = 10000
	MinAPISSEBatchSize      = 1
	// MaxAPISSEBatchSize matches postgres.MaxEventPage.
	MaxAPISSEBatchSize = 1000
	MaxAPIPrincipals   = 32
	// MinAPITokenLen and MaxAPITokenLen bound bearer tokens read from token
	// files (printable ASCII without spaces). 32 characters of a random
	// alphanumeric token carry about 190 bits.
	MinAPITokenLen = 32
	MaxAPITokenLen = 1024
)

// API principal roles.
const (
	APIRoleClient = "client"
	APIRoleAdmin  = "admin"
)

var (
	// principalNameRe is also a valid jobs principal (stored with every
	// accepted job) and maps to an environment variable name.
	principalNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
	tokenRe         = regexp.MustCompile(`^[\x21-\x7e]+$`)
)

// APIConfig configures the HTTP API role.
type APIConfig struct {
	// ListenAddress is host:port (default 127.0.0.1:8080).
	ListenAddress string `yaml:"listen_address"`
	// Principals are the callers allowed to use the API. Each has a role
	// and a bearer token read from TokenFile (never from YAML).
	Principals []APIPrincipal `yaml:"principals"`
	// TLS optionally serves HTTPS directly (off by default; a TLS
	// terminating reverse proxy is the alternative).
	TLS APITLSConfig `yaml:"tls"`
	// MaxBodyBytes bounds request bodies.
	MaxBodyBytes int64 `yaml:"max_body_bytes"`
	// Server timeouts (net/http). WriteTimeout is lifted per request for
	// SSE streams, which are bounded by SSE.MaxDuration instead.
	ReadHeaderTimeout time.Duration `yaml:"read_header_timeout"`
	ReadTimeout       time.Duration `yaml:"read_timeout"`
	WriteTimeout      time.Duration `yaml:"write_timeout"`
	IdleTimeout       time.Duration `yaml:"idle_timeout"`
	// RequestTimeout bounds the handling (database work) of one non-stream
	// request; it must be below WriteTimeout.
	RequestTimeout time.Duration `yaml:"request_timeout"`
	// DefaultPageSize and MaxPageSize bound job listings.
	DefaultPageSize int          `yaml:"default_page_size"`
	MaxPageSize     int          `yaml:"max_page_size"`
	SSE             APISSEConfig `yaml:"sse"`
}

// APIPrincipal is one API caller.
type APIPrincipal struct {
	// Name identifies the caller; it is stored with the jobs it submits.
	Name string `yaml:"name"`
	// Role is client (own jobs) or admin (all jobs, management endpoints).
	Role string `yaml:"role"`
	// TokenFile holds the bearer token (a single line). Override with
	// BOOELUO_API_PRINCIPAL_<NAME>_TOKEN_FILE.
	TokenFile string `yaml:"token_file"`
	// Token is read from TokenFile.
	Token Secret `yaml:"-"`
}

// APITLSConfig enables HTTPS on the listener; set both files or neither.
type APITLSConfig struct {
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
}

// Enabled reports whether the listener serves TLS.
func (t APITLSConfig) Enabled() bool { return t.CertFile != "" || t.KeyFile != "" }

// APISSEConfig bounds the server-sent event streams.
type APISSEConfig struct {
	// PollInterval is the database polling interval per stream.
	PollInterval time.Duration `yaml:"poll_interval"`
	// KeepaliveInterval is the silence after which a comment line is sent
	// (checked at each poll, so at least PollInterval).
	KeepaliveInterval time.Duration `yaml:"keepalive_interval"`
	// MaxDuration closes a stream after this time; clients reconnect with
	// Last-Event-ID.
	MaxDuration time.Duration `yaml:"max_duration"`
	// MaxConnections bounds concurrent streams of the process.
	MaxConnections int `yaml:"max_connections"`
	// BatchSize bounds events read per poll.
	BatchSize int `yaml:"batch_size"`
}

// principalEnvName returns the token file override variable (without the
// BOOELUO_ prefix) of a principal.
func principalEnvName(name string) string {
	return "API_PRINCIPAL_" + strings.ToUpper(name) + "_TOKEN_FILE"
}

func (a APIConfig) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	durationIn := func(key string, v, lo, hi time.Duration) {
		if v < lo || v > hi {
			add("api.%s %s must be between %s and %s", key, v, lo, hi)
		}
	}
	intIn := func(key string, v, lo, hi int) {
		if v < lo || v > hi {
			add("api.%s %d must be between %d and %d", key, v, lo, hi)
		}
	}

	if err := validateListenAddress(a.ListenAddress); err != nil {
		add("api.listen_address %q: %v", a.ListenAddress, err)
	}
	if len(a.Principals) == 0 || len(a.Principals) > MaxAPIPrincipals {
		add("api.principals must list 1..%d principals", MaxAPIPrincipals)
	}
	names := map[string]bool{}
	tokens := map[string]string{}
	for i, p := range a.Principals {
		if !principalNameRe.MatchString(p.Name) {
			add("api.principals[%d].name %q must match %s", i, p.Name, principalNameRe)
		} else if names[p.Name] {
			add("api.principals[%d].name %q is duplicated", i, p.Name)
		}
		names[p.Name] = true
		if p.Role != APIRoleClient && p.Role != APIRoleAdmin {
			add("api.principals[%d].role %q must be client or admin", i, p.Role)
		}
		if strings.TrimSpace(p.TokenFile) == "" || strings.ContainsAny(p.TokenFile, "\x00\n\r") {
			add("api.principals[%d].token_file must be a single file path", i)
		}
		if p.Token.Empty() {
			add("api.principals[%d] (%s) has no token (token_file or BOOELUO_%s)", i, p.Name, principalEnvName(p.Name))
			continue
		}
		if prev, dup := tokens[p.Token.Reveal()]; dup {
			add("api.principals %q and %q share a token; every principal needs its own", prev, p.Name)
		}
		tokens[p.Token.Reveal()] = p.Name
	}
	t := a.TLS
	for _, f := range []struct{ key, val string }{{"cert_file", t.CertFile}, {"key_file", t.KeyFile}} {
		if strings.ContainsAny(f.val, "\x00\n\r") {
			add("api.tls.%s must be a single file path", f.key)
		}
	}
	if (t.CertFile == "") != (t.KeyFile == "") {
		add("api.tls.cert_file and api.tls.key_file must be set together")
	}
	if a.MaxBodyBytes < MinAPIMaxBodyBytes || a.MaxBodyBytes > MaxAPIMaxBodyBytes {
		add("api.max_body_bytes %d must be between %d and %d", a.MaxBodyBytes, MinAPIMaxBodyBytes, MaxAPIMaxBodyBytes)
	}
	durationIn("read_header_timeout", a.ReadHeaderTimeout, MinAPITimeout, MaxAPIReadHeaderTimeout)
	durationIn("read_timeout", a.ReadTimeout, MinAPITimeout, MaxAPIReadTimeout)
	durationIn("write_timeout", a.WriteTimeout, MinAPITimeout, MaxAPIWriteTimeout)
	durationIn("idle_timeout", a.IdleTimeout, MinAPITimeout, MaxAPIIdleTimeout)
	durationIn("request_timeout", a.RequestTimeout, MinAPITimeout, MaxAPIRequestTimeout)
	if a.ReadHeaderTimeout > a.ReadTimeout {
		add("api.read_header_timeout %s must not exceed api.read_timeout %s", a.ReadHeaderTimeout, a.ReadTimeout)
	}
	if a.RequestTimeout >= a.WriteTimeout {
		add("api.request_timeout %s must be below api.write_timeout %s so errors can still be written", a.RequestTimeout, a.WriteTimeout)
	}
	intIn("max_page_size", a.MaxPageSize, MinAPIPageSize, MaxAPIPageSize)
	intIn("default_page_size", a.DefaultPageSize, MinAPIPageSize, MaxAPIPageSize)
	if a.DefaultPageSize > a.MaxPageSize {
		add("api.default_page_size %d must not exceed api.max_page_size %d", a.DefaultPageSize, a.MaxPageSize)
	}
	s := a.SSE
	durationIn("sse.poll_interval", s.PollInterval, MinAPISSEPollInterval, MaxAPISSEPollInterval)
	durationIn("sse.keepalive_interval", s.KeepaliveInterval, MinAPISSEKeepalive, MaxAPISSEKeepalive)
	durationIn("sse.max_duration", s.MaxDuration, MinAPISSEMaxDuration, MaxAPISSEMaxDuration)
	// Keepalives are checked at each poll, so a shorter keepalive interval
	// could never be honored.
	if s.KeepaliveInterval < s.PollInterval {
		add("api.sse.keepalive_interval %s must be at least api.sse.poll_interval %s", s.KeepaliveInterval, s.PollInterval)
	}
	intIn("sse.max_connections", s.MaxConnections, MinAPISSEMaxConnections, MaxAPISSEMaxConnections)
	intIn("sse.batch_size", s.BatchSize, MinAPISSEBatchSize, MaxAPISSEBatchSize)
	return errs
}

func validateListenAddress(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("must be host:port")
	}
	if strings.ContainsAny(host, " /?#@") {
		return fmt.Errorf("invalid host")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	return nil
}

// resolveAPITokens reads every principal's bearer token from its token file
// (never from YAML or a direct environment variable).
func resolveAPITokens(cfg *Config, readFile func(string) ([]byte, error)) error {
	for i := range cfg.API.Principals {
		p := &cfg.API.Principals[i]
		if p.TokenFile == "" {
			continue // reported by validation
		}
		label := "api principal " + strconv.Quote(p.Name) + " token"
		v, err := readSecretFile(label, p.TokenFile, readFile)
		if err != nil {
			return err
		}
		if len(v) < MinAPITokenLen || len(v) > MaxAPITokenLen || !tokenRe.MatchString(v) {
			return fmt.Errorf("%s file must hold %d..%d printable ASCII characters without spaces", label, MinAPITokenLen, MaxAPITokenLen)
		}
		p.Token = NewSecret(v)
	}
	return nil
}
