// Package postgres is the PostgreSQL adapter for the processing domain: pool
// construction, transactions, versioned schema migrations and the durable
// primitives (assets, profiles, jobs, steps, events, outbox, embeddings)
// that roles compose.
//
// Consistency rules used by every mutating primitive:
//   - Leases, due times and event times use database time (clock_timestamp()),
//     never host clocks.
//   - Transactions that touch a job's steps lock the job row first
//     (SELECT ... FOR UPDATE), then the step row. This fixed order avoids
//     deadlocks and serializes state changes per job, so cancellation,
//     completion, reclaim and event cursors cannot interleave.
//   - Transactions that lock an asset lock the assets row before its
//     asset_revisions row (InvalidateRevision, JobStore.Create,
//     CompleteEmbedding). Transactions that lock a job, its steps and its
//     asset do so in that order (job, step, asset).
//   - The Coordinator's batch primitives (SchedulerStore) lock each job with
//     FOR UPDATE SKIP LOCKED and re-check conditions under the lock, so
//     concurrent coordinators never duplicate a transition.
//   - PostgreSQL errors are mapped to domain errors (mapErr); deadlocks and
//     serialization failures become jobs.ErrRetryable.
//   - Conditional updates on owner, fencing token, lease expiry and dispatch
//     generation make stale attempts fail without changing anything.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
)

// PoolConfig builds a bounded pgx pool configuration from validated
// configuration. The password is set on the parsed config directly, so it
// never appears in a connection string or error message.
func PoolConfig(cfg config.PostgresConfig, applicationName string) (*pgxpool.Config, error) {
	if cfg.MaxConns < config.MinPostgresMaxConns || cfg.MaxConns > config.MaxPostgresMaxConns {
		return nil, fmt.Errorf("postgres: max_conns %d out of range", cfg.MaxConns)
	}
	u := url.URL{
		Scheme: "postgres",
		User:   url.User(cfg.User),
		Host:   net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Path:   "/" + cfg.Database,
	}
	q := url.Values{"sslmode": {cfg.SSLMode}}
	for k, v := range map[string]string{"sslrootcert": cfg.SSLRootCert, "sslcert": cfg.SSLCert, "sslkey": cfg.SSLKey} {
		if v != "" {
			q.Set(k, v)
		}
	}
	u.RawQuery = q.Encode()
	pc, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return nil, fmt.Errorf("postgres: invalid connection settings: %w", err)
	}
	pc.ConnConfig.Password = cfg.Password.Reveal()
	pc.MaxConns = int32(cfg.MaxConns)
	pc.MinConns = 0
	if applicationName != "" {
		pc.ConnConfig.RuntimeParams["application_name"] = applicationName
	}
	pc.ConnConfig.RuntimeParams["timezone"] = "UTC"
	sp, err := SearchPath(cfg.Schema)
	if err != nil {
		return nil, err
	}
	pc.ConnConfig.RuntimeParams["search_path"] = sp
	return pc, nil
}

// SearchPath returns the search_path of a connection to the processing
// schema: the quoted schema followed by public, where the pgvector
// extension lives ("public" alone for the default schema). The schema is
// validated again (config.ValidPostgresSchema) and quoted with pgx's
// identifier sanitizer, so the value can never carry SQL or a second list
// element.
func SearchPath(schema string) (string, error) {
	if err := config.ValidPostgresSchema(schema); err != nil {
		return "", fmt.Errorf("postgres: schema: %w", err)
	}
	if schema == config.DefaultPostgresSchema {
		return "public", nil
	}
	return pgx.Identifier{schema}.Sanitize() + ", public", nil
}

// Connect opens a pool and verifies connectivity with a ping.
func Connect(ctx context.Context, pc *pgxpool.Config) (*pgxpool.Pool, error) {
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("postgres: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}
	return pool, nil
}

// TxBeginner starts transactions; *pgxpool.Pool implements it.
type TxBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// WithTx runs fn in a transaction. It commits when fn returns nil and rolls
// back when fn returns an error or panics (the panic is re-raised).
func WithTx(ctx context.Context, db TxBeginner, fn func(pgx.Tx) error) (err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
			panic(p)
		}
		if err != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		// The server may or may not have committed (e.g. the connection
		// broke after COMMIT was sent).
		return fmt.Errorf("postgres: commit: %w: %w", jobs.ErrCommitOutcomeUnknown, err)
	}
	return nil
}

// PostgreSQL error codes inspected by this package.
const (
	pgUniqueViolation           = "23505"
	pgForeignKeyViolation       = "23503"
	pgCheckViolation            = "23514"
	pgIntegrityViolation        = "23000"
	pgInvalidTextRepresentation = "22P02"
	pgNumericValueOutOfRange    = "22003"
	pgCharacterNotInRepertoire  = "22021"
	pgSerializationFailure      = "40001"
	pgDeadlockDetected          = "40P01"
)

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func pgConstraint(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.ConstraintName
	}
	return ""
}

// foreignKeyErrors maps the schema's foreign key constraints (names
// generated by PostgreSQL from 0001_init) to the domain error an insert or
// update violating them means. The adapter never deletes referenced rows, so
// a violation always means the referenced row is missing, except for the
// embeddings (profile_id, dimension) key, whose violation means the vector
// dimension does not match the profile. An integration test checks that
// every name exists in the migrated schema.
var foreignKeyErrors = map[string]error{
	"asset_revisions_asset_id_fkey":           jobs.ErrNotFound,
	"jobs_asset_id_asset_revision_fkey":       jobs.ErrNotFound,
	"job_steps_job_id_fkey":                   jobs.ErrNotFound,
	"job_steps_profile_id_fkey":               jobs.ErrNotFound,
	"job_events_job_id_fkey":                  jobs.ErrNotFound,
	"outbox_job_id_fkey":                      jobs.ErrNotFound,
	"outbox_step_id_fkey":                     jobs.ErrNotFound,
	"embeddings_asset_id_asset_revision_fkey": jobs.ErrNotFound,
	"embeddings_job_id_fkey":                  jobs.ErrNotFound,
	"embeddings_step_id_fkey":                 jobs.ErrNotFound,
	"embeddings_profile_id_dimension_fkey":    jobs.ErrInvalidVector,
}

// mapErr converts PostgreSQL errors into domain errors (wrapping the
// original text). Errors without an SQLSTATE, including domain errors, are
// returned unchanged, so mapErr is idempotent.
//
//   - 40P01 deadlock, 40001 serialization failure: jobs.ErrRetryable (the
//     transaction was rolled back; retry the whole operation).
//   - 23505 unique violation, 23000 (immutability triggers): jobs.ErrConflict.
//   - 23503 foreign key violation: per foreignKeyErrors; an unknown
//     constraint maps to jobs.ErrInvalidArgument.
//   - 23514 check violation, 22P02 invalid text, 22021 invalid encoding:
//     jobs.ErrInvalidArgument.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	switch pgCode(err) {
	case pgDeadlockDetected, pgSerializationFailure:
		return fmt.Errorf("%w: %v", jobs.ErrRetryable, err)
	case pgUniqueViolation:
		return fmt.Errorf("%w: %v", jobs.ErrConflict, err)
	case pgForeignKeyViolation:
		if target, ok := foreignKeyErrors[pgConstraint(err)]; ok {
			return fmt.Errorf("%w: referenced record: %v", target, err)
		}
		return fmt.Errorf("%w: referenced record: %v", jobs.ErrInvalidArgument, err)
	case pgCheckViolation, pgInvalidTextRepresentation, pgCharacterNotInRepertoire:
		return fmt.Errorf("%w: %v", jobs.ErrInvalidArgument, err)
	case pgIntegrityViolation:
		return fmt.Errorf("%w: %v", jobs.ErrConflict, err)
	}
	return err
}

// mapVectorErr maps errors of a statement whose only text-parsed input is a
// vector literal cast to public.vector: pgvector reports unparsable
// components as 22P02 and components outside the float32 range as 22003,
// which become jobs.ErrInvalidVector. Other errors go through mapErr.
func mapVectorErr(err error) error {
	switch pgCode(err) {
	case pgInvalidTextRepresentation, pgNumericValueOutOfRange:
		return fmt.Errorf("%w: %v", jobs.ErrInvalidVector, err)
	}
	return mapErr(err)
}

// wrapNotFound converts pgx.ErrNoRows into jobs.ErrNotFound.
func wrapNotFound(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %s", jobs.ErrNotFound, what)
	}
	return err
}
