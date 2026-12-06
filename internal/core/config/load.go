package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// EnvPrefix is the prefix of every environment variable read by Load.
const EnvPrefix = "BOOELUO_"

// Size limits for files read during loading.
const (
	maxConfigFileBytes = 1 << 20 // 1 MiB
	maxSecretFileBytes = 4 << 10 // 4 KiB
)

// LoadOptions controls Load. Zero-valued function fields default to the
// process environment and file system.
type LoadOptions struct {
	// Role is the role of the calling binary. Required.
	Role Role
	// Path is the YAML configuration file. Required.
	Path string
	// LookupEnv defaults to os.LookupEnv.
	LookupEnv func(string) (string, bool)
	// ReadFile defaults to os.ReadFile (with size limits enforced by Load).
	ReadFile func(string) ([]byte, error)
	// AlsoRequire lists dependencies to resolve and validate in addition to
	// the role's own, for an invocation that explicitly needs them (for
	// example `migrate -provision-nats`). Without it the role's
	// dependencies are unchanged.
	AlsoRequire []Dependency
}

// Load reads, overrides, resolves secrets for and validates the configuration.
// Errors never include secret values.
func Load(opts LoadOptions) (*Config, error) {
	if opts.LookupEnv == nil {
		opts.LookupEnv = os.LookupEnv
	}
	if opts.ReadFile == nil {
		opts.ReadFile = readFileLimited
	}
	if opts.Path == "" {
		return nil, errors.New("config: path is required")
	}

	raw, err := opts.ReadFile(opts.Path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", opts.Path, err)
	}
	if len(raw) > maxConfigFileBytes {
		return nil, fmt.Errorf("config: %s exceeds %d bytes", opts.Path, maxConfigFileBytes)
	}

	cfg := defaults()
	if err := decodeStrict(raw, &cfg); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", opts.Path, err)
	}
	cfg.Role = opts.Role
	if !cfg.Role.Valid() {
		return nil, fmt.Errorf("config: role %q is not a known role", cfg.Role)
	}
	for _, d := range opts.AlsoRequire {
		if d != DependencyPostgres && d != DependencyNATS {
			return nil, fmt.Errorf("config: unknown dependency %q", d)
		}
	}
	cfg.extra = append([]Dependency(nil), opts.AlsoRequire...)

	if err := applyEnv(&cfg, opts.LookupEnv); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	if err := resolveSecrets(&cfg, opts.LookupEnv, opts.ReadFile); err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	// Cross-role rules are checked while both sections are still present
	// (a shared file such as the Compose configuration holds both).
	cfg.crossRole = crossRoleErrors(&cfg)
	// Drop sections the role does not require so that an unvalidated
	// dependency can never be used by the role.
	if !cfg.Requires(DependencyPostgres) {
		cfg.Postgres = PostgresConfig{}
	}
	if !cfg.Requires(DependencyNATS) {
		cfg.NATS = NATSConfig{}
	}
	if cfg.Role != RoleOutbox {
		cfg.Outbox = OutboxConfig{}
	}
	if cfg.Role != RoleCoordinator {
		cfg.Coordinator = CoordinatorConfig{}
	}
	if cfg.Role != RoleWorkerEmbedding {
		cfg.Worker = WorkerConfig{}
	}
	if cfg.Role != RoleAPI {
		cfg.API = APIConfig{}
	}
	if !cfg.Role.usesHealthListener() {
		cfg.Health = HealthConfig{}
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config: invalid configuration:\n%w", err)
	}
	return &cfg, nil
}

// decodeStrict decodes exactly one YAML document and rejects unknown keys.
func decodeStrict(raw []byte, cfg *Config) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return errors.New("file is empty")
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("multiple YAML documents are not allowed")
	}
	return nil
}

type envBinding struct {
	name string
	set  func(string) error
}

func applyEnv(cfg *Config, lookup func(string) (string, bool)) error {
	str := func(dst *string) func(string) error {
		return func(v string) error { *dst = v; return nil }
	}
	integer := func(dst *int) func(string) error {
		return func(v string) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return errors.New("must be an integer")
			}
			*dst = n
			return nil
		}
	}
	integer64 := func(dst *int64) func(string) error {
		return func(v string) error {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return errors.New("must be an integer")
			}
			*dst = n
			return nil
		}
	}
	boolean := func(dst *bool) func(string) error {
		return func(v string) error {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return errors.New("must be true or false")
			}
			*dst = b
			return nil
		}
	}
	list := func(dst *[]string) func(string) error {
		return func(v string) error {
			var out []string
			for _, item := range strings.Split(v, ",") {
				item = strings.TrimSpace(item)
				if item == "" {
					return errors.New("must be a comma-separated list without empty items")
				}
				out = append(out, item)
			}
			*dst = out
			return nil
		}
	}
	duration := func(dst *time.Duration) func(string) error {
		return func(v string) error {
			d, err := time.ParseDuration(v)
			if err != nil {
				return errors.New("must be a Go duration such as 30s")
			}
			*dst = d
			return nil
		}
	}

	bindings := []envBinding{
		{"LOG_LEVEL", str(&cfg.Log.Level)},
		{"LOG_FORMAT", str(&cfg.Log.Format)},
		{"SHUTDOWN_TIMEOUT", duration(&cfg.Shutdown.Timeout)},
		{"HEALTH_LISTEN_ADDRESS", str(&cfg.Health.ListenAddress)},
		{"POSTGRES_HOST", str(&cfg.Postgres.Host)},
		{"POSTGRES_PORT", integer(&cfg.Postgres.Port)},
		{"POSTGRES_DATABASE", str(&cfg.Postgres.Database)},
		{"POSTGRES_USER", str(&cfg.Postgres.User)},
		{"POSTGRES_SCHEMA", str(&cfg.Postgres.Schema)},
		{"POSTGRES_SSLMODE", str(&cfg.Postgres.SSLMode)},
		{"POSTGRES_SSLROOTCERT", str(&cfg.Postgres.SSLRootCert)},
		{"POSTGRES_SSLCERT", str(&cfg.Postgres.SSLCert)},
		{"POSTGRES_SSLKEY", str(&cfg.Postgres.SSLKey)},
		{"POSTGRES_MAX_CONNS", integer(&cfg.Postgres.MaxConns)},
		{"POSTGRES_PASSWORD_FILE", str(&cfg.Postgres.PasswordFile)},
		{"NATS_URL", str(&cfg.NATS.URL)},
		{"NATS_USER", str(&cfg.NATS.User)},
		{"NATS_PASSWORD_FILE", str(&cfg.NATS.PasswordFile)},
		{"NATS_TLS_CA_FILE", str(&cfg.NATS.TLS.CAFile)},
		{"NATS_TLS_CERT_FILE", str(&cfg.NATS.TLS.CertFile)},
		{"NATS_TLS_KEY_FILE", str(&cfg.NATS.TLS.KeyFile)},
		{"NATS_TLS_SERVER_NAME", str(&cfg.NATS.TLS.ServerName)},
		{"NATS_CONNECT_TIMEOUT", duration(&cfg.NATS.ConnectTimeout)},
		{"NATS_RECONNECT_WAIT", duration(&cfg.NATS.ReconnectWait)},
		{"NATS_MAX_RECONNECTS", integer(&cfg.NATS.MaxReconnects)},
		{"OUTBOX_BATCH_SIZE", integer(&cfg.Outbox.BatchSize)},
		{"OUTBOX_POLL_INTERVAL", duration(&cfg.Outbox.PollInterval)},
		{"OUTBOX_PUBLISH_TIMEOUT", duration(&cfg.Outbox.PublishTimeout)},
		{"OUTBOX_CLAIM_TTL", duration(&cfg.Outbox.ClaimTTL)},
		{"OUTBOX_MAX_ATTEMPTS", integer(&cfg.Outbox.MaxAttempts)},
		{"OUTBOX_BACKOFF_BASE", duration(&cfg.Outbox.BackoffBase)},
		{"OUTBOX_BACKOFF_MAX", duration(&cfg.Outbox.BackoffMax)},
		{"COORDINATOR_POLL_INTERVAL", duration(&cfg.Coordinator.PollInterval)},
		{"COORDINATOR_BATCH_SIZE", integer(&cfg.Coordinator.BatchSize)},
		{"COORDINATOR_RECLAIM_BATCH_SIZE", integer(&cfg.Coordinator.ReclaimBatchSize)},
		{"COORDINATOR_STALE_DISPATCH_AFTER", duration(&cfg.Coordinator.StaleDispatchAfter)},
		{"COORDINATOR_MAX_REDISPATCHES", integer(&cfg.Coordinator.MaxRedispatches)},
		{"COORDINATOR_RETRY_BACKOFF_BASE", duration(&cfg.Coordinator.RetryBackoffBase)},
		{"COORDINATOR_RETRY_BACKOFF_MAX", duration(&cfg.Coordinator.RetryBackoffMax)},
		{"WORKER_CONCURRENCY", integer(&cfg.Worker.Concurrency)},
		{"WORKER_LEASE_DURATION", duration(&cfg.Worker.LeaseDuration)},
		{"WORKER_RENEW_INTERVAL", duration(&cfg.Worker.RenewInterval)},
		{"WORKER_HANDLER_TIMEOUT", duration(&cfg.Worker.HandlerTimeout)},
		{"WORKER_STORE_TIMEOUT", duration(&cfg.Worker.StoreTimeout)},
		{"WORKER_FETCH_MAX_WAIT", duration(&cfg.Worker.FetchMaxWait)},
		{"WORKER_NAK_DELAY", duration(&cfg.Worker.NakDelay)},
		{"WORKER_DRAIN_DEADLINE", duration(&cfg.Worker.DrainDeadline)},
		{"WORKER_RETRY_BACKOFF_BASE", duration(&cfg.Worker.RetryBackoffBase)},
		{"WORKER_RETRY_BACKOFF_MAX", duration(&cfg.Worker.RetryBackoffMax)},
		{"WORKER_FIXTURE_ROOT", str(&cfg.Worker.FixtureRoot)},
		{"WORKER_STAGING_ROOT", str(&cfg.Worker.StagingRoot)},
		{"WORKER_MAX_INPUT_BYTES", integer64(&cfg.Worker.MaxInputBytes)},
		{"API_LISTEN_ADDRESS", str(&cfg.API.ListenAddress)},
		{"API_TLS_CERT_FILE", str(&cfg.API.TLS.CertFile)},
		{"API_TLS_KEY_FILE", str(&cfg.API.TLS.KeyFile)},
		{"API_MAX_BODY_BYTES", integer64(&cfg.API.MaxBodyBytes)},
		{"API_READ_HEADER_TIMEOUT", duration(&cfg.API.ReadHeaderTimeout)},
		{"API_READ_TIMEOUT", duration(&cfg.API.ReadTimeout)},
		{"API_WRITE_TIMEOUT", duration(&cfg.API.WriteTimeout)},
		{"API_IDLE_TIMEOUT", duration(&cfg.API.IdleTimeout)},
		{"API_REQUEST_TIMEOUT", duration(&cfg.API.RequestTimeout)},
		{"API_DEFAULT_PAGE_SIZE", integer(&cfg.API.DefaultPageSize)},
		{"API_MAX_PAGE_SIZE", integer(&cfg.API.MaxPageSize)},
		{"API_SSE_POLL_INTERVAL", duration(&cfg.API.SSE.PollInterval)},
		{"API_SSE_KEEPALIVE_INTERVAL", duration(&cfg.API.SSE.KeepaliveInterval)},
		{"API_SSE_MAX_DURATION", duration(&cfg.API.SSE.MaxDuration)},
		{"API_SSE_MAX_CONNECTIONS", integer(&cfg.API.SSE.MaxConnections)},
		{"API_SSE_BATCH_SIZE", integer(&cfg.API.SSE.BatchSize)},
		{"API_UPLOADS_ENABLED", boolean(&cfg.API.Uploads.Enabled)},
		{"API_UPLOADS_STAGING_ROOT", str(&cfg.API.Uploads.StagingRoot)},
		{"API_UPLOADS_MAX_BYTES", integer64(&cfg.API.Uploads.MaxBytes)},
		{"API_UPLOADS_MAX_PIXELS", integer64(&cfg.API.Uploads.MaxPixels)},
		{"API_UPLOADS_ALLOWED_FORMATS", list(&cfg.API.Uploads.AllowedFormats)},
		{"API_UPLOADS_QUOTA_BYTES", integer64(&cfg.API.Uploads.QuotaBytes)},
		{"API_UPLOADS_CLEANUP_INTERVAL", duration(&cfg.API.Uploads.Cleanup.Interval)},
		{"API_UPLOADS_CLEANUP_ORPHAN_GRACE", duration(&cfg.API.Uploads.Cleanup.OrphanGrace)},
		{"API_UPLOADS_CLEANUP_RETENTION", duration(&cfg.API.Uploads.Cleanup.Retention)},
		{"API_UPLOADS_CLEANUP_BATCH_SIZE", integer(&cfg.API.Uploads.Cleanup.BatchSize)},
	}
	// Token file of each principal declared in the file (the principal
	// list itself is configured in YAML only).
	for i := range cfg.API.Principals {
		p := &cfg.API.Principals[i]
		if principalNameRe.MatchString(p.Name) {
			bindings = append(bindings, envBinding{principalEnvName(p.Name), str(&p.TokenFile)})
		}
	}

	var errs []error
	for _, b := range bindings {
		name := EnvPrefix + b.name
		v, ok := lookup(name)
		if !ok {
			continue
		}
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is set but empty", name))
			continue
		}
		if err := b.set(v); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

// resolveSecrets resolves only the secrets of dependencies the role requires,
// so a role never needs (or reads) credentials for services it does not use.
func resolveSecrets(cfg *Config, lookup func(string) (string, bool), readFile func(string) ([]byte, error)) error {
	if cfg.Requires(DependencyPostgres) {
		pg, err := resolveSecret("POSTGRES_PASSWORD", cfg.Postgres.PasswordFile, lookup, readFile)
		if err != nil {
			return err
		}
		cfg.Postgres.Password = pg
	}
	if cfg.Requires(DependencyNATS) {
		nats, err := resolveSecret("NATS_PASSWORD", cfg.NATS.PasswordFile, lookup, readFile)
		if err != nil {
			return err
		}
		cfg.NATS.Password = nats
	}
	if cfg.Role == RoleAPI {
		if err := resolveAPITokens(cfg, readFile); err != nil {
			return err
		}
	}
	return nil
}

// resolveSecret reads a secret from either a file or a direct environment
// variable. Configuring both is rejected as ambiguous.
func resolveSecret(name, file string, lookup func(string) (string, bool), readFile func(string) ([]byte, error)) (Secret, error) {
	envName := EnvPrefix + name
	direct, hasDirect := lookup(envName)
	if hasDirect && direct == "" {
		return Secret{}, fmt.Errorf("%s is set but empty", envName)
	}
	if hasDirect && file != "" {
		return Secret{}, fmt.Errorf("%s and a password file are both configured; use only one", envName)
	}
	if hasDirect {
		return NewSecret(direct), nil
	}
	if file == "" {
		return Secret{}, nil
	}
	v, err := readSecretFile(strings.ToLower(name), file, readFile)
	if err != nil {
		return Secret{}, err
	}
	return NewSecret(v), nil
}

// readSecretFile reads a single-line secret file. Errors name the label and
// at most the path (from the OS error), never the content.
func readSecretFile(label, file string, readFile func(string) ([]byte, error)) (string, error) {
	raw, err := readFile(file)
	if err != nil {
		return "", fmt.Errorf("read %s secret file: %w", label, err)
	}
	if len(raw) > maxSecretFileBytes {
		return "", fmt.Errorf("%s secret file exceeds %d bytes", label, maxSecretFileBytes)
	}
	v := strings.TrimSuffix(string(raw), "\n")
	v = strings.TrimSuffix(v, "\r")
	if v == "" {
		return "", fmt.Errorf("%s secret file is empty", label)
	}
	if strings.ContainsAny(v, "\r\n\x00") {
		return "", fmt.Errorf("%s secret file must contain a single line", label)
	}
	return v, nil
}

// readFileLimited reads at most one byte beyond the larger size limit so that
// oversized files are detected without reading them fully into memory.
func readFileLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxConfigFileBytes+1))
}
