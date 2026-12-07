package config

import (
	"errors"
	"fmt"
	"time"
)

// WritebackConfig configures the S5 tag writeback ledger (api and
// worker-metadata). Writeback is OFF by default: mode off proposes,
// exports and sends nothing.
type WritebackConfig struct {
	// Mode: off (default), dry_run, export, review or guarded_auto.
	Mode string `yaml:"mode"`
	// Production refuses every send (review sends and guarded_auto).
	// Default true; only a disposable Booru may set false.
	Production *bool `yaml:"production"`
	// AllowUnguardedReviewedSend lets review mode send approved proposals
	// to a Booru without a verified conditional update (documented
	// lost-update race). Default false; refused with production.
	AllowUnguardedReviewedSend bool          `yaml:"allow_unguarded_reviewed_send"`
	MaxAttempts                int           `yaml:"max_attempts"`
	MaxTagsPerSend             int           `yaml:"max_tags_per_send"`
	CapabilityTTL              time.Duration `yaml:"capability_ttl"`
	SendingTimeout             time.Duration `yaml:"sending_timeout"`
	// Interval of the worker-metadata reconcile/run loop (default 1m).
	Interval time.Duration `yaml:"interval"`
	// Batch bounds one reconcile or run pass (default 16).
	Batch int `yaml:"batch"`
}

// IsProduction reports the effective production flag (default true).
func (w WritebackConfig) IsProduction() bool { return w.Production == nil || *w.Production }

// Enabled reports whether writeback is configured to do anything.
func (w WritebackConfig) Enabled() bool { return w.Mode != "" && w.Mode != "off" }

// LifecycleConfig configures the S5 integrity watchdog (hosted by
// worker-metadata; the api serves its status and operator routes).
type LifecycleConfig struct {
	// Enabled runs the watchdog loop in worker-metadata (default false;
	// run one worker-metadata replica with it enabled).
	Enabled bool `yaml:"enabled"`
	// Interval between scans (default 10m, at least 1m).
	Interval time.Duration `yaml:"interval"`
	// BatchSize (default 50, 1..100) and MaxBatches per scan (default 1).
	BatchSize  int `yaml:"batch_size"`
	MaxBatches int `yaml:"max_batches"`
	// VerifyContent re-reads originals and compares SHA-256 (default false).
	VerifyContent bool `yaml:"verify_content"`
	// MaxChangeFraction (default 0.5) and MinMassSample (default 4): a batch
	// where more targets would change status is evidence only.
	MaxChangeFraction float64 `yaml:"max_change_fraction"`
	MinMassSample     int     `yaml:"min_mass_sample"`
	// Thresholds are the consecutive conclusive observations a status
	// change needs. missing, unknown and deletion_pending must be >= 2,
	// so a single 404 never changes anything.
	Thresholds LifecycleThresholds `yaml:"thresholds"`
}

// LifecycleThresholds are the per-status confirmation counts.
type LifecycleThresholds struct {
	Missing         int `yaml:"missing"`
	Changed         int `yaml:"changed"`
	DeletionPending int `yaml:"deletion_pending"`
	Unknown         int `yaml:"unknown"`
	Recover         int `yaml:"recover"`
}

func defaultWriteback() WritebackConfig {
	return WritebackConfig{Mode: "off", MaxAttempts: 3, MaxTagsPerSend: 16, CapabilityTTL: 10 * time.Minute,
		SendingTimeout: 5 * time.Minute, Interval: time.Minute, Batch: 16}
}

func defaultLifecycle() LifecycleConfig {
	return LifecycleConfig{Interval: 10 * time.Minute, BatchSize: 50, MaxBatches: 1, MaxChangeFraction: 0.5, MinMassSample: 4,
		Thresholds: LifecycleThresholds{Missing: 3, Changed: 2, DeletionPending: 2, Unknown: 3, Recover: 2}}
}

// usesS5 reports whether role r reads the writeback and lifecycle sections.
func (r Role) usesS5() bool { return r == RoleAPI || r == RoleWorkerMetadata }

// NeedsBooruForS5 reports whether the writeback or lifecycle settings need
// the Booru HTTP client (the api then loads it with AlsoRequire).
func (c *Config) NeedsBooruForS5() bool { return c.Writeback.Enabled() || c.Lifecycle.Enabled }

func (w WritebackConfig) validate() []error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	switch w.Mode {
	case "off", "dry_run", "export", "review", "guarded_auto":
	default:
		add("writeback.mode must be off, dry_run, export, review or guarded_auto")
	}
	if w.IsProduction() && w.Mode == "guarded_auto" {
		add("writeback.mode guarded_auto is refused while writeback.production is true")
	}
	if w.AllowUnguardedReviewedSend && (w.IsProduction() || w.Mode != "review") {
		add("writeback.allow_unguarded_reviewed_send needs mode review and production false")
	}
	if w.MaxAttempts < 1 || w.MaxAttempts > 10 {
		add("writeback.max_attempts must be between 1 and 10")
	}
	if w.MaxTagsPerSend < 1 || w.MaxTagsPerSend > 64 {
		add("writeback.max_tags_per_send must be between 1 and 64")
	}
	if w.CapabilityTTL < time.Minute || w.SendingTimeout < time.Minute {
		add("writeback.capability_ttl and writeback.sending_timeout must be at least 1m")
	}
	if w.Interval < 10*time.Second || w.Batch < 1 || w.Batch > 100 {
		add("writeback.interval must be at least 10s and writeback.batch between 1 and 100")
	}
	return errs
}

func (l LifecycleConfig) validate() []error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if l.Interval < time.Minute {
		add("lifecycle.interval must be at least 1m")
	}
	if l.BatchSize < 1 || l.BatchSize > 100 || l.MaxBatches < 1 || l.MaxBatches > 100 {
		add("lifecycle.batch_size and lifecycle.max_batches must be between 1 and 100")
	}
	if l.MaxChangeFraction <= 0 || l.MaxChangeFraction > 1 || l.MinMassSample < 1 {
		add("lifecycle.max_change_fraction must be in (0, 1] and lifecycle.min_mass_sample at least 1")
	}
	t := l.Thresholds
	if t.Missing < 2 || t.Unknown < 2 || t.DeletionPending < 2 {
		errs = append(errs, errors.New("lifecycle.thresholds missing, unknown and deletion_pending must be >= 2 (a single 404 never changes a status)"))
	}
	if t.Changed < 1 || t.Recover < 1 {
		add("lifecycle.thresholds changed and recover must be >= 1")
	}
	return errs
}
