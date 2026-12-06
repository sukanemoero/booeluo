package config

import "time"

// MetadataConfig configures the worker-metadata role (P1 B4): it reads the
// source metadata of stored posts through the Booru API (booru section,
// DependencyBooru) and records versioned snapshots.
type MetadataConfig struct {
	// Postgres optionally overrides the top-level postgres baseline for
	// this role (metadata.postgres; see PostgresOverride).
	Postgres PostgresOverride `yaml:"postgres"`
	// Worker holds the shared worker runtime settings of this role (same
	// keys and rules as the embedding worker section; fixture_root and
	// staging_root are unused: the worker never reads image inputs).
	Worker WorkerConfig `yaml:"worker"`
	// StaleAfter is the age of the last successful observation after which
	// readers report available metadata as stale (no automatic refresh).
	StaleAfter time.Duration `yaml:"stale_after"`
}

// validate checks the metadata settings. CONTRACT STUB: defaults,
// environment bindings (BOOELUO_METADATA_*) and validation are implemented
// by the deployment/config work package.
func (c MetadataConfig) validate() []error { return nil }
