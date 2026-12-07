package config

// S2 security-image block (lead merge note: additive; new sections
// `security` and `attributes`, new role worker-attributes).

import (
	"errors"
	"fmt"
	"time"
)

// SecurityConfig configures the upload security gate (roles
// worker-ingestion, which gates every upload before the Booru, and
// worker-attributes, which uses only the decoder bounds).
type SecurityConfig struct {
	// ClamAV is the clamd service (scanner).
	ClamAV ClamAVConfig `yaml:"clamav"`
	// Content limits (structural walk and decode). max_bytes and
	// max_pixels default to the upload defaults (16 MiB, 16,777,216 px).
	MaxBytes         int64 `yaml:"max_bytes"`
	MaxPixels        int64 `yaml:"max_pixels"`
	MaxDimension     int   `yaml:"max_dimension"`
	MaxFrames        int   `yaml:"max_frames"`
	MaxMetadataBytes int64 `yaml:"max_metadata_bytes"`
	// MaxSignatureAge blocks clearance when the scanner's signatures are
	// older (provisional default 72h).
	MaxSignatureAge time.Duration `yaml:"max_signature_age"`
	// VerdictReuse lets a later attempt reuse a passed verdict for the same
	// bytes, policy and validator (0 disables reuse).
	VerdictReuse time.Duration `yaml:"verdict_reuse"`
	// PreviewMaxSide is the long side of the safe preview (0: none).
	PreviewMaxSide int `yaml:"preview_max_side"`
	// Decoder bounds the isolated decode child process.
	Decoder DecoderConfig `yaml:"decoder"`
}

// ClamAVConfig is the clamd endpoint. The upload limit must not exceed
// stream_max_bytes, which must not exceed clamd's StreamMaxLength (clamd
// must also run with AlertExceedsMax yes).
type ClamAVConfig struct {
	Network        string        `yaml:"network"`
	Address        string        `yaml:"address"`
	ConnectTimeout time.Duration `yaml:"connect_timeout"`
	ScanTimeout    time.Duration `yaml:"scan_timeout"`
	StreamMaxBytes int64         `yaml:"stream_max_bytes"`
}

// DecoderConfig bounds the isolated decoder child (imagebox).
type DecoderConfig struct {
	Timeout     time.Duration `yaml:"timeout"`
	MemoryBytes int64         `yaml:"memory_bytes"`
	CPUSeconds  int           `yaml:"cpu_seconds"`
	Concurrency int           `yaml:"concurrency"`
	// Isolation is required, best_effort or off (namespaces).
	Isolation string `yaml:"isolation"`
}

func defaultSecurity() SecurityConfig {
	return SecurityConfig{
		// Default: a clamd on loopback (no scanner there: every upload stays
		// blocked, never sent).
		ClamAV: ClamAVConfig{Network: "tcp", Address: "127.0.0.1:3310", ConnectTimeout: 5 * time.Second, ScanTimeout: time.Minute,
			StreamMaxBytes: 32 << 20},
		MaxBytes: 16 << 20, MaxPixels: 16 << 20, MaxDimension: 16384, MaxFrames: 1, MaxMetadataBytes: 1 << 20,
		MaxSignatureAge: 72 * time.Hour, VerdictReuse: 24 * time.Hour, PreviewMaxSide: 512,
		Decoder: DecoderConfig{Timeout: 30 * time.Second, MemoryBytes: 3 << 30, CPUSeconds: 30, Concurrency: 2,
			Isolation: "best_effort"},
	}
}

func (d DecoderConfig) validate() []error {
	var errs []error
	if d.Timeout < time.Second || d.Timeout > 10*time.Minute {
		errs = append(errs, errors.New("security.decoder.timeout must be between 1s and 10m"))
	}
	if d.MemoryBytes < 256<<20 || d.MemoryBytes > 64<<30 {
		errs = append(errs, errors.New("security.decoder.memory_bytes must be between 256 MiB and 64 GiB"))
	}
	if d.CPUSeconds < 1 || d.CPUSeconds > 600 {
		errs = append(errs, errors.New("security.decoder.cpu_seconds must be between 1 and 600"))
	}
	if d.Concurrency < 1 || d.Concurrency > 64 {
		errs = append(errs, errors.New("security.decoder.concurrency must be between 1 and 64"))
	}
	switch d.Isolation {
	case "required", "best_effort", "off":
	default:
		errs = append(errs, errors.New("security.decoder.isolation must be required, best_effort or off"))
	}
	return errs
}

// validateLimits checks the content limits (both roles).
func (c SecurityConfig) validateLimits() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	if c.MaxBytes < 1024 || c.MaxBytes > 1<<30 {
		add("security.max_bytes %d must be between 1 KiB and 1 GiB", c.MaxBytes)
	}
	if c.MaxPixels < 1 || c.MaxPixels > 1<<30 {
		add("security.max_pixels %d must be between 1 and 2^30", c.MaxPixels)
	}
	if c.MaxDimension < 1 || c.MaxDimension > 65535 {
		add("security.max_dimension %d must be between 1 and 65535", c.MaxDimension)
	}
	if c.MaxFrames != 1 {
		add("security.max_frames must be 1 (animation is not supported for analysis)")
	}
	if c.MaxMetadataBytes < 0 || c.MaxMetadataBytes > 16<<20 {
		add("security.max_metadata_bytes %d must be between 0 and 16 MiB", c.MaxMetadataBytes)
	}
	// A 16-bit RGBA working copy plus its oriented copy must fit the child.
	if c.MaxPixels > 0 && c.Decoder.MemoryBytes > 0 && c.MaxPixels*8*3 > c.Decoder.MemoryBytes {
		add("security.decoder.memory_bytes %d is too small for security.max_pixels %d (needs about 24 bytes per pixel)",
			c.Decoder.MemoryBytes, c.MaxPixels)
	}
	return append(errs, c.Decoder.validate()...)
}

// validateGate checks the whole section for worker-ingestion.
func (c SecurityConfig) validateGate() []error {
	errs := c.validateLimits()
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	a := c.ClamAV
	if a.Network != "tcp" && a.Network != "unix" {
		add("security.clamav.network must be tcp or unix")
	}
	if a.Address == "" {
		add("security.clamav.address is required: worker-ingestion never sends an unscanned upload")
	}
	if a.ConnectTimeout <= 0 || a.ConnectTimeout > time.Minute || a.ScanTimeout < time.Second || a.ScanTimeout > 10*time.Minute {
		add("security.clamav.connect_timeout must be 0..1m and scan_timeout 1s..10m")
	}
	if a.StreamMaxBytes < c.MaxBytes {
		add("security.clamav.stream_max_bytes %d must be at least security.max_bytes %d (the scanner must see every byte)",
			a.StreamMaxBytes, c.MaxBytes)
	}
	if c.MaxSignatureAge < time.Hour || c.MaxSignatureAge > 30*24*time.Hour {
		add("security.max_signature_age must be between 1h and 720h")
	}
	if c.VerdictReuse < 0 || c.VerdictReuse > 7*24*time.Hour {
		add("security.verdict_reuse must be between 0 and 168h")
	}
	if c.PreviewMaxSide < 0 || c.PreviewMaxSide > 2048 {
		add("security.preview_max_side must be between 0 and 2048")
	}
	return errs
}

// securityCrossRoleErrors: the gate's byte limit must cover what the api
// accepts (one file configuring both roles); otherwise accepted uploads
// would all be rejected as too large.
func securityCrossRoleErrors(c *Config) []error {
	if c.Role != RoleAPI && c.Role != RoleWorkerIngestion {
		return nil
	}
	if u := c.API.Uploads; u.Enabled && c.Security.MaxBytes > 0 && u.MaxBytes > c.Security.MaxBytes {
		return []error{fmt.Errorf("api.uploads.max_bytes %d exceeds security.max_bytes %d: accepted uploads could never clear the gate",
			u.MaxBytes, c.Security.MaxBytes)}
	}
	return nil
}

// --- attributes (worker-attributes) -----------------------------------------------

// AttributesConfig configures the worker-attributes role: objective image
// attributes measured from the verified stored revision (read back through
// the Booru API) in the isolated decoder, plus preprocessing derivatives.
type AttributesConfig struct {
	// Postgres optionally overrides the top-level postgres baseline.
	Postgres PostgresOverride `yaml:"postgres"`
	// Worker holds the shared worker runtime settings (fixture_root and
	// staging_root unused; max_input_bytes bounds the stored original read
	// back from the Booru).
	Worker WorkerConfig `yaml:"worker"`
	// ArtifactRoot is the Processing-owned directory for derivative bytes
	// (empty: derivatives are not produced).
	ArtifactRoot string `yaml:"artifact_root"`
}

func defaultAttributes() AttributesConfig {
	return AttributesConfig{Worker: WorkerConfig{
		Concurrency: 1, LeaseDuration: 30 * time.Second, RenewInterval: 10 * time.Second,
		HandlerTimeout: 3 * time.Minute, StoreTimeout: 5 * time.Second, FetchMaxWait: 10 * time.Second,
		NakDelay: 5 * time.Second, DrainDeadline: 15 * time.Second,
		RetryBackoffBase: 10 * time.Second, RetryBackoffMax: 5 * time.Minute, MaxInputBytes: 64 << 20,
	}}
}

func (c *Config) validateAttributes() []error {
	var errs []error
	w := c.Attributes.Worker
	w.FixtureRoot, w.StagingRoot = DefaultWorkerFixtureRoot, ""
	for _, err := range w.validate() {
		errs = append(errs, fmt.Errorf("attributes.%v", err))
	}
	if w.DrainDeadline > 0 && w.StoreTimeout > 0 && c.Shutdown.Timeout <= w.DrainDeadline+2*w.StoreTimeout {
		errs = append(errs, fmt.Errorf("shutdown.timeout %s must exceed attributes.worker.drain_deadline + 2 x attributes.worker.store_timeout",
			c.Shutdown.Timeout))
	}
	if rt := c.Booru.HTTP.RequestTimeout; c.Booru.Enabled && rt > 0 && w.HandlerTimeout <= rt+c.Security.Decoder.Timeout*2+2*w.StoreTimeout {
		errs = append(errs, fmt.Errorf("attributes.worker.handler_timeout %s must exceed booru.http.request_timeout + 2 x security.decoder.timeout + 2 x store_timeout",
			w.HandlerTimeout))
	}
	return append(errs, c.Security.validateLimits()...)
}
