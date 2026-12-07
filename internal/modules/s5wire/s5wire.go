// Package s5wire composes the S5 writeback ledger and integrity watchdog
// from the validated configuration for the roles that host them (api:
// review/export/status and operator routes; worker-metadata: the
// watchdog loop and the writeback reconcile/run loop).
//
// Rules enforced here:
//   - Writeback is OFF unless writeback.mode says otherwise; production
//     (the default) refuses every send whatever the mode.
//   - Without a Booru client both services are built with no Booru port
//     (an untyped nil): every operation that would read or write the Booru
//     answers "disabled" instead of failing open.
//   - The watchdog thresholds come from lifecycle.thresholds, which config
//     validation keeps >= 2 for missing/unknown/deletion_pending, so a
//     single 404 never changes a status; an absent post becomes unknown,
//     never deleted (internal/modules/lifecycle).
package s5wire

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/infrastructure/moebooru"
	"github.com/sukanemoero/booeluo/internal/modules/lifecycle"
	lcpg "github.com/sukanemoero/booeluo/internal/modules/lifecycle/pgstore"
	"github.com/sukanemoero/booeluo/internal/modules/writeback"
	"github.com/sukanemoero/booeluo/internal/modules/writeback/booruport"
	wbpg "github.com/sukanemoero/booeluo/internal/modules/writeback/pgstore"
)

// WritebackOptions maps the writeback section.
func WritebackOptions(c config.WritebackConfig) writeback.Options {
	return writeback.Options{Mode: writeback.Mode(c.Mode), Production: c.IsProduction(),
		AllowUnguardedReviewedSend: c.AllowUnguardedReviewedSend, CapabilityTTL: c.CapabilityTTL,
		MaxAttempts: c.MaxAttempts, SendingTimeout: c.SendingTimeout, MaxTagsPerSend: c.MaxTagsPerSend}
}

// LifecycleOptions maps the lifecycle section.
func LifecycleOptions(c config.LifecycleConfig, log *slog.Logger) lifecycle.Options {
	t := c.Thresholds
	return lifecycle.Options{BatchSize: c.BatchSize, MaxBatches: c.MaxBatches, VerifyContent: c.VerifyContent,
		MaxChangeFraction: c.MaxChangeFraction, MinMassSample: c.MinMassSample, Logger: log,
		Thresholds: lifecycle.Thresholds{Missing: t.Missing, Changed: t.Changed, DeletionPending: t.DeletionPending,
			Unknown: t.Unknown, Recover: t.Recover}}
}

// Services are the built S5 services.
type Services struct {
	Writeback *writeback.Service
	Lifecycle *lifecycle.Service
}

// Open builds both services on pool. client may be nil (no Booru port).
func Open(pool *pgxpool.Pool, client *moebooru.Client, wc config.WritebackConfig, lc config.LifecycleConfig, log *slog.Logger) (Services, error) {
	if client == nil {
		return OpenWith(pool, nil, nil, wc, lc, log)
	}
	return OpenWith(pool, booruport.Moebooru{W: moebooru.NewTagWriter(client)}, client, wc, lc, log)
}

// OpenWith builds both services with explicit Booru ports (nil: none).
func OpenWith(pool *pgxpool.Pool, wbBooru writeback.Booru, lcBooru lifecycle.Booru, wc config.WritebackConfig, lc config.LifecycleConfig,
	log *slog.Logger) (Services, error) {
	wb, err := writeback.New(wbpg.New(pool), wbBooru, WritebackOptions(wc))
	if err != nil {
		return Services{}, err
	}
	l, err := lifecycle.New(lcpg.New(pool), lcBooru, LifecycleOptions(lc, log))
	if err != nil {
		return Services{}, err
	}
	return Services{Writeback: wb, Lifecycle: l}, nil
}

// WritebackLoop reconciles recent writeback attempts and, when the mode
// sends (review with approved proposals, guarded_auto outside production),
// sends approved proposals, every interval until ctx ends. It is a no-op
// loop while writeback is off.
func WritebackLoop(wb *writeback.Service, c config.WritebackConfig, log *slog.Logger) func(context.Context) error {
	return func(ctx context.Context) error {
		if !c.Enabled() {
			<-ctx.Done()
			return nil
		}
		t := time.NewTicker(c.Interval)
		defer t.Stop()
		var after writeback.PostKey
		for {
			rep, next, err := wb.Reconcile(ctx, after, c.Batch)
			switch {
			case err != nil && !errors.Is(err, writeback.ErrDisabled) && ctx.Err() == nil:
				log.Warn("writeback reconcile failed", "error", err)
			case err == nil:
				after = next
				log.Debug("writeback reconciled", "report", rep)
			}
			if !c.IsProduction() && (c.Mode == "review" || c.Mode == "guarded_auto") {
				if rr, err := wb.Run(ctx, c.Batch); err != nil && !errors.Is(err, writeback.ErrDisabled) && ctx.Err() == nil {
					log.Warn("writeback run failed", "error", err)
				} else if err == nil {
					log.Info("writeback run", "report", rr)
				}
			}
			select {
			case <-ctx.Done():
				return nil
			case <-t.C:
			}
		}
	}
}
