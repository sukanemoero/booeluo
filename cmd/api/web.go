package main

// S7a backend-for-frontend wiring: read models, the Booru BFF, authorized
// media, admin system views and the optional static UI.

import (
	"fmt"
	"log/slog"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/booru"
	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/infrastructure/artifactfs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/moebooru"
	"github.com/sukanemoero/booeluo/internal/infrastructure/natsmon"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/api"
)

var (
	_ booru.Browser          = (*moebooru.Client)(nil)
	_ booru.Editor           = (*moebooru.Client)(nil)
	_ api.BooruLinks         = (*postgres.ViewStore)(nil)
	_ api.AssetMediaStore    = (*postgres.ViewStore)(nil)
	_ api.AssetDetailStore   = (*postgres.ViewStore)(nil)
	_ api.ReceiptStore       = (*postgres.ViewStore)(nil)
	_ api.SystemViewStore    = (*postgres.ViewStore)(nil)
	_ api.SearchCatalogStore = (*postgres.ViewStore)(nil)
	_ api.ArtifactReader     = (*artifactfs.Store)(nil)
)

// webWiring fills the S7a stores and options. The returned function
// releases opened roots.
func webWiring(cfg *config.Config, pool *pgxpool.Pool, bc *moebooru.Client, st *api.Stores, opts *api.Options,
	log *slog.Logger) (func(), error) {
	var closers []func()
	done := func() {
		for _, c := range closers {
			c()
		}
	}
	a := cfg.API
	vs := postgres.NewViewStore(pool)
	st.AssetDetails, st.Receipts, st.System, st.Media, st.Catalog = vs, vs, vs, vs, vs
	opts.ProvidersEnabled = cfg.Providers.ConfigFile != ""
	if a.Booru.Enabled {
		if bc == nil {
			return done, fmt.Errorf("api.booru.enabled requires the booru section")
		}
		st.Booru, st.BooruLinks = bc, vs
		if a.Booru.EditMode() != config.BooruEditsOff {
			st.BooruEditor = bc
		}
		log.Info("booru BFF enabled", "instance", string(bc.Instance()), "edits", a.Booru.EditMode())
	}
	if root := a.Media.ArtifactRoot; root != "" {
		as, err := artifactfs.Open(root)
		if err != nil {
			return done, fmt.Errorf("open api.media.artifact_root: %w", err)
		}
		closers = append(closers, func() { _ = as.Close() })
		st.Artifacts = as
		opts.ArtifactCapacity = func() (uint64, uint64, error) {
			var fs syscall.Statfs_t
			if err := syscall.Statfs(root, &fs); err != nil {
				return 0, 0, err
			}
			return fs.Blocks * uint64(fs.Bsize), fs.Bavail * uint64(fs.Bsize), nil
		}
	}
	if len(a.System.NATSMonitors) > 0 {
		opts.BrokerMonitors = map[string]api.BrokerMonitor{}
		for _, m := range a.System.NATSMonitors {
			mon, err := natsmon.New(m.URL)
			if err != nil {
				return done, err
			}
			opts.BrokerMonitors[m.Backend] = mon
		}
	}
	if dir := a.UI.Dir; dir != "" {
		root, err := api.OpenUI(dir)
		if err != nil {
			return done, err
		}
		closers = append(closers, func() { _ = root.Close() })
		opts.UI = root
		log.Info("serving static UI", "index", "index.html")
	}
	return done, nil
}
