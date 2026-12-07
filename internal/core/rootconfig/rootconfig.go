// Package rootconfig implements booeluo's version-2 root configuration
// contract (.booeluo-task/.../contracts/CONFIGURATION.md): the single
// user-editable entry point (root `booeluo.yaml`, optional sibling `.env`)
// that the deployment CLI and every operator command (plan, bootstrap, up,
// config, doctor) resolve the same way.
//
// This package is pure: it never opens a database or broker connection,
// never starts a container, and never probes a provider. It only loads,
// normalizes, validates and renders redacted diagnostics for the root
// configuration. Rendering a concrete Compose topology or per-role
// configuration from a validated RootConfig is a separate, later concern.
//
// RootConfig complements, and does not replace, the existing per-role
// configuration in package config: a RootConfig describes what an operator
// wants (desired infrastructure topology, server binding, optional
// AI/monitoring modules); package config describes how one role connects
// (concrete host/port/credentials). The deployment layer derives the
// latter from the former; this package does not merge the two schemas.
package rootconfig

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strings"
)

// Source describes the provenance of one effective setting: "default",
// "cli", "env:<NAME>", "dotenv:<NAME>" or "yaml:<path>" (dotted field path
// within the root document). See FieldSources and Load.
type Source string

// Provenance kinds. Source values of the "env"/"dotenv" kinds append
// ":<NAME>"; "yaml" appends ":<dotted.path>".
const (
	SourceDefault Source = "default"
	SourceCLI     Source = "cli"
)

// FieldSources is the provenance of every effective top-level scalar
// setting Load tracks, keyed by its dotted YAML path (e.g.
// "deployment.engine", "server.port"). It never contains secret values.
type FieldSources map[string]Source

// CurrentVersion is the only version this package accepts.
const CurrentVersion = 2

// RootConfig is the validated, normalized content of the root `booeluo.yaml`.
//
// Normalize anchors every relative path (StateDir, a provider's
// APIKeyFile) to the directory of the selected configuration file, not the
// process working directory (CFG06). Validate rejects an unnormalized
// value; call Normalize before Validate.
type RootConfig struct {
	// Version must be 2 (CurrentVersion). There is no implicit migration
	// from an unversioned or version-1 document; see MIG01-03 for the
	// explicit, separate conversion command this package does not
	// implement.
	Version int `yaml:"version"`

	Deployment DeploymentConfig `yaml:"deployment"`
	Server     ServerConfig     `yaml:"server"`
	Booru      BooruConfig      `yaml:"booru"`
	AI         AIConfig         `yaml:"ai"`
	Monitoring MonitoringConfig `yaml:"monitoring"`

	// sources is populated by Load; the zero value (a document built by
	// hand, e.g. in a test) has no provenance.
	sources FieldSources
	// dir is the directory Normalize anchored relative paths to.
	dir string
}

// Sources returns the provenance Load recorded for this configuration's
// effective top-level scalar settings. Nil if the value was not produced by
// Load (see FieldSources).
func (c *RootConfig) Sources() FieldSources {
	if c.sources == nil {
		return nil
	}
	out := make(FieldSources, len(c.sources))
	for k, v := range c.sources {
		out[k] = v
	}
	return out
}

// Engine selects the container engine used to render and run the
// deployment.
type Engine string

const (
	EngineAuto   Engine = "auto"
	EngineDocker Engine = "docker"
	EnginePodman Engine = "podman"
)

// Topology selects how a piece of infrastructure is provided.
type Topology string

const (
	// TopologyBundled: booeluo provisions and runs the resource itself.
	TopologyBundled Topology = "bundled"
	// TopologyExternal: an operator-managed, already-reachable resource;
	// booeluo never provisions or owns its lifecycle.
	TopologyExternal Topology = "external"
	// TopologyShared (postgres.booru only): the same PostgreSQL server as
	// Processing, in a separate database/schema with its own credentials.
	TopologyShared Topology = "shared"
)

// DeploymentConfig is the desired deployment topology (CONFIGURATION.md
// "Desired infrastructure vs connection configuration"). It never holds a
// concrete connection (host, port, credentials): those remain in the
// existing per-role sections the deployment layer renders.
type DeploymentConfig struct {
	Engine  Engine `yaml:"engine"`
	Project string `yaml:"project"`
	// StateDir holds generated config, secrets and installation state
	// (default "./.booeluo", anchored by Normalize). It is never a second,
	// higher-priority configuration source; see CONFIGURATION.md "Load and
	// precedence".
	StateDir string `yaml:"state_dir"`

	Postgres PostgresTopology `yaml:"postgres"`
	// NATS selects bundled|external for the message broker.
	NATS Topology `yaml:"nats"`
	// Booru selects bundled|external for the Moebooru process (not its
	// database; see Postgres.Booru).
	Booru Topology `yaml:"booru"`

	Provisioning ProvisioningConfig `yaml:"provisioning"`
}

// PostgresTopology is the desired topology of the two logical databases.
// Processing and Booru are always separate databases/schemas with
// separate credentials, even when Booru is "shared" (same server only).
type PostgresTopology struct {
	Processing Topology `yaml:"processing"`
	Booru      Topology `yaml:"booru"`
}

// ProvisioningMode selects how a database/role/schema is prepared.
type ProvisioningMode string

const (
	// ModeVerify checks that the required database/role/schema already
	// exist and is reachable; it never issues CREATE/ALTER. The default
	// for external infrastructure.
	ModeVerify ProvisioningMode = "verify"
	// ModeManaged generates and applies bounded admin/migrator/runtime
	// credentials and schema objects. The default for fresh bundled
	// infrastructure; requires explicit admin credentials for external
	// infrastructure.
	ModeManaged ProvisioningMode = "managed"
)

// ProvisioningConfig configures how each logical database is prepared.
// Provisioning credentials are scoped to the one-shot preparation step and
// never become a role's runtime credentials (REPO-BASELINE / PLAN W1).
type ProvisioningConfig struct {
	Processing ProvisioningTarget `yaml:"processing"`
	Booru      ProvisioningTarget `yaml:"booru"`
}

// ProvisioningTarget is the provisioning policy of one logical database.
// AdminPasswordEnv names an environment variable (resolved at the explicit
// provisioning step, never logged, never written to generated state); it
// is not a direct value because an admin credential must never appear in
// YAML (CONFIGURATION.md section 5).
type ProvisioningTarget struct {
	Mode             ProvisioningMode `yaml:"mode"`
	AdminUser        string           `yaml:"admin_user"`
	AdminPasswordEnv string           `yaml:"admin_password_env"`
}

// ServerConfig is the host-facing UI/API binding (distinct from the
// internal api.listen_address of package config).
type ServerConfig struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

// BooruConfig is the top-level Booru module switch. Disabling it is not
// supported by this task's default install (the goal in OPENCODE_PROMPT.md
// requires permanent Booru-backed storage); Validate rejects Enabled=false
// until a documented Booru-less mode exists.
type BooruConfig struct {
	Enabled bool `yaml:"enabled"`
}

// MonitoringConfig is the optional observability module switch (off by
// default; PLAN.md W1 scope boundary excludes implementing the monitoring
// stack itself).
type MonitoringConfig struct {
	Enabled bool `yaml:"enabled"`
}

// AIConfig is the version-2 AI module switch and provider registry
// (CONFIGURATION.md section 5). Default AI off, per OPENCODE_PROMPT.md
// section 4.7; enabling it does not implicitly authorize any paid call.
type AIConfig struct {
	Enabled bool `yaml:"enabled"`
	// Providers is keyed by an operator-chosen provider ID (ProviderIDPattern).
	Providers map[string]AIProviderConfig `yaml:"providers"`
}

// AuthMode selects how a provider connection authenticates.
type AuthMode string

const (
	// AuthDefault requires exactly one of APIKeyEnv/APIKeyFile.
	AuthDefault AuthMode = ""
	// AuthNone is an explicit, auditable opt-in for an unauthenticated
	// self-hosted provider; it must not be inferred from an absent key
	// (CONFIGURATION.md section 5).
	AuthNone AuthMode = "none"
)

// AIProviderConfig is one provider connection reference. It stores a
// reference to a secret (an environment variable name or a file path),
// never a credential value; see ResolveProviderSecret.
type AIProviderConfig struct {
	// Auth selects AuthDefault (the normal authenticated case) or
	// AuthNone (explicit unauthenticated opt-in).
	Auth AuthMode `yaml:"auth"`
	// APIKeyEnv names an environment variable holding the key. Resolved
	// through the same process-env-over-dotenv overlay as every other
	// recognized override (CONFIGURATION.md section 5), not BOOELUO_*
	// prefixed: the variable name is operator-chosen.
	APIKeyEnv string `yaml:"api_key_env"`
	// APIKeyFile is a path to a file holding the key (anchored by
	// Normalize). No fallback if unreadable or empty.
	APIKeyFile string `yaml:"api_key_file"`
}

// ProviderIDPattern is the allowed form of an ai.providers map key.
var ProviderIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// ProjectNamePattern is the allowed form of deployment.project: a Compose
// project name (lowercase, starts with a letter or digit).
var ProjectNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// Defaults returns the baseline RootConfig applied before the YAML
// document (CONFIGURATION.md section 1 example). Defaults carry no
// secrets and describe the smallest usable local install: bundled
// everything, AI and monitoring off.
func Defaults() RootConfig {
	return RootConfig{
		Version: CurrentVersion,
		Deployment: DeploymentConfig{
			Engine:   EngineAuto,
			Project:  "booeluo",
			StateDir: "./.booeluo",
			Postgres: PostgresTopology{Processing: TopologyBundled, Booru: TopologyShared},
			NATS:     TopologyBundled,
			Booru:    TopologyBundled,
			Provisioning: ProvisioningConfig{
				Processing: ProvisioningTarget{Mode: ModeManaged},
				Booru:      ProvisioningTarget{Mode: ModeManaged},
			},
		},
		Server:     ServerConfig{Host: "127.0.0.1", Port: 8080},
		Booru:      BooruConfig{Enabled: true},
		AI:         AIConfig{Enabled: false},
		Monitoring: MonitoringConfig{Enabled: false},
	}
}

// Normalize anchors every relative path to dir (the directory of the
// selected configuration file; CFG06: "Paths anchored to selected config",
// independent of the process working directory) and records dir so a later
// caller (e.g. ResolveProviderSecret) can anchor further paths the same
// way. It is idempotent: calling it twice with the same dir does not
// change an already-absolute path. Call before Validate.
func (c *RootConfig) Normalize(dir string) {
	c.dir = dir
	c.Deployment.StateDir = anchor(dir, c.Deployment.StateDir)
	for id, p := range c.AI.Providers {
		p.APIKeyFile = anchor(dir, p.APIKeyFile)
		c.AI.Providers[id] = p
	}
}

// Dir returns the directory Normalize anchored relative paths to (empty if
// Normalize was never called).
func (c *RootConfig) Dir() string { return c.dir }

func anchor(dir, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

// Validate checks every field and returns all problems joined together
// (fmt-wrapped, no secret value ever included). Call after Normalize.
func (c *RootConfig) Validate() error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if c.Version != CurrentVersion {
		add("version %d must be %d; convert an older document explicitly (see migration docs), do not edit this field by hand", c.Version, CurrentVersion)
	}

	d := c.Deployment
	switch d.Engine {
	case EngineAuto, EngineDocker, EnginePodman:
	default:
		add("deployment.engine %q must be one of auto, docker, podman", d.Engine)
	}
	if !ProjectNamePattern.MatchString(d.Project) {
		add("deployment.project %q must match %s", d.Project, ProjectNamePattern)
	}
	if strings.TrimSpace(d.StateDir) == "" {
		add("deployment.state_dir is required")
	} else if strings.ContainsAny(d.StateDir, "\x00\n\r") {
		add("deployment.state_dir must be a single path")
	}
	switch d.Postgres.Processing {
	case TopologyBundled, TopologyExternal:
	default:
		add("deployment.postgres.processing %q must be one of bundled, external", d.Postgres.Processing)
	}
	switch d.Postgres.Booru {
	case TopologyShared, TopologyBundled, TopologyExternal:
	default:
		add("deployment.postgres.booru %q must be one of shared, bundled, external", d.Postgres.Booru)
	}
	if d.Postgres.Booru == TopologyShared && d.Postgres.Processing == TopologyExternal {
		add("deployment.postgres.booru shared requires deployment.postgres.processing bundled (there is no bundled server to share)")
	}
	switch d.NATS {
	case TopologyBundled, TopologyExternal:
	default:
		add("deployment.nats %q must be one of bundled, external", d.NATS)
	}
	switch d.Booru {
	case TopologyBundled, TopologyExternal:
	default:
		add("deployment.booru %q must be one of bundled, external", d.Booru)
	}
	if d.Booru == TopologyExternal && d.Postgres.Booru == TopologyShared {
		add("deployment.postgres.booru cannot be shared when deployment.booru is external: an external Booru does not use this install's bundled server")
	}

	errs = append(errs, validateProvisioning("deployment.provisioning.processing", d.Provisioning.Processing, d.Postgres.Processing)...)
	errs = append(errs, validateProvisioning("deployment.provisioning.booru", d.Provisioning.Booru, d.Postgres.Booru)...)

	if host := c.Server.Host; net.ParseIP(host) == nil {
		if err := validHostname(host); err != nil {
			add("server.host %q must be an IP address or host name: %w", host, err)
		}
	}
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		add("server.port %d must be between 1 and 65535", c.Server.Port)
	}

	if !c.Booru.Enabled {
		add("booru.enabled false is not supported: permanent Booru-backed storage is this install's required default")
	}

	errs = append(errs, c.AI.validate()...)

	return errors.Join(errs...)
}

func validateProvisioning(path string, t ProvisioningTarget, topo Topology) []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	switch t.Mode {
	case ModeVerify, ModeManaged:
	default:
		add("%s.mode %q must be verify or managed", path, t.Mode)
		return errs
	}
	switch {
	case t.Mode == ModeManaged && topo == TopologyExternal:
		if t.AdminUser == "" || t.AdminPasswordEnv == "" {
			add("%s: managed provisioning of external infrastructure requires admin_user and admin_password_env", path)
		}
	case t.Mode == ModeManaged:
		// Fresh bundled infrastructure: admin credentials are generated,
		// not configured; an operator-supplied admin_user/password_env
		// here would silently be ignored, so reject it instead.
		if t.AdminUser != "" || t.AdminPasswordEnv != "" {
			add("%s: admin_user/admin_password_env are only used for managed provisioning of external infrastructure", path)
		}
	case t.Mode == ModeVerify:
		if t.AdminUser != "" || t.AdminPasswordEnv != "" {
			add("%s: verify mode never issues CREATE/ALTER and must not configure admin credentials", path)
		}
	}
	return errs
}

func (a AIConfig) validate() []error {
	var errs []error
	add := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	for id, p := range a.Providers {
		if !ProviderIDPattern.MatchString(id) {
			add("ai.providers key %q must match %s", id, ProviderIDPattern)
		}
		path := fmt.Sprintf("ai.providers.%s", id)
		switch p.Auth {
		case AuthDefault:
			switch {
			case p.APIKeyEnv != "" && p.APIKeyFile != "":
				add("%s: exactly one of api_key_env or api_key_file must be set, not both", path)
			case p.APIKeyEnv == "" && p.APIKeyFile == "":
				add("%s: api_key_env or api_key_file is required unless auth: none is explicitly set", path)
			}
		case AuthNone:
			if p.APIKeyEnv != "" || p.APIKeyFile != "" {
				add("%s: auth: none must not also set api_key_env or api_key_file", path)
			}
		default:
			add("%s.auth %q must be unset or none", path, p.Auth)
		}
		if p.APIKeyFile != "" && strings.ContainsAny(p.APIKeyFile, "\x00\n\r") {
			add("%s.api_key_file must be a single path", path)
		}
	}
	return errs
}

// ConflictsWithLegacyProviders reports a non-nil error naming both paths
// when legacyProvidersConfigFile (the effective
// providers.config_file/BOOELUO_PROVIDERS_CONFIG_FILE of a per-role
// configuration being adopted) is non-empty while this configuration's AI
// section is authoritative (enabled, or at least one provider declared).
// CONFIGURATION.md section 3: "never use... silent merge" of the old and
// new AI configuration models.
func (c *RootConfig) ConflictsWithLegacyProviders(legacyProvidersConfigFile string) error {
	if legacyProvidersConfigFile == "" {
		return nil
	}
	if !c.AI.Enabled && len(c.AI.Providers) == 0 {
		return nil
	}
	return fmt.Errorf("conflicting AI configuration: legacy providers.config_file %q and version-2 ai.* are both set; "+
		"convert the legacy file explicitly and remove one of the two", legacyProvidersConfigFile)
}

func validHostname(host string) error {
	if host == "" {
		return fmt.Errorf("must not be empty")
	}
	if host == "localhost" {
		return nil
	}
	if len(host) > 253 || strings.ContainsAny(host, " /\\?#@:\x00\n\r") {
		return fmt.Errorf("must be a bare host name")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return fmt.Errorf("must be a bare host name")
		}
	}
	return nil
}
