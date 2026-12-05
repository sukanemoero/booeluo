// Command migrate is the one-shot schema migration entrypoint. It is run
// separately from application startup (for example as a Compose one-shot
// service) and exits non-zero on any failure.
//
//	migrate -config configs/booeluo.example.yaml            # apply pending migrations
//	migrate -config ... -verify                              # only check compatibility
//	migrate -config ... -fixture-root testdata/fixtures \
//	        -register-fixture images/cat.png                 # also register a fixture asset
//
// -lock-timeout bounds the wait for the migration lock held by a concurrent
// migrator (default 60s). Re-registering a fixture whose asset revision was
// invalidated (or whose asset was deleted) fails with exit status 1.
//
// The configuration file may also be given with BOOELUO_CONFIG. Only the
// PostgreSQL section is used (role "migrate").
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/logging"
	"github.com/sukanemoero/booeluo/internal/infrastructure/fixturefs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
)

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("migrate", flag.ContinueOnError)
	configPath := fs.String("config", os.Getenv("BOOELUO_CONFIG"), "configuration file (default $BOOELUO_CONFIG)")
	verify := fs.Bool("verify", false, "only verify that the schema is fully migrated and compatible")
	fixtureRoot := fs.String("fixture-root", "", "directory containing fixture files")
	fixtureMax := fs.Int64("fixture-max-bytes", fixturefs.DefaultMaxBytes, "maximum fixture file size")
	lockTimeout := fs.Duration("lock-timeout", postgres.DefaultMigrationLockTimeout, "maximum wait for the migration lock held by another migrator")
	var fixtures stringList
	fs.Var(&fixtures, "register-fixture", "fixture path relative to -fixture-root to register (repeatable)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "migrate: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *lockTimeout <= 0 {
		fmt.Fprintln(os.Stderr, "migrate: -lock-timeout must be positive")
		return 2
	}
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "migrate: -config or BOOELUO_CONFIG is required")
		return 2
	}
	if len(fixtures) > 0 && (*fixtureRoot == "" || *verify) {
		fmt.Fprintln(os.Stderr, "migrate: -register-fixture requires -fixture-root and cannot be combined with -verify")
		return 2
	}

	cfg, err := config.Load(config.LoadOptions{Role: config.RoleMigrate, Path: *configPath})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	log, err := logging.New(os.Stderr, logging.Options{Level: cfg.Log.SlogLevel(), Format: cfg.Log.Format, Role: string(cfg.Role)})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := migrate(ctx, cfg, log, *verify, *lockTimeout, *fixtureRoot, *fixtureMax, fixtures); err != nil {
		log.Error("migrate failed", "error", err)
		return 1
	}
	return 0
}

func migrate(ctx context.Context, cfg *config.Config, log *slog.Logger, verifyOnly bool, lockTimeout time.Duration, fixtureRoot string, fixtureMax int64, fixtures []string) error {
	pc, err := postgres.PoolConfig(cfg.Postgres, "booeluo-migrate")
	if err != nil {
		return err
	}
	pc.MaxConns = 2
	pool, err := postgres.Connect(ctx, pc)
	if err != nil {
		return err
	}
	defer pool.Close()

	m, err := postgres.NewMigrator(pool, log)
	if err != nil {
		return err
	}
	m.LockTimeout = lockTimeout
	if verifyOnly {
		if err := m.Verify(ctx); err != nil {
			return err
		}
		log.Info("schema verified")
		return nil
	}
	applied, err := m.Apply(ctx)
	if err != nil {
		return err
	}
	log.Info("migrations complete", "applied", len(applied))

	if len(fixtures) == 0 {
		return nil
	}
	root, err := fixturefs.Open(fixtureRoot, fixtureMax)
	if err != nil {
		return err
	}
	defer root.Close()
	assets := postgres.NewAssetStore(pool)
	var errs []error
	for _, ref := range fixtures {
		content, err := root.Inspect(ref)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		a, created, err := assets.Register(ctx, content)
		if errors.Is(err, jobs.ErrInputInvalidated) {
			errs = append(errs, fmt.Errorf("register fixture %q: existing asset is invalidated or deleted and is not revived: %w", ref, err))
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("register fixture %q: %w", ref, err))
			continue
		}
		log.Info("fixture registered", "asset_id", a.ID, "revision", a.Revision, "storage_ref", ref,
			"sha256", fmt.Sprintf("%x", a.Content.SHA256), "size", a.Content.Size, "created", created)
	}
	return errors.Join(errs...)
}
