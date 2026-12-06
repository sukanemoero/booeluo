package config

import "time"

// IngestionConfig configures the worker-ingestion role (P1 storage plan):
// it uploads staged_upload inputs to the Booru through its HTTP API,
// verifies the stored original and binds the asset revision to the post.
// The Booru client itself is configured in the booru section
// (DependencyBooru).
type IngestionConfig struct {
	// Postgres optionally overrides the top-level postgres baseline for
	// this role (ingestion.postgres; see PostgresOverride).
	Postgres PostgresOverride `yaml:"postgres"`
	// Worker holds the shared worker runtime settings of this role (same
	// keys, defaults and rules as the embedding worker section; fixture_root
	// is unused; staging_root is required).
	Worker WorkerConfig `yaml:"worker"`
	// VisibilityWindow is how long after an uncertain send the worker only
	// reconciles by lookup before it may re-send the identical bytes
	// (Moebooru commits a post that was still in flight about a second
	// later).
	VisibilityWindow time.Duration `yaml:"visibility_window"`
	// MaxSends bounds the sends of one upload operation across all
	// attempts (first send + tagless re-sends); afterwards the storage
	// becomes unresolved.
	MaxSends int `yaml:"max_sends"`
}

// validate checks the ingestion settings. CONTRACT STUB: defaults,
// environment bindings (BOOELUO_INGESTION_*) and validation are implemented
// by the deployment/config work package.
func (c IngestionConfig) validate() []error { return nil }
