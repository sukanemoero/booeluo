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
		Scheme:   "postgres",
		User:     url.User(cfg.User),
		Host:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Path:     "/" + cfg.Database,
		RawQuery: url.Values{"sslmode": {cfg.SSLMode}}.Encode(),
	}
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
	return pc, nil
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
		return fmt.Errorf("postgres: commit: %w", err)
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
)

func pgCode(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// wrapNotFound converts pgx.ErrNoRows into jobs.ErrNotFound.
func wrapNotFound(err error, what string) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %s", jobs.ErrNotFound, what)
	}
	return err
}
