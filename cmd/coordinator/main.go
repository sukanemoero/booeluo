// Command coordinator is the scheduling role: it periodically advances
// durable job state in PostgreSQL (see internal/modules/coordinator for the
// tick phases and their guarantees). It requires PostgreSQL only; dispatches
// reach the broker through outbox rows published by the outbox role.
//
//	coordinator -config configs/booeluo.example.yaml
//
// The configuration file may also be given with BOOELUO_CONFIG. The role
// uses the postgres and coordinator sections. At startup it verifies that the
// database schema is migrated (it never migrates). SIGINT/SIGTERM stop
// ticking; a scheduling transaction in progress is rolled back (each
// candidate is either fully changed or untouched) and the process exits 0
// within shutdown.timeout. P0 runs a single replica, but concurrent
// coordinators are safe.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/lifecycle"
	"github.com/sukanemoero/booeluo/internal/core/logging"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/coordinator"
)

// startupTimeout bounds connecting and verifying the schema.
const startupTimeout = time.Minute

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	// Signals are owned from the very start (see cmd/outbox): a signal
	// during startup ends the process cleanly, and after the first signal
	// a second one terminates immediately.
	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	go func() {
		<-sigCtx.Done()
		stopSignals()
	}()

	fs := flag.NewFlagSet("coordinator", flag.ContinueOnError)
	configPath := fs.String("config", os.Getenv("BOOELUO_CONFIG"), "configuration file (default $BOOELUO_CONFIG)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "coordinator: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "coordinator: -config or BOOELUO_CONFIG is required")
		return 2
	}

	cfg, err := config.Load(config.LoadOptions{Role: config.RoleCoordinator, Path: *configPath})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	log, err := logging.New(os.Stderr, logging.Options{Level: cfg.Log.SlogLevel(), Format: cfg.Log.Format, Role: string(cfg.Role)})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := serve(sigCtx, cfg, log); err != nil {
		log.Error("coordinator failed", "error", err)
		return 1
	}
	return 0
}

// options maps the validated coordinator section to module options.
func options(c config.CoordinatorConfig, log *slog.Logger) coordinator.Options {
	return coordinator.Options{
		PollInterval:     c.PollInterval,
		BatchSize:        c.BatchSize,
		ReclaimBatchSize: c.ReclaimBatchSize,
		Redispatch:       jobs.RedispatchPolicy{StaleAfter: c.StaleDispatchAfter, MaxRedispatches: c.MaxRedispatches},
		Retry:            jobs.RetryPolicy{Base: c.RetryBackoffBase, Max: c.RetryBackoffMax},
		Logger:           log,
	}
}

// serve runs the role until ctx (the signal context) is canceled. A
// cancellation during startup is a clean exit (nil), not a failure.
func serve(ctx context.Context, cfg *config.Config, log *slog.Logger) (err error) {
	if cfg.Role != config.RoleCoordinator {
		return fmt.Errorf("configuration is for role %q, not %q", cfg.Role, config.RoleCoordinator)
	}
	// Validate the options before touching any dependency.
	opts := options(cfg.Coordinator, log)
	if err := opts.Validate(); err != nil {
		return err
	}

	startCtx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	// A stop signal during startup is a clean exit; once lifecycle.Run
	// owns the process, its errors (failed tasks, drain or shutdown
	// timeout) always propagate, even though ctx is canceled by then.
	running := false
	defer func() {
		if lifecycle.CanceledDuringStartup(ctx, running, err) {
			log.Info("shutdown requested during startup", "reason", err)
			err = nil
		}
	}()

	pc, err := postgres.PoolConfig(cfg.Postgres, "booeluo-coordinator")
	if err != nil {
		return err
	}
	pool, err := postgres.Connect(startCtx, pc)
	if err != nil {
		return err
	}
	defer pool.Close()
	m, err := postgres.NewMigrator(pool, log)
	if err != nil {
		return err
	}
	if err := m.Verify(startCtx); err != nil {
		return fmt.Errorf("database schema not ready (run migrate): %w", err)
	}

	coord, err := coordinator.New(postgres.NewSchedulerStore(pool), opts)
	if err != nil {
		return err
	}
	running = true
	return lifecycle.Run(ctx, lifecycle.Options{Logger: log, ShutdownTimeout: cfg.Shutdown.Timeout},
		lifecycle.Task{Name: "coordinator", Run: coord.Run},
	)
}
