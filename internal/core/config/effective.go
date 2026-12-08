package config

import (
	"fmt"
	"io"
	"strconv"

	"go.yaml.in/yaml/v3"
)

// Redacted diagnostics of the effective configuration. Everything here is
// derived from the Config returned by Load (the same values and provenance
// the role uses); no value of a secret setting is ever included.

// redactedValue replaces a configured secret value.
const redactedValue = "[REDACTED]"

// PostgresSources returns the provenance of each effective postgres
// setting, keyed by YAML field name (host, port, ..., password): "default",
// "yaml:<path>", "env:<NAME>", "cnpg:<dir>" or "inherited:postgres.<field>"
// (a role's module block left the setting to the top-level baseline). For
// password it names the source that supplied the value (the password_file
// setting when a file was used). Nil when the role does not use
// PostgreSQL.
func (c *Config) PostgresSources() PostgresSources {
	if c.postgresSources == nil {
		return nil
	}
	out := make(PostgresSources, len(c.postgresSources))
	for k, v := range c.postgresSources {
		out[k] = v
	}
	return out
}

// EffectiveSetting is one effective setting and where it came from.
type EffectiveSetting struct {
	Value  string `yaml:"value"`
	Source Source `yaml:"source"`
}

// postgresValue renders the effective value of key; secret settings are
// "[REDACTED]" when set and empty otherwise.
func postgresValue(p PostgresConfig, key string) string {
	redact := func(s Secret) string {
		if s.Empty() {
			return ""
		}
		return redactedValue
	}
	switch key {
	case "host":
		return p.Host
	case "port":
		return strconv.Itoa(p.Port)
	case "database":
		return p.Database
	case "user":
		return p.User
	case "schema":
		return p.Schema
	case "sslmode":
		return p.SSLMode
	case "sslrootcert":
		return p.SSLRootCert
	case "sslrootcert_pem":
		return redact(p.SSLRootCertPEM)
	case "sslcert":
		return p.SSLCert
	case "sslcert_pem":
		return redact(p.SSLCertPEM)
	case "sslkey":
		return p.SSLKey
	case "sslkey_pem":
		return redact(p.SSLKeyPEM)
	case "tls_dir":
		return p.TLSDir
	case "max_conns":
		return strconv.Itoa(p.MaxConns)
	case "password_file":
		return p.PasswordFile
	case "password":
		return redact(p.Password)
	case "cnpg_secret_dir":
		return p.CNPGSecretDir
	}
	return ""
}

// EffectivePostgres returns every effective postgres setting with its
// source (secret values redacted). Nil when the role does not use
// PostgreSQL.
func (c *Config) EffectivePostgres() map[string]EffectiveSetting {
	if c.postgresSources == nil {
		return nil
	}
	out := make(map[string]EffectiveSetting, len(postgresFields))
	for _, f := range postgresFields {
		out[f.key] = EffectiveSetting{Value: postgresValue(c.Postgres, f.key), Source: c.postgresSources[f.key]}
	}
	return out
}

// PostgresLogArgs returns slog key/value pairs describing the effective
// PostgreSQL target of the role (host, port, database, schema, user,
// sslmode, max_conns) and the sources of those settings and of the
// password. No secret value is included.
func (c *Config) PostgresLogArgs() []any {
	p := c.Postgres
	src := map[string]string{}
	for _, k := range []string{"host", "port", "database", "schema", "user", "sslmode", "max_conns", "password"} {
		src[k] = string(c.postgresSources[k])
	}
	return []any{"host", p.Host, "port", p.Port, "database", p.Database, "schema", p.Schema, "user", p.User,
		"sslmode", p.SSLMode, "max_conns", p.MaxConns, "tls_client_cert", len(p.TLS.Cert) > 0, "sources", src}
}

// Effective renders the role's effective configuration as YAML for
// diagnostics (`<role> -print-config`): the sections the role uses, with
// postgres given per setting as value and source. Secret values are never
// included: postgres secrets render as "[REDACTED]" when set, and every
// other Secret setting always renders as "[REDACTED]" (set or not).
func (c *Config) Effective() ([]byte, error) {
	raw, err := yaml.Marshal(c)
	if err != nil {
		return nil, fmt.Errorf("config: render: %w", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("config: render: %w", err)
	}
	// Module override blocks are merged into postgres (and zeroed by
	// Load). booru is omitted: its native database blocks are never part of
	// a role's configuration, and no P0 role requires the Booru client (a
	// role that does must add a redacted rendering of its client settings).
	delete(doc, "booru")
	delete(doc, "embedding")
	for _, s := range []string{"api", "coordinator", "outbox"} {
		if m, ok := doc[s].(map[string]any); ok {
			delete(m, "postgres")
		}
	}
	drop := map[string]bool{
		"outbox": c.Role != RoleOutbox, "coordinator": c.Role != RoleCoordinator,
		"worker": c.Role != RoleWorkerEmbedding, "api": c.Role != RoleAPI,
		"nats": !c.Requires(DependencyNATS), "health": !c.Role.writesHeartbeat(),
		"providers": !c.Role.usesProviders(), "vision": c.Role != RoleWorkerVision,
	}
	for s, d := range drop {
		if d {
			delete(doc, s)
		}
	}
	if pg := c.EffectivePostgres(); pg != nil {
		doc["postgres"] = pg
	} else {
		delete(doc, "postgres")
	}
	doc["role"] = string(c.Role)
	return yaml.Marshal(doc)
}

// WriteEffective writes Effective to w.
func (c *Config) WriteEffective(w io.Writer) error {
	b, err := c.Effective()
	if err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}
