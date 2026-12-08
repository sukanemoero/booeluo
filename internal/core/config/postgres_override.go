package config

import "time"

// Per-module PostgreSQL overrides (P1 B1 contract).
//
// The top-level postgres block stays the shared Processing baseline and keeps
// its existing resolution unchanged. A module may refine it with an optional
// <module>.postgres block:
//
//	api.postgres          role api
//	coordinator.postgres  role coordinator
//	outbox.postgres       role outbox
//	embedding.postgres    role worker-embedding
//	booru.postgres        Moebooru's own database (deployment/native config
//	                      only; no Go role opens a pool with it)
//
// migrate always uses the top-level block. Later roles (ingestion,
// metadata) add their own <module>.postgres block the same way.
//
// A missing block and an empty block ({}) are equivalent: every field is
// unset and the role resolves exactly as before. A field is set when its key
// is present in YAML (even with a zero value) or its environment variable
// is set; an explicit empty string or zero is validated, never treated as
// unset.
//
// Resolution of a Processing module (api, coordinator, outbox, embedding),
// per field, highest first:
//
//  1. module environment  BOOELUO_<MODULE>_POSTGRES_<FIELD>
//  2. module YAML         <module>.postgres.<field>
//  3. module CNPG dir     <module>.postgres.cnpg_secret_dir (fills only module
//     fields still unset)
//  4. the resolved top-level baseline (existing precedence:
//     BOOELUO_POSTGRES_* > postgres.* > postgres.cnpg_secret_dir > default)
//
// Module YAML therefore outranks baseline environment variables: the more
// specific scope wins.
//
// Credential group (password, password_file, cnpg_secret_dir and their
// environment variables) and TLS group (sslrootcert, sslcert, sslkey, their
// _pem forms and tls_dir) are replaced as a whole: when a module sets any
// field of a group, no baseline source of that group is resolved or read.
// Otherwise a Processing module inherits the baseline group. A client
// certificate/key is identity bound: a module that changes host, port or
// database while inheriting a baseline client certificate or key is
// rejected unless it sets its own TLS group.
//
// Same logical database: database and schema of a Processing module must
// equal the baseline (a different host or port may be an alias of the same
// database); a mismatch is a configuration error.
//
// booru.postgres inherits only endpoint fields from the baseline (host, port,
// sslmode, sslrootcert/sslrootcert_pem). It never inherits user, database,
// schema, max_conns, the credential group, tls_dir, or a client
// certificate/key. Processing roles never resolve or read booru secrets.
//
// Environment variables follow the existing upper-cased path rule, e.g.
// BOOELUO_API_POSTGRES_MAX_CONNS, BOOELUO_EMBEDDING_POSTGRES_HOST,
// BOOELUO_BOORU_POSTGRES_PASSWORD_FILE; direct passwords use
// BOOELUO_<MODULE>_POSTGRES_PASSWORD. A set but empty variable is an error.
type PostgresOverride struct {
	Host           *string `yaml:"host"`
	Port           *int    `yaml:"port"`
	Database       *string `yaml:"database"`
	User           *string `yaml:"user"`
	Schema         *string `yaml:"schema"`
	SSLMode        *string `yaml:"sslmode"`
	SSLRootCert    *string `yaml:"sslrootcert"`
	SSLRootCertPEM *Secret `yaml:"sslrootcert_pem"`
	SSLCert        *string `yaml:"sslcert"`
	SSLCertPEM     *Secret `yaml:"sslcert_pem"`
	SSLKey         *string `yaml:"sslkey"`
	SSLKeyPEM      *Secret `yaml:"sslkey_pem"`
	TLSDir         *string `yaml:"tls_dir"`
	MaxConns       *int    `yaml:"max_conns"`
	PasswordFile   *string `yaml:"password_file"`
	Password       *Secret `yaml:"password"`
	CNPGSecretDir  *string `yaml:"cnpg_secret_dir"`
}

// IsZero reports whether no field of the override is set.
func (o PostgresOverride) IsZero() bool { return o == PostgresOverride{} }

// EmbeddingConfig holds module settings of the worker-embedding role that
// are not worker runtime settings (those stay in the worker section).
type EmbeddingConfig struct {
	Postgres PostgresOverride `yaml:"postgres"`
}

// BooruConfig configures the Booru (Moebooru) integration.
//
// postgres and migration.postgres are Moebooru's native database settings,
// consumed only by the deployment layer (LoadBooruNative, cmd/booru-config);
// no Processing role resolves or reads them. The remaining fields configure
// the HTTP client of the roles that talk to the Booru; they are resolved
// and validated only for a role that requires DependencyBooru.
type BooruConfig struct {
	Postgres PostgresOverride `yaml:"postgres"`
	// Migration holds the credentials of the native migration/setup step
	// (schema owner). It inherits endpoint, database and schema from the
	// resolved booru.postgres, never credentials.
	Migration BooruMigrationConfig `yaml:"migration"`

	// Enabled turns the Booru integration on for roles that use it.
	Enabled bool `yaml:"enabled"`
	// Adapter selects the implementation; only "moebooru" is supported.
	Adapter string `yaml:"adapter"`
	// InstanceID is the stable logical collection identity
	// (^[a-z][a-z0-9_-]{0,62}$); changing the endpoint must not change it.
	InstanceID string `yaml:"instance_id"`
	// Endpoint is the internal base URL for server-to-server calls
	// (http or https, optional path prefix, no query, no credentials).
	Endpoint string `yaml:"endpoint"`
	// PublicURL is the optional browser-facing origin of the Booru. It is
	// never used for server-to-server calls and is not evidence that a
	// file is public.
	PublicURL string          `yaml:"public_url"`
	Auth      BooruAuthConfig `yaml:"auth"`
	HTTP      BooruHTTPConfig `yaml:"http"`
	TLS       BooruTLSConfig  `yaml:"tls"`
}

// BooruMigrationConfig holds the native migration credentials.
type BooruMigrationConfig struct {
	Postgres PostgresOverride `yaml:"postgres"`
}

// BooruAuthConfig is the Booru service account. Moebooru authenticates API
// requests with the account name and its API key, sent as request
// parameters (form fields for writes).
type BooruAuthConfig struct {
	Username string `yaml:"username"`
	// APIKeyFile (BOOELUO_BOORU_AUTH_API_KEY_FILE) wins over APIKey
	// (BOOELUO_BOORU_AUTH_API_KEY).
	APIKeyFile string `yaml:"api_key_file"`
	APIKey     Secret `yaml:"api_key"`
}

// BooruHTTPConfig bounds every Booru request.
type BooruHTTPConfig struct {
	ConnectTimeout time.Duration `yaml:"connect_timeout"`
	// RequestTimeout bounds reads (post lookups, originals).
	RequestTimeout time.Duration `yaml:"request_timeout"`
	// UploadTimeout bounds one upload including the response.
	UploadTimeout time.Duration `yaml:"upload_timeout"`
	// MaxUploadBytes bounds an upload body; MaxOriginalBytes an original
	// read back; MaxResponseBytes any JSON response.
	MaxUploadBytes   int64 `yaml:"max_upload_bytes"`
	MaxOriginalBytes int64 `yaml:"max_original_bytes"`
	MaxResponseBytes int64 `yaml:"max_response_bytes"`
}

// BooruTLSConfig verifies an https endpoint (verification is always on).
type BooruTLSConfig struct {
	CAFile     string `yaml:"ca_file"`
	CA         Secret `yaml:"ca"`
	ServerName string `yaml:"server_name"`
}

// Source names where an effective setting came from, for redacted
// diagnostics: "default", "yaml:<path>", "env:<NAME>", "cnpg:<dir>",
// "inherited:postgres.<field>".
type Source string

// PostgresSources maps each PostgresConfig YAML field name to the Source of
// its effective value. Values are never included.
type PostgresSources map[string]Source
