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

	"github.com/sukanemoero/booeluo/internal/core/jobs"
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

// NATS connection bounds.
const (
	MinNATSConnectTimeout = time.Second
	MaxNATSConnectTimeout = time.Minute
	MinNATSReconnectWait  = 100 * time.Millisecond
	MaxNATSReconnectWait  = time.Minute
	MinNATSMaxReconnects  = 1
	MaxNATSMaxReconnects  = 10000
)

// Outbox publisher bounds (role outbox).
const (
	MinOutboxBatchSize      = 1
	MaxOutboxBatchSize      = 500
	MinOutboxPollInterval   = 100 * time.Millisecond
	MaxOutboxPollInterval   = time.Minute
	MinOutboxPublishTimeout = 500 * time.Millisecond
	MaxOutboxPublishTimeout = time.Minute
	MinOutboxClaimTTL       = 5 * time.Second
	MinOutboxMaxAttempts    = 1
	MaxOutboxMaxAttempts    = 1000
	MinOutboxBackoff        = 100 * time.Millisecond
	MaxOutboxBackoffBase    = time.Minute
	// MaxOutboxClaimTTL and MaxOutboxBackoffCap bound the time between two
	// publishes of the same message ID: a retry happens at most
	// max(claim_ttl, backoff_max) + publish_timeout + poll_interval (+ the
	// relay's store timeout) after the previous attempt. With these caps
	// that stays below the 10-minute JetStream duplicate window of the jobs
	// stream (natsjs.DuplicateWindow, enforced by a unit test), so a
	// republish of a message the broker already stored is deduplicated.
	// Consumers must still tolerate duplicates (redelivery, operator
	// replays, broker state loss).
	MaxOutboxClaimTTL   = 5 * time.Minute
	MaxOutboxBackoffCap = 5 * time.Minute
)

// Coordinator bounds (role coordinator). Limits that the coordinator module
// and the domain enforce again are taken from internal/core/jobs (single
// source of truth), so a configuration that passes validation is always
// accepted by coordinator.New. The batch limit matches the PostgreSQL
// adapter's postgres.MaxScheduleBatch and postgres.MaxReclaimBatch (an
// adapter this package must not import; a unit test there checks it).
const (
	MinCoordinatorPollInterval       = 100 * time.Millisecond
	MaxCoordinatorPollInterval       = time.Minute
	MinCoordinatorBatchSize          = 1
	MaxCoordinatorBatchSize          = 1000
	MinCoordinatorStaleDispatchAfter = 30 * time.Second
	MaxCoordinatorStaleDispatchAfter = jobs.MaxStaleDispatchAfter
	MaxCoordinatorRedispatches       = jobs.MaxRedispatches
	MinCoordinatorRetryBackoff       = 100 * time.Millisecond
	MaxCoordinatorRetryBackoffBase   = time.Hour
	MaxCoordinatorRetryBackoffMax    = jobs.MaxRetryDelay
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
// Role.Dependencies) or the caller explicitly asks for them
// (LoadOptions.AlsoRequire). Sections that are not required are neither
// resolved nor validated, and Load returns them zeroed so a role cannot use
// an unvalidated dependency.
//
// Outbox and Coordinator are role-specific sections: each is validated and
// populated only for its role (RoleOutbox, RoleCoordinator) and zeroed for
// every other role.
type Config struct {
	Role     Role           `yaml:"-"`
	Log      LogConfig      `yaml:"log"`
	Shutdown ShutdownConfig `yaml:"shutdown"`
	Postgres PostgresConfig `yaml:"postgres"`
	NATS     NATSConfig     `yaml:"nats"`
	Outbox   OutboxConfig   `yaml:"outbox"`

	Coordinator CoordinatorConfig `yaml:"coordinator"`

	// extra holds dependencies required in addition to the role's own
	// (LoadOptions.AlsoRequire).
	extra []Dependency
}

// Requires reports whether this configuration resolved and validated
// dependency d, either because the role requires it or because the caller
// asked for it explicitly.
func (c *Config) Requires(d Dependency) bool {
	if c.Role.Requires(d) {
		return true
	}
	for _, x := range c.extra {
		if x == d {
			return true
		}
	}
	return false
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
//
// TLS rule: TLS is enabled exactly when the URL scheme is tls://. A tls://
// URL without a tls block verifies the server against the system trust
// store. Setting any tls.* field with a nats:// URL is rejected, so TLS
// settings can never be silently ignored. (A server that itself requires
// TLS still upgrades a nats:// connection; the client then verifies it with
// the system trust store.)
type NATSConfig struct {
	URL          string        `yaml:"url"`
	User         string        `yaml:"user"`
	PasswordFile string        `yaml:"password_file"`
	Password     Secret        `yaml:"-"`
	TLS          NATSTLSConfig `yaml:"tls"`
	// ConnectTimeout bounds a single connection attempt.
	ConnectTimeout time.Duration `yaml:"connect_timeout"`
	// ReconnectWait is the base wait between reconnection attempts (the
	// client adds jitter).
	ReconnectWait time.Duration `yaml:"reconnect_wait"`
	// MaxReconnects bounds consecutive reconnection attempts after a lost
	// connection; afterwards the connection is closed and the role exits
	// non-zero so the container runtime restarts it.
	MaxReconnects int `yaml:"max_reconnects"`
}

// NATSTLSConfig holds optional TLS file paths. Files are read when the
// connection is created; a missing or invalid file fails startup.
type NATSTLSConfig struct {
	// CAFile is a PEM CA bundle used to verify the server. Optional: the
	// system trust store is used without it.
	CAFile string `yaml:"ca_file"`
	// CertFile and KeyFile are a client certificate and its unencrypted
	// PEM private key for mutual TLS; set both or neither.
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
	// ServerName overrides the host name verified in the server
	// certificate (default: the URL host).
	ServerName string `yaml:"server_name"`
}

// Configured reports whether any TLS setting is present.
func (t NATSTLSConfig) Configured() bool { return t != (NATSTLSConfig{}) }

// TLSEnabled reports whether the connection uses TLS (tls:// URL).
func (n NATSConfig) TLSEnabled() bool {
	u, err := url.Parse(n.URL)
	return err == nil && u.Scheme == "tls"
}

// OutboxConfig configures the outbox publisher role.
//
// Every claimed batch is published sequentially, each publish bounded by
// PublishTimeout, so ClaimTTL must exceed BatchSize * PublishTimeout; a
// claim that still expires mid-batch only causes a republish with the same
// message ID (deduplicated by JetStream within its duplicate window).
type OutboxConfig struct {
	// BatchSize bounds the rows claimed per iteration.
	BatchSize int `yaml:"batch_size"`
	// PollInterval is the idle wait when no row is due.
	PollInterval time.Duration `yaml:"poll_interval"`
	// PublishTimeout bounds one publish including the wait for PubAck.
	PublishTimeout time.Duration `yaml:"publish_timeout"`
	// ClaimTTL is the claim lifetime (database time); expired claims are
	// claimable again.
	ClaimTTL time.Duration `yaml:"claim_ttl"`
	// MaxAttempts bounds failed publish attempts per row; the row is then
	// marked dead.
	MaxAttempts int `yaml:"max_attempts"`
	// BackoffBase and BackoffMax configure the capped exponential retry
	// backoff (with jitter) between failed attempts. BackoffMax is capped
	// (MaxOutboxBackoffCap) so retries stay within the broker's duplicate
	// window.
	BackoffBase time.Duration `yaml:"backoff_base"`
	BackoffMax  time.Duration `yaml:"backoff_max"`
}

// CoordinatorConfig configures the coordinator role (scheduling ticks).
type CoordinatorConfig struct {
	// PollInterval is the wait between ticks when no phase hit its batch
	// limit (and after a failed tick).
	PollInterval time.Duration `yaml:"poll_interval"`
	// BatchSize bounds the candidates of each scheduling phase per tick
	// (queue, dependency settlement, dispatch recovery).
	BatchSize int `yaml:"batch_size"`
	// ReclaimBatchSize bounds expired leases reclaimed per tick.
	ReclaimBatchSize int `yaml:"reclaim_batch_size"`
	// StaleDispatchAfter is the base time a published dispatch may stay
	// unclaimed before the step is redispatched; it doubles with every
	// redispatch of the step (up to 16x). Keep it above the broker's
	// redelivery span (jobs consumer AckWait 60s x MaxDeliver 10 = 10m)
	// plus normal queueing delay; the default is 15m.
	StaleDispatchAfter time.Duration `yaml:"stale_dispatch_after"`
	// MaxRedispatches is the redispatch budget per step (lost dispatches;
	// reset only by an explicit job retry). 0 fails a step at its first
	// lost dispatch.
	MaxRedispatches int `yaml:"max_redispatches"`
	// RetryBackoffBase and RetryBackoffMax configure the capped exponential
	// backoff with full jitter before a step whose lease expired is due
	// again.
	RetryBackoffBase time.Duration `yaml:"retry_backoff_base"`
	RetryBackoffMax  time.Duration `yaml:"retry_backoff_max"`
}

// defaults returns the baseline values applied before the YAML file.
// Values with security impact (credentials, hosts) have no default. TLS to
// PostgreSQL is off by default (sslmode disable) and enabled by configuration.
func defaults() Config {
	return Config{
		Log:      LogConfig{Level: "info", Format: "json"},
		Shutdown: ShutdownConfig{Timeout: 30 * time.Second},
		Postgres: PostgresConfig{Port: 5432, MaxConns: 10, SSLMode: "disable"},
		NATS:     NATSConfig{ConnectTimeout: 5 * time.Second, ReconnectWait: 2 * time.Second, MaxReconnects: 60},
		Outbox: OutboxConfig{
			BatchSize: 16, PollInterval: time.Second, PublishTimeout: 5 * time.Second,
			ClaimTTL: 2 * time.Minute, MaxAttempts: 20, BackoffBase: time.Second, BackoffMax: 5 * time.Minute,
		},
		Coordinator: CoordinatorConfig{
			PollInterval: time.Second, BatchSize: 64, ReclaimBatchSize: 64, StaleDispatchAfter: 15 * time.Minute,
			MaxRedispatches: 3, RetryBackoffBase: 2 * time.Second, RetryBackoffMax: 5 * time.Minute,
		},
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

	if c.Requires(DependencyPostgres) {
		errs = append(errs, c.Postgres.validate()...)
	}
	if c.Requires(DependencyNATS) {
		errs = append(errs, c.NATS.validate()...)
	}
	if c.Role == RoleOutbox {
		errs = append(errs, c.Outbox.validate()...)
	}
	if c.Role == RoleCoordinator {
		errs = append(errs, c.Coordinator.validate()...)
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
	t := n.TLS
	for _, f := range []struct{ key, val string }{
		{"ca_file", t.CAFile}, {"cert_file", t.CertFile}, {"key_file", t.KeyFile},
	} {
		if strings.ContainsAny(f.val, "\x00\n\r") {
			add("nats.tls.%s must be a single file path", f.key)
		}
	}
	if t.ServerName != "" && (strings.ContainsAny(t.ServerName, " /?#@:\x00\n\r") || len(t.ServerName) > 253) {
		add("nats.tls.server_name %q must be a host name", t.ServerName)
	}
	if (t.CertFile == "") != (t.KeyFile == "") {
		add("nats.tls.cert_file and nats.tls.key_file must be set together")
	}
	if t.Configured() && !n.TLSEnabled() {
		add("nats TLS settings are configured but nats.url does not use the tls:// scheme; use tls://host:port to enable TLS")
	}
	if n.ConnectTimeout < MinNATSConnectTimeout || n.ConnectTimeout > MaxNATSConnectTimeout {
		add("nats.connect_timeout %s must be between %s and %s", n.ConnectTimeout, MinNATSConnectTimeout, MaxNATSConnectTimeout)
	}
	if n.ReconnectWait < MinNATSReconnectWait || n.ReconnectWait > MaxNATSReconnectWait {
		add("nats.reconnect_wait %s must be between %s and %s", n.ReconnectWait, MinNATSReconnectWait, MaxNATSReconnectWait)
	}
	if n.MaxReconnects < MinNATSMaxReconnects || n.MaxReconnects > MaxNATSMaxReconnects {
		add("nats.max_reconnects %d must be between %d and %d", n.MaxReconnects, MinNATSMaxReconnects, MaxNATSMaxReconnects)
	}
	return errs
}

func (o OutboxConfig) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	durationIn := func(key string, v, lo, hi time.Duration) {
		if v < lo || v > hi {
			add("outbox.%s %s must be between %s and %s", key, v, lo, hi)
		}
	}
	if o.BatchSize < MinOutboxBatchSize || o.BatchSize > MaxOutboxBatchSize {
		add("outbox.batch_size %d must be between %d and %d", o.BatchSize, MinOutboxBatchSize, MaxOutboxBatchSize)
	}
	durationIn("poll_interval", o.PollInterval, MinOutboxPollInterval, MaxOutboxPollInterval)
	durationIn("publish_timeout", o.PublishTimeout, MinOutboxPublishTimeout, MaxOutboxPublishTimeout)
	durationIn("claim_ttl", o.ClaimTTL, MinOutboxClaimTTL, MaxOutboxClaimTTL)
	if o.MaxAttempts < MinOutboxMaxAttempts || o.MaxAttempts > MaxOutboxMaxAttempts {
		add("outbox.max_attempts %d must be between %d and %d", o.MaxAttempts, MinOutboxMaxAttempts, MaxOutboxMaxAttempts)
	}
	durationIn("backoff_base", o.BackoffBase, MinOutboxBackoff, MaxOutboxBackoffBase)
	if o.BackoffMax < max(o.BackoffBase, MinOutboxBackoff) || o.BackoffMax > MaxOutboxBackoffCap {
		add("outbox.backoff_max %s must be between backoff_base and %s (retries of a message must stay within the broker duplicate window)", o.BackoffMax, MaxOutboxBackoffCap)
	}
	if o.BatchSize >= MinOutboxBatchSize && o.BatchSize <= MaxOutboxBatchSize &&
		o.ClaimTTL <= time.Duration(o.BatchSize)*o.PublishTimeout {
		add("outbox.claim_ttl %s must exceed batch_size * publish_timeout (%s)", o.ClaimTTL, time.Duration(o.BatchSize)*o.PublishTimeout)
	}
	return errs
}

func (o CoordinatorConfig) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	durationIn := func(key string, v, lo, hi time.Duration) {
		if v < lo || v > hi {
			add("coordinator.%s %s must be between %s and %s", key, v, lo, hi)
		}
	}
	intIn := func(key string, v, lo, hi int) {
		if v < lo || v > hi {
			add("coordinator.%s %d must be between %d and %d", key, v, lo, hi)
		}
	}
	durationIn("poll_interval", o.PollInterval, MinCoordinatorPollInterval, MaxCoordinatorPollInterval)
	intIn("batch_size", o.BatchSize, MinCoordinatorBatchSize, MaxCoordinatorBatchSize)
	intIn("reclaim_batch_size", o.ReclaimBatchSize, MinCoordinatorBatchSize, MaxCoordinatorBatchSize)
	durationIn("stale_dispatch_after", o.StaleDispatchAfter, MinCoordinatorStaleDispatchAfter, MaxCoordinatorStaleDispatchAfter)
	intIn("max_redispatches", o.MaxRedispatches, 0, MaxCoordinatorRedispatches)
	durationIn("retry_backoff_base", o.RetryBackoffBase, MinCoordinatorRetryBackoff, MaxCoordinatorRetryBackoffBase)
	if o.RetryBackoffMax < max(o.RetryBackoffBase, MinCoordinatorRetryBackoff) || o.RetryBackoffMax > MaxCoordinatorRetryBackoffMax {
		add("coordinator.retry_backoff_max %s must be between retry_backoff_base and %s", o.RetryBackoffMax, MaxCoordinatorRetryBackoffMax)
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
