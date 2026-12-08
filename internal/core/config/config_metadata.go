package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// MetadataConfig configures the worker-metadata role (P1 B4): it reads the
// source metadata of stored posts through the Booru API (booru section,
// DependencyBooru) and records versioned snapshots.
type MetadataConfig struct {
	// Postgres optionally overrides the top-level postgres baseline for
	// this role (metadata.postgres; see PostgresOverride).
	Postgres PostgresOverride `yaml:"postgres"`
	// Worker holds the shared worker runtime settings of this role (same
	// keys and rules as the embedding worker section; fixture_root,
	// staging_root and max_input_bytes are unused: the worker never reads
	// image inputs).
	Worker WorkerConfig `yaml:"worker"`
	// The age after which metadata reads as stale is a reader setting:
	// api.metadata_stale_after (the API derives the stale state).
}

// Metadata bounds and defaults (role worker-metadata). The worker runtime
// settings (metadata.worker.*) share the embedding worker's bounds
// (MinWorker*/MaxWorker*): the metadata consumer has the same JetStream
// contract.
const (
	// DefaultMetadataHandlerTimeout bounds one attempt: one bounded post
	// read with its reported tag types (booru.http.request_timeout, default
	// 30s) plus the snapshot commit. It must exceed
	// booru.http.request_timeout.
	DefaultMetadataHandlerTimeout = 2 * time.Minute
	// DefaultMetadataRetryBackoffBase is larger than the embedding worker's
	// (2s): a transient failure is mostly an unreachable Booru, and the
	// step's attempts (jobs.P1MetadataMaxAttempts) should span an outage
	// of minutes instead of being spent within seconds. The backoff uses
	// full jitter, so this is an average, not a guaranteed minimum.
	DefaultMetadataRetryBackoffBase = 30 * time.Second
)

// defaultMetadata returns the metadata defaults applied before the YAML
// file: the embedding worker's runtime defaults except handler_timeout and
// retry_backoff_base, and none of the input settings (fixture_root,
// staging_root, max_input_bytes; unused by this role).
func defaultMetadata() MetadataConfig {
	return MetadataConfig{
		Worker: WorkerConfig{
			Concurrency: 1, LeaseDuration: 30 * time.Second, RenewInterval: 10 * time.Second,
			HandlerTimeout: DefaultMetadataHandlerTimeout, StoreTimeout: 5 * time.Second, FetchMaxWait: 10 * time.Second,
			NakDelay: 5 * time.Second, DrainDeadline: 15 * time.Second,
			RetryBackoffBase: DefaultMetadataRetryBackoffBase, RetryBackoffMax: 5 * time.Minute,
		},
	}
}

// metadataEnvBindings returns the BOOELUO_METADATA_* overrides of the
// metadata section (metadata.postgres is bound by the module resolver as
// BOOELUO_METADATA_POSTGRES_*). They are applied for every role, like the
// other sections' bindings; only worker-metadata keeps the section. The
// unused input settings have no binding.
func metadataEnvBindings(c *MetadataConfig) []envBinding {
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
	w := &c.Worker
	return []envBinding{
		{"METADATA_WORKER_CONCURRENCY", integer(&w.Concurrency)},
		{"METADATA_WORKER_LEASE_DURATION", duration(&w.LeaseDuration)},
		{"METADATA_WORKER_RENEW_INTERVAL", duration(&w.RenewInterval)},
		{"METADATA_WORKER_HANDLER_TIMEOUT", duration(&w.HandlerTimeout)},
		{"METADATA_WORKER_STORE_TIMEOUT", duration(&w.StoreTimeout)},
		{"METADATA_WORKER_FETCH_MAX_WAIT", duration(&w.FetchMaxWait)},
		{"METADATA_WORKER_NAK_DELAY", duration(&w.NakDelay)},
		{"METADATA_WORKER_DRAIN_DEADLINE", duration(&w.DrainDeadline)},
		{"METADATA_WORKER_RETRY_BACKOFF_BASE", duration(&w.RetryBackoffBase)},
		{"METADATA_WORKER_RETRY_BACKOFF_MAX", duration(&w.RetryBackoffMax)},
	}
}

// validate checks the metadata section on its own: the worker runtime rules
// of the embedding worker (reported as metadata.worker.*).
func (c MetadataConfig) validate() []error {
	var errs []error
	// The shared worker rules require fixture_root and bound
	// max_input_bytes, which this role does not use: validate with
	// placeholders and report every finding under the metadata.worker
	// prefix.
	w := c.Worker
	w.FixtureRoot, w.StagingRoot, w.MaxInputBytes = DefaultWorkerFixtureRoot, "", MinWorkerMaxInputBytes
	for _, err := range w.validate() {
		errs = append(errs, errors.New(strings.ReplaceAll(err.Error(), "worker.", "metadata.worker.")))
	}
	return errs
}

// validateMetadata checks the metadata section together with the settings
// of other sections it depends on (shutdown budget, connection pool, Booru
// request timeout), like the other workers' rules.
func (c *Config) validateMetadata() []error {
	errs := c.Metadata.validate()
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	w := c.Metadata.Worker
	if w.DrainDeadline > 0 && w.StoreTimeout > 0 && c.Shutdown.Timeout <= w.DrainDeadline+2*w.StoreTimeout {
		add("shutdown.timeout %s must exceed metadata.worker.drain_deadline + 2 x metadata.worker.store_timeout (%s)",
			c.Shutdown.Timeout, w.DrainDeadline+2*w.StoreTimeout)
	}
	if c.Postgres.MaxConns > 0 && c.Postgres.MaxConns < 2*w.Concurrency+1 {
		add("%s %d must be at least 2 x metadata.worker.concurrency + 1 (%d): each attempt renews its lease while its handler works",
			c.postgresSettingName("max_conns"), c.Postgres.MaxConns, 2*w.Concurrency+1)
	}
	// One attempt reads the stored binding, reads the post through the
	// Booru API (bounded by the request timeout) and may record a failure:
	// two store calls besides the read (the same rule as the role's startup
	// check, cmd/worker-metadata checkSettings). A disabled Booru is
	// reported by validateClient.
	if rt := c.Booru.HTTP.RequestTimeout; c.Booru.Enabled && rt > 0 && w.HandlerTimeout <= rt+2*w.StoreTimeout {
		add("metadata.worker.handler_timeout %s must exceed booru.http.request_timeout + 2 x metadata.worker.store_timeout (%s)",
			w.HandlerTimeout, rt+2*w.StoreTimeout)
	}
	return errs
}
