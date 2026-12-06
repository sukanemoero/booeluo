// Command outbox is the outbox publisher role: it publishes committed
// outbox rows from PostgreSQL to NATS JetStream and marks them published
// after PubAck (see internal/modules/outbox for the delivery semantics).
//
//	outbox -config configs/booeluo.example.yaml
//
// The configuration file may also be given with BOOELUO_CONFIG. The role
// uses the postgres, nats and outbox sections. At startup it verifies that
// the database schema is migrated and that the JetStream topology exists and
// is compatible (provision it with `migrate -provision-nats`); it never
// creates or changes either. SIGINT/SIGTERM stop claiming, finish the row in
// flight, release unattempted claims and exit 0 within shutdown.timeout.
//
// With -healthcheck the binary does not run the role: it loads the same
// configuration, probes the role's readiness endpoint on loopback and exits
// 0 when ready, 1 otherwise (the container health check; scratch images
// have no shell or HTTP client). The outbox serves the readiness endpoint
// on health.listen_address (BOOELUO_HEALTH_LISTEN_ADDRESS, loopback only;
// disabled when empty): ready means PostgreSQL reachable with a verified
// schema and the NATS connection established. Like every role it records
// its readiness as a heartbeat (internal/runtime/heartbeat) every
// health.heartbeat_interval.
//
// With -print-config the binary loads and validates the configuration for
// its role, prints the redacted effective configuration (with the source of
// every postgres setting) to standard output and exits 0 without connecting
// to anything. At startup it logs the effective PostgreSQL target and the
// sources of its settings ("postgres configuration"), never secret values.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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
	corehealth "github.com/sukanemoero/booeluo/internal/core/health"
	coreheartbeat "github.com/sukanemoero/booeluo/internal/core/heartbeat"
	"github.com/sukanemoero/booeluo/internal/core/lifecycle"
	"github.com/sukanemoero/booeluo/internal/core/logging"
	"github.com/sukanemoero/booeluo/internal/infrastructure/natsjs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/outbox"
	"github.com/sukanemoero/booeluo/internal/runtime/health"
	"github.com/sukanemoero/booeluo/internal/runtime/heartbeat"
)

// storeTimeout bounds each database call for a claimed row, including the
// final mark of the row in flight during shutdown.
const storeTimeout = outbox.DefaultStoreTimeout

// startupTimeout bounds connecting and verifying dependencies.
const startupTimeout = time.Minute

// healthcheckTimeout bounds the -healthcheck probe (below the Compose
// health check timeout).
const healthcheckTimeout = 5 * time.Second

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	// Signals are owned from the very start: a SIGINT/SIGTERM during
	// startup ends the process cleanly instead of killing it, and the same
	// context is the parent of lifecycle.Run, so there is no window in which
	// neither handles signals. After the first signal the default action is
	// restored, so a second signal terminates immediately.
	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()
	go func() {
		<-sigCtx.Done()
		stopSignals()
	}()

	fs := flag.NewFlagSet("outbox", flag.ContinueOnError)
	configPath := fs.String("config", os.Getenv("BOOELUO_CONFIG"), "configuration file (default $BOOELUO_CONFIG)")
	healthcheck := fs.Bool("healthcheck", false, "probe this role's readiness endpoint on loopback and exit 0 when ready (container health check)")
	printConfig := fs.Bool("print-config", false, "print the redacted effective configuration with the source of each postgres setting and exit 0 (connects to nothing)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "outbox: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if *configPath == "" {
		fmt.Fprintln(os.Stderr, "outbox: -config or BOOELUO_CONFIG is required")
		return 2
	}

	cfg, err := config.Load(config.LoadOptions{Role: config.RoleOutbox, Path: *configPath})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *printConfig {
		if err := cfg.WriteEffective(os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if *healthcheck {
		return health.CheckCommand(os.Stderr, cfg.Health.ListenAddress, false, healthcheckTimeout)
	}
	log, err := logging.New(os.Stderr, logging.Options{Level: cfg.Log.SlogLevel(), Format: cfg.Log.Format, Role: string(cfg.Role)})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// Non-fatal configuration findings (e.g. a secret configured both as
	// a file and directly; the file is used). They name settings only.
	for _, w := range cfg.Warnings() {
		log.Warn("configuration warning", "warning", w)
	}
	// Effective PostgreSQL target and the source of each setting (no
	// secret values).
	log.Info("postgres configuration", cfg.PostgresLogArgs()...)
	if err := serve(sigCtx, cfg, log); err != nil {
		log.Error("outbox failed", "error", err)
		return 1
	}
	return 0
}

// serve runs the role until ctx (the signal context) is canceled. A
// cancellation during startup is a clean exit (nil), not a failure.
func serve(ctx context.Context, cfg *config.Config, log *slog.Logger) (err error) {
	// The row in flight at shutdown is finished within publish timeout +
	// store timeout; the shutdown deadline must leave room for it.
	if need := cfg.Outbox.PublishTimeout + storeTimeout; cfg.Shutdown.Timeout <= need {
		return fmt.Errorf("shutdown.timeout %s must exceed outbox.publish_timeout + %s store timeout (%s)", cfg.Shutdown.Timeout, storeTimeout, need)
	}
	owner, err := claimOwner()
	if err != nil {
		return err
	}
	log.Info("outbox starting", "outbox_owner", owner)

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

	pc, err := postgres.PoolConfig(cfg.Postgres, "booeluo-outbox")
	if err != nil {
		return err
	}
	pool, err := postgres.Connect(startCtx, pc)
	if err != nil {
		return err
	}
	defer pool.Close()
	m, err := postgres.NewMigrator(pool, cfg.Postgres.Schema, log)
	if err != nil {
		return err
	}
	if err := m.Verify(startCtx); err != nil {
		return fmt.Errorf("database schema not ready (run migrate): %w", err)
	}

	conn, err := natsjs.Connect(startCtx, cfg.NATS, string(cfg.Role), log)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := natsjs.NewProvisioner(conn.JetStream(), log).Verify(startCtx, natsjs.DefaultTopology()); err != nil {
		return fmt.Errorf("jetstream topology not ready (run migrate -provision-nats): %w", err)
	}

	relay, err := outbox.New(postgres.NewOutboxStore(pool), natsjs.NewPublisher(conn.JetStream()), outbox.Options{
		Owner:          owner,
		BatchSize:      cfg.Outbox.BatchSize,
		PollInterval:   cfg.Outbox.PollInterval,
		ClaimTTL:       cfg.Outbox.ClaimTTL,
		PublishTimeout: cfg.Outbox.PublishTimeout,
		MaxAttempts:    cfg.Outbox.MaxAttempts,
		Backoff:        outbox.Backoff{Base: cfg.Outbox.BackoffBase, Max: cfg.Outbox.BackoffMax},
		StoreTimeout:   storeTimeout,
		Logger:         log,
	})
	if err != nil {
		return err
	}
	tasks := []lifecycle.Task{
		{Name: "outbox-relay", Run: relay.Run},
		{Name: "nats-connection", Run: conn.Wait},
	}
	// Health: live while the relay loop completes iterations (failed ones
	// count) within outboxLiveness; ready when also PostgreSQL answers with a
	// verified schema, NATS is connected and the JetStream topology (also
	// verified above, before the listener opened) is present and compatible.
	schema, err := postgres.NewSchemaCheck(pool, cfg.Postgres.Schema)
	if err != nil {
		return err
	}
	live, ready, err := health.RoleAggregators(log,
		[]corehealth.Checker{corehealth.Progress("outbox_loop", relay.LastProgress, outboxLiveness(cfg.Outbox), nil)},
		[]corehealth.Registration{
			{Checker: postgres.NewDatabaseCheck(pool), Required: true},
			{Checker: schema, Required: true},
			{Checker: natsjs.NewConnectionCheck(conn), Required: true},
			{Checker: natsjs.NewTopologyCheck(conn, natsjs.DefaultTopology()), Required: true},
		})
	if err != nil {
		return err
	}
	if cfg.Health.ListenAddress != "" {
		hs, err := health.Listen(health.Options{Address: cfg.Health.ListenAddress, Live: live, Ready: ready})
		if err != nil {
			return err
		}
		defer hs.Close()
		log.Info("health listener started", "address", hs.Addr())
		tasks = append(tasks, lifecycle.Task{Name: "health", Run: hs.Run})
	}
	// Heartbeat (service_heartbeats) with the same readiness report.
	instanceID, err := coreheartbeat.NewInstanceID()
	if err != nil {
		return err
	}
	hb, err := heartbeat.New(heartbeat.RoleOptions(cfg.Health, cfg.Role, instanceID, cfg.Shutdown.Timeout, ready,
		postgres.NewHeartbeatStore(pool), log))
	if err != nil {
		return err
	}
	tasks = append(tasks, lifecycle.Task{Name: "heartbeat", Run: hb.Run})
	// lifecycle.Run registers its own signal handler too; ctx (canceled by a
	// signal) covers the instant before it does.
	running = true
	return lifecycle.Run(ctx, lifecycle.Options{Logger: log, ShutdownTimeout: cfg.Shutdown.Timeout}, tasks...)
}

// claimOwner returns a per-process claim identity: host name plus a random
// suffix, so a restarted process never resumes a predecessor's claims.
func claimOwner() (string, error) {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	host = strings.Map(func(r rune) rune {
		if r < 0x21 || r > 0x7e {
			return '_'
		}
		return r
	}, host)
	if len(host) > 64 {
		host = host[:64]
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "outbox-" + host + "-" + hex.EncodeToString(b[:]), nil
}

// outboxLiveness is how long the relay loop may go without completing an
// iteration: ten poll intervals, at least the longest possible iteration
// (a claimed batch is published within claim_ttl, plus the bounded claim
// and mark calls) plus a minute.
func outboxLiveness(o config.OutboxConfig) time.Duration {
	return max(10*o.PollInterval, o.ClaimTTL+2*storeTimeout+time.Minute)
}
