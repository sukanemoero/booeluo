package rootconfig

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/sukanemoero/booeluo/internal/core/dotenv"
)

// EnvPrefix is the prefix of every recognized environment/dotenv override
// this package reads (the same BOOELUO_* namespace as package config).
const EnvPrefix = "BOOELUO_"

// Environment variable names of the typed deployment overrides
// (CONFIGURATION.md "typed deployment overrides for engine/project/server
// binding and infrastructure choices"). Each is also a recognized dotenv
// key (section 3: "the same Go resolver").
const (
	EnvConfigPath = EnvPrefix + "CONFIG"
	EnvEngine     = EnvPrefix + "DEPLOY_ENGINE"
	EnvProject    = EnvPrefix + "DEPLOY_PROJECT"
	EnvStateDir   = EnvPrefix + "DEPLOY_STATE_DIR"
	EnvServerHost = EnvPrefix + "SERVER_HOST"
	EnvServerPort = EnvPrefix + "SERVER_PORT"
)

// DefaultConfigName is the root configuration file name an operator edits.
const DefaultConfigName = "booeluo.yaml"

// DefaultEnvName is the optional dotenv file name beside the selected
// configuration.
const DefaultEnvName = ".env"

// maxConfigFileBytes bounds the root configuration file (CFG05: bounded
// safe failure on a huge file).
const maxConfigFileBytes = 1 << 20

// CLIOverrides holds explicit command-line values of the typed deployment
// settings (CONFIGURATION.md section 3: "not a generic arbitrary --set").
// A nil field means the flag was not given.
type CLIOverrides struct {
	Engine     *string
	Project    *string
	StateDir   *string
	ServerHost *string
	ServerPort *int
}

// LoadOptions controls Load. Zero-valued function fields default to the
// process environment and file system.
type LoadOptions struct {
	// ConfigPath is an explicit configuration path (--config / Make
	// CONFIG). Empty means "not given on the command line": Load falls
	// back to BOOELUO_CONFIG, then DefaultConfigName, per
	// ResolveConfigPath.
	ConfigPath string
	// EnvFilePath is an explicit dotenv path (--env-file / Make
	// ENV_FILE). Empty means Load looks for DefaultEnvName beside the
	// selected configuration file and treats it as optional; a path
	// given here must exist.
	EnvFilePath string
	// CLI holds the typed deployment overrides.
	CLI CLIOverrides

	// LookupEnv defaults to os.LookupEnv.
	LookupEnv func(string) (string, bool)
	// ReadFile reads the configuration and dotenv files. Defaults to a
	// bounded regular-file reader.
	ReadFile func(string) ([]byte, error)
}

// ResolveConfigPath selects the root configuration path: an explicit CLI
// value, else the BOOELUO_CONFIG process environment variable, else
// DefaultConfigName (CONFIGURATION.md section 3). An explicitly set but
// empty environment variable is an error.
func ResolveConfigPath(cli string, lookupEnv func(string) (string, bool)) (string, error) {
	if cli != "" {
		return cli, nil
	}
	if lookupEnv != nil {
		if v, ok := lookupEnv(EnvConfigPath); ok {
			if v == "" {
				return "", fmt.Errorf("%s is set but empty", EnvConfigPath)
			}
			return v, nil
		}
	}
	return DefaultConfigName, nil
}

// readFileLimited reads a regular file of at most maxConfigFileBytes.
func readFileLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxConfigFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxConfigFileBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, maxConfigFileBytes)
	}
	return b, nil
}

// Load selects the configuration and optional dotenv file, decodes the new
// version-2 top-level sections (version, deployment, server, ai,
// monitoring; booru.enabled is read for convenience only), applies the
// documented precedence (CLI > process environment > dotenv > YAML >
// default) to the typed deployment overrides, normalizes relative paths
// against the configuration file's directory, and validates the result.
//
// Load does not decode or validate the existing per-role sections
// (postgres, api, nats, providers, ...); those keys are present in the
// same file but are ignored here and remain owned by package config. A
// top-level key unknown to both this package and package config is
// therefore not yet rejected by either loader on its own; full
// whole-document strictness requires embedding these fields directly into
// config.Config (see the package doc and the task's final report for this
// known, explicitly scoped limitation of this increment).
func Load(opts LoadOptions) (*RootConfig, error) {
	if opts.LookupEnv == nil {
		opts.LookupEnv = os.LookupEnv
	}
	if opts.ReadFile == nil {
		opts.ReadFile = readFileLimited
	}

	path, err := ResolveConfigPath(opts.ConfigPath, opts.LookupEnv)
	if err != nil {
		return nil, fmt.Errorf("rootconfig: %w", err)
	}
	raw, err := opts.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("rootconfig: read %s: %w", path, err)
	}
	if len(raw) > maxConfigFileBytes {
		return nil, fmt.Errorf("rootconfig: %s exceeds %d bytes", path, maxConfigFileBytes)
	}

	dir := filepath.Dir(path)
	envPath := opts.EnvFilePath
	envExplicit := envPath != ""
	if !envExplicit {
		envPath = filepath.Join(dir, DefaultEnvName)
	}
	dotenvVals, err := loadDotenv(opts.ReadFile, envPath, envExplicit)
	if err != nil {
		return nil, fmt.Errorf("rootconfig: %w", err)
	}

	doc, err := decodeTop(raw)
	if err != nil {
		return nil, fmt.Errorf("rootconfig: parse %s: %w", path, err)
	}

	cfg := Defaults()
	sources := FieldSources{}
	if err := doc.apply(&cfg, sources); err != nil {
		return nil, fmt.Errorf("rootconfig: parse %s: %w", path, err)
	}

	if err := applyOverrides(&cfg, sources, opts.CLI, opts.LookupEnv, dotenvVals, doc); err != nil {
		return nil, fmt.Errorf("rootconfig: %w", err)
	}

	cfg.Normalize(dir)
	cfg.sources = sources
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("rootconfig: invalid configuration:\n%w", err)
	}
	return &cfg, nil
}

// loadDotenv parses the optional dotenv file. An explicitly selected
// missing file fails; an absent default file is fine (CONFIGURATION.md
// section 3).
func loadDotenv(readFile func(string) ([]byte, error), path string, explicit bool) (map[string]string, error) {
	raw, err := readFile(path)
	if err != nil {
		if !explicit && errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		// A fake ReadFile in tests may return fs.ErrNotExist-wrapping
		// errors that are not os.ErrNotExist; treat any read failure of
		// the default (non-explicit) path as "absent" the same way,
		// since this package never distinguishes stat reasons for an
		// optional file.
		if !explicit {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	v, err := dotenv.Parse(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return v, nil
}

// topDoc holds the raw nodes of the top-level keys this package owns, plus
// a presence probe (map[string]any) of each sub-section so Source can
// distinguish an explicit YAML value from an unset one even when it equals
// the default.
type topDoc struct {
	raw struct {
		Version    *int      `yaml:"version"`
		Deployment yaml.Node `yaml:"deployment"`
		Server     yaml.Node `yaml:"server"`
		Booru      struct {
			Enabled *bool `yaml:"enabled"`
		} `yaml:"booru"`
		AI         yaml.Node `yaml:"ai"`
		Monitoring yaml.Node `yaml:"monitoring"`
	}
	deployment struct {
		Engine       string             `yaml:"engine"`
		Project      string             `yaml:"project"`
		StateDir     string             `yaml:"state_dir"`
		Postgres     PostgresTopology   `yaml:"postgres"`
		NATS         Topology           `yaml:"nats"`
		Booru        Topology           `yaml:"booru"`
		Provisioning ProvisioningConfig `yaml:"provisioning"`
	}
	deploymentPresent map[string]bool
	server            struct {
		Host string `yaml:"host"`
		Port *int   `yaml:"port"`
	}
	serverPresent map[string]bool
	ai            AIConfig
	aiPresent     bool
	monitoring    struct {
		Enabled bool `yaml:"enabled"`
	}
	monitoringPresent bool
}

// decodeTop decodes the top-level keys this package owns from raw,
// rejecting malformed YAML, multiple documents, and an unknown key within
// deployment/server/ai/monitoring (but not within sibling sections such as
// postgres/api/booru, which this package does not model; see Load's doc
// comment).
func decodeTop(raw []byte) (*topDoc, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, errors.New("file is empty")
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var d topDoc
	if err := dec.Decode(&d.raw); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("multiple YAML documents are not allowed")
	}

	if err := decodeStrictNode(d.raw.Deployment, &d.deployment); err != nil {
		return nil, fmt.Errorf("deployment: %w", err)
	}
	d.deploymentPresent = presentKeys(d.raw.Deployment)
	if err := decodeStrictNode(d.raw.Server, &d.server); err != nil {
		return nil, fmt.Errorf("server: %w", err)
	}
	d.serverPresent = presentKeys(d.raw.Server)
	if !d.raw.AI.IsZero() {
		if err := decodeStrictNode(d.raw.AI, &d.ai); err != nil {
			return nil, fmt.Errorf("ai: %w", err)
		}
		d.aiPresent = true
	}
	if !d.raw.Monitoring.IsZero() {
		if err := decodeStrictNode(d.raw.Monitoring, &d.monitoring); err != nil {
			return nil, fmt.Errorf("monitoring: %w", err)
		}
		d.monitoringPresent = true
	}
	return &d, nil
}

// decodeStrictNode re-encodes node and strictly decodes it into out,
// rejecting a key out does not declare. A zero node (section absent) is a
// no-op.
func decodeStrictNode(node yaml.Node, out any) error {
	if node.IsZero() {
		return nil
	}
	b, err := yaml.Marshal(&node)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	return dec.Decode(out)
}

// presentKeys returns the top-level mapping keys of node (empty/zero for
// an absent or non-mapping node).
func presentKeys(node yaml.Node) map[string]bool {
	out := map[string]bool{}
	if node.IsZero() || node.Kind != yaml.MappingNode {
		return out
	}
	for i := 0; i < len(node.Content); i += 2 {
		out[node.Content[i].Value] = true
	}
	return out
}

// apply fills cfg's non-overridable structural fields (those with no
// typed CLI/env/dotenv override: version, deployment.postgres,
// deployment.nats, deployment.booru, deployment.provisioning,
// ai.providers, monitoring.enabled, booru.enabled) and records their
// provenance. The five typed overridable scalars (deployment.engine,
// .project, .state_dir, server.host, server.port) are left for
// applyOverrides, which also sees the CLI/env/dotenv candidates.
func (d *topDoc) apply(cfg *RootConfig, sources FieldSources) error {
	if d.raw.Version != nil {
		cfg.Version = *d.raw.Version
		sources["version"] = "yaml:version"
	}
	if d.deploymentPresent["postgres"] {
		cfg.Deployment.Postgres = d.deployment.Postgres
	}
	if d.deploymentPresent["nats"] {
		cfg.Deployment.NATS = d.deployment.NATS
		sources["deployment.nats"] = "yaml:deployment.nats"
	}
	if d.deploymentPresent["booru"] {
		cfg.Deployment.Booru = d.deployment.Booru
		sources["deployment.booru"] = "yaml:deployment.booru"
	}
	if d.deploymentPresent["provisioning"] {
		cfg.Deployment.Provisioning = d.deployment.Provisioning
	}
	if d.aiPresent {
		cfg.AI = d.ai
	}
	if d.monitoringPresent {
		cfg.Monitoring.Enabled = d.monitoring.Enabled
		sources["monitoring.enabled"] = "yaml:monitoring.enabled"
	}
	if d.raw.Booru.Enabled != nil {
		cfg.Booru.Enabled = *d.raw.Booru.Enabled
	}
	return nil
}

// scalarCandidate is one precedence level of a typed scalar override.
type scalarCandidate struct {
	present bool
	value   string
	source  Source
}

func cliCandidate(v *string) scalarCandidate {
	if v == nil {
		return scalarCandidate{}
	}
	return scalarCandidate{present: true, value: *v, source: SourceCLI}
}

func envCandidate(name string, lookup func(string) (string, bool)) (scalarCandidate, error) {
	if lookup == nil {
		return scalarCandidate{}, nil
	}
	v, ok := lookup(name)
	if !ok {
		return scalarCandidate{}, nil
	}
	if v == "" {
		return scalarCandidate{}, fmt.Errorf("%s is set but empty", name)
	}
	return scalarCandidate{present: true, value: v, source: Source("env:" + name)}, nil
}

func dotenvCandidate(name string, vals map[string]string) (scalarCandidate, error) {
	v, ok := vals[name]
	if !ok {
		return scalarCandidate{}, nil
	}
	if v == "" {
		return scalarCandidate{}, fmt.Errorf("%s is set but empty in the dotenv file", name)
	}
	return scalarCandidate{present: true, value: v, source: Source("dotenv:" + name)}, nil
}

// resolveScalar picks the highest-precedence present candidate, in the
// order CLI, env, dotenv, yaml, default.
func resolveScalar(name string, cli, env, dotenvC scalarCandidate, yamlVal *string, yamlPath, def string) (string, Source) {
	for _, c := range []scalarCandidate{cli, env, dotenvC} {
		if c.present {
			return c.value, c.source
		}
	}
	if yamlVal != nil {
		return *yamlVal, Source("yaml:" + yamlPath)
	}
	return def, SourceDefault
}

// applyOverrides resolves the five typed scalar overrides (deployment.engine,
// deployment.project, deployment.state_dir, server.host, server.port) with
// precedence CLI > process environment > dotenv > YAML > default, and
// records each one's provenance.
func applyOverrides(cfg *RootConfig, sources FieldSources, cli CLIOverrides, lookup func(string) (string, bool),
	dotenvVals map[string]string, d *topDoc) error {
	defaults := Defaults()
	var errs []error

	resolveStr := func(name, envName string, cliVal *string, present bool, yamlVal, def string) (string, Source) {
		env, err := envCandidate(envName, lookup)
		if err != nil {
			errs = append(errs, err)
		}
		dc, err := dotenvCandidate(envName, dotenvVals)
		if err != nil {
			errs = append(errs, err)
		}
		var yp *string
		if present {
			yp = &yamlVal
		}
		return resolveScalar(name, cliCandidate(cliVal), env, dc, yp, name, def)
	}

	v, src := resolveStr("deployment.engine", EnvEngine, cli.Engine, d.deploymentPresent["engine"],
		d.deployment.Engine, string(defaults.Deployment.Engine))
	cfg.Deployment.Engine, sources["deployment.engine"] = Engine(v), src

	v, src = resolveStr("deployment.project", EnvProject, cli.Project, d.deploymentPresent["project"],
		d.deployment.Project, defaults.Deployment.Project)
	cfg.Deployment.Project, sources["deployment.project"] = v, src

	v, src = resolveStr("deployment.state_dir", EnvStateDir, cli.StateDir, d.deploymentPresent["state_dir"],
		d.deployment.StateDir, defaults.Deployment.StateDir)
	cfg.Deployment.StateDir, sources["deployment.state_dir"] = v, src

	v, src = resolveStr("server.host", EnvServerHost, cli.ServerHost, d.serverPresent["host"],
		d.server.Host, defaults.Server.Host)
	cfg.Server.Host, sources["server.host"] = v, src

	var cliPort *string
	if cli.ServerPort != nil {
		s := strconv.Itoa(*cli.ServerPort)
		cliPort = &s
	}
	var yamlPort *string
	if d.serverPresent["port"] {
		if d.server.Port == nil {
			errs = append(errs, errors.New("server.port: must not be null"))
		} else {
			s := strconv.Itoa(*d.server.Port)
			yamlPort = &s
		}
	}
	portStr, src := resolveStr("server.port", EnvServerPort, cliPort, yamlPort != nil, derefOr(yamlPort, ""),
		strconv.Itoa(defaults.Server.Port))
	port, convErr := strconv.Atoi(portStr)
	if convErr != nil {
		errs = append(errs, fmt.Errorf("server.port %q must be an integer", portStr))
	} else {
		cfg.Server.Port = port
	}
	sources["server.port"] = src

	return errors.Join(errs...)
}

func derefOr(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}
