// Package config loads and validates the shared runtime configuration of
// booeluo processing roles.
//
// Configuration is read from a YAML file, then selectively overridden by
// BOOELUO_* environment variables. Secrets (passwords) are never accepted from
// YAML: they come from an environment variable or, preferably, from a mounted
// secret file referenced by a *_FILE variable or a *_file YAML key.
//
// The resulting Config is validated as a whole; any invalid value causes Load
// to fail so that a process never starts with a partially valid configuration.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Role identifies the long-running or one-shot process a binary implements.
// It is supplied by the composition root (cmd/*), not by the config file.
type Role string

// Known processing roles. Roles are declared here so the configuration can be
// validated per role; their binaries are added by later branches.
const (
	RoleAPI             Role = "api"
	RoleCoordinator     Role = "coordinator"
	RoleOutbox          Role = "outbox"
	RoleWorkerEmbedding Role = "worker-embedding"
	RoleMigrate         Role = "migrate"
)

// Valid reports whether r is a known role.
func (r Role) Valid() bool {
	switch r {
	case RoleAPI, RoleCoordinator, RoleOutbox, RoleWorkerEmbedding, RoleMigrate:
		return true
	}
	return false
}

// Dependency is an external infrastructure dependency a role may require.
type Dependency string

// Infrastructure dependencies validated by this package.
const (
	DependencyPostgres Dependency = "postgres"
	DependencyNATS     Dependency = "nats"
)

// roleDependencies lists, per role, the infrastructure it requires. Only these
// sections are resolved and validated; there is no global mandatory
// dependency. Feature branches extend a role's entry only when its code needs
// the dependency.
//
//   - api: PostgreSQL only. Accepted jobs and their outbox records are committed
//     to PostgreSQL; status and SSE are served from PostgreSQL, so status
//     reads keep working during a broker outage.
//   - coordinator: PostgreSQL only. It schedules by writing outbox rows.
//   - outbox: PostgreSQL and NATS. It publishes committed outbox records.
//   - worker-embedding: PostgreSQL and NATS. It consumes JetStream work and
//     commits results to PostgreSQL.
//   - migrate: PostgreSQL only.
var roleDependencies = map[Role][]Dependency{
	RoleAPI:             {DependencyPostgres},
	RoleCoordinator:     {DependencyPostgres},
	RoleOutbox:          {DependencyPostgres, DependencyNATS},
	RoleWorkerEmbedding: {DependencyPostgres, DependencyNATS},
	RoleMigrate:         {DependencyPostgres},
}

// Dependencies returns a copy of the infrastructure dependencies required by
// r. It returns nil for an unknown role.
func (r Role) Dependencies() []Dependency {
	return append([]Dependency(nil), roleDependencies[r]...)
}

// Requires reports whether r requires dependency d.
func (r Role) Requires(d Dependency) bool {
	for _, x := range roleDependencies[r] {
		if x == d {
			return true
		}
	}
	return false
}

// Shutdown bounds accepted for Config.Shutdown.Timeout.
const (
	MinShutdownTimeout = time.Second
	MaxShutdownTimeout = 10 * time.Minute
)

// Postgres connection pool bounds.
const (
	MinPostgresMaxConns = 1
	MaxPostgresMaxConns = 100
)

// Config is the validated configuration shared by every processing role.
//
// The final design is per-service: each role defines its own configuration
// schema, defaults and validation (and its own file, e.g. configs/api.yaml)
// in the feature branch that introduces it, reusing this package's loader for
// YAML decoding, environment overrides and secret resolution. This shared
// structure holds only the settings common to all roles.
//
// Postgres and NATS are populated only when Role requires them (see
// Role.Dependencies). Sections a role does not require are neither resolved
// nor validated, and Load returns them zeroed so a role cannot use an
// unvalidated dependency.
type Config struct {
	Role     Role           `yaml:"-"`
	Log      LogConfig      `yaml:"log"`
	Shutdown ShutdownConfig `yaml:"shutdown"`
	Postgres PostgresConfig `yaml:"postgres"`
	NATS     NATSConfig     `yaml:"nats"`
}

// LogConfig controls structured logging.
type LogConfig struct {
	// Level is one of debug, info, warn, error.
	Level string `yaml:"level"`
	// Format is json or text.
	Format string `yaml:"format"`
}

// SlogLevel returns the parsed slog level. It is only meaningful on a
// validated Config.
func (l LogConfig) SlogLevel() slog.Level {
	lvl, _ := parseLogLevel(l.Level)
	return lvl
}

// ShutdownConfig bounds graceful shutdown.
type ShutdownConfig struct {
	// Timeout is the maximum time allowed to drain after a stop signal.
	Timeout time.Duration `yaml:"timeout"`
}

// PostgresConfig describes how to reach the processing PostgreSQL database.
// No connection is opened by this package.
type PostgresConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Database string `yaml:"database"`
	User     string `yaml:"user"`
	// SSLMode follows libpq: disable (default), allow, prefer, require,
	// verify-ca, verify-full. TLS is off unless configured.
	SSLMode string `yaml:"sslmode"`
	// SSLRootCert is a CA bundle file used to verify the server. Optional:
	// without it, verify-ca/verify-full use the system trust store.
	SSLRootCert string `yaml:"sslrootcert"`
	// SSLCert and SSLKey are a client certificate and its (unencrypted)
	// private key file for certificate authentication; set both or neither.
	SSLCert      string `yaml:"sslcert"`
	SSLKey       string `yaml:"sslkey"`
	MaxConns     int    `yaml:"max_conns"`
	PasswordFile string `yaml:"password_file"`
	Password     Secret `yaml:"-"`
}

// NATSConfig describes how to reach NATS JetStream. No connection is opened by
// this package.
type NATSConfig struct {
	URL          string `yaml:"url"`
	User         string `yaml:"user"`
	PasswordFile string `yaml:"password_file"`
	Password     Secret `yaml:"-"`
}

// defaults returns the baseline values applied before the YAML file.
// Values with security impact (credentials, hosts) have no default. TLS to
// PostgreSQL is off by default (sslmode disable) and enabled by configuration.
func defaults() Config {
	return Config{
		Log:      LogConfig{Level: "info", Format: "json"},
		Shutdown: ShutdownConfig{Timeout: 30 * time.Second},
		Postgres: PostgresConfig{Port: 5432, MaxConns: 10, SSLMode: "disable"},
	}
}

var (
	identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_\-]{0,62}$`)

	validSSLModes = map[string]bool{
		"disable": true, "allow": true, "prefer": true,
		"require": true, "verify-ca": true, "verify-full": true,
	}
)

// Validate checks every field and returns all problems joined together.
func (c *Config) Validate() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if !c.Role.Valid() {
		add("role %q is not a known role", c.Role)
	}

	if _, err := parseLogLevel(c.Log.Level); err != nil {
		add("log.level: %w", err)
	}
	switch c.Log.Format {
	case "json", "text":
	default:
		add("log.format %q must be json or text", c.Log.Format)
	}

	if c.Shutdown.Timeout < MinShutdownTimeout || c.Shutdown.Timeout > MaxShutdownTimeout {
		add("shutdown.timeout %s must be between %s and %s", c.Shutdown.Timeout, MinShutdownTimeout, MaxShutdownTimeout)
	}

	if c.Role.Requires(DependencyPostgres) {
		errs = append(errs, c.Postgres.validate()...)
	}
	if c.Role.Requires(DependencyNATS) {
		errs = append(errs, c.NATS.validate()...)
	}

	return errors.Join(errs...)
}

func (p PostgresConfig) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if strings.TrimSpace(p.Host) == "" || strings.ContainsAny(p.Host, " /?#@") {
		add("postgres.host %q must be a non-empty host name or address", p.Host)
	}
	if p.Port < 1 || p.Port > 65535 {
		add("postgres.port %d must be between 1 and 65535", p.Port)
	}
	if !identRe.MatchString(p.Database) {
		add("postgres.database %q must match %s", p.Database, identRe)
	}
	if !identRe.MatchString(p.User) {
		add("postgres.user %q must match %s", p.User, identRe)
	}
	if !validSSLModes[p.SSLMode] {
		add("postgres.sslmode %q must be one of disable, allow, prefer, require, verify-ca, verify-full", p.SSLMode)
	}
	for _, f := range []struct{ key, val string }{
		{"sslrootcert", p.SSLRootCert}, {"sslcert", p.SSLCert}, {"sslkey", p.SSLKey},
	} {
		if strings.ContainsAny(f.val, "\x00\n\r") {
			add("postgres.%s must be a single file path", f.key)
		}
	}
	if (p.SSLCert == "") != (p.SSLKey == "") {
		add("postgres.sslcert and postgres.sslkey must be set together")
	}
	if p.SSLMode == "disable" && (p.SSLRootCert != "" || p.SSLCert != "" || p.SSLKey != "") {
		add("postgres TLS files are configured but postgres.sslmode is disable; set require, verify-ca or verify-full")
	}
	if p.MaxConns < MinPostgresMaxConns || p.MaxConns > MaxPostgresMaxConns {
		add("postgres.max_conns %d must be between %d and %d", p.MaxConns, MinPostgresMaxConns, MaxPostgresMaxConns)
	}
	if p.Password.Empty() {
		add("postgres password is required (BOOELUO_POSTGRES_PASSWORD_FILE, postgres.password_file or BOOELUO_POSTGRES_PASSWORD)")
	}

	return errs
}

func (n NATSConfig) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if err := validateNATSURL(n.URL); err != nil {
		add("nats.url: %w", err)
	}
	if !identRe.MatchString(n.User) {
		add("nats.user %q must match %s", n.User, identRe)
	}
	if n.Password.Empty() {
		add("nats password is required (BOOELUO_NATS_PASSWORD_FILE, nats.password_file or BOOELUO_NATS_PASSWORD)")
	}
	return errs
}

func parseLogLevel(s string) (slog.Level, error) {
	switch s {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("%q must be one of debug, info, warn, error", s)
}

func validateNATSURL(raw string) error {
	if raw == "" {
		return errors.New("must not be empty")
	}
	if strings.Contains(raw, ",") {
		return errors.New("multiple server URLs are not supported in P0")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("is not a valid URL")
	}
	if u.Scheme != "nats" && u.Scheme != "tls" {
		return fmt.Errorf("scheme %q must be nats or tls", u.Scheme)
	}
	if u.User != nil {
		return errors.New("must not embed credentials; use nats.user and a password file")
	}
	if u.Hostname() == "" {
		return errors.New("must include a host")
	}
	if u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must not include a path, query or fragment")
	}
	return nil
}
