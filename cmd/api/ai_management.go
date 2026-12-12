package main

import (
	"fmt"
	"log/slog"
	"net/netip"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/airegistry"
	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/infrastructure/aicredentials"
	"github.com/sukanemoero/booeluo/internal/infrastructure/aiendpoint"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/aimanager"
)

func aiManagementServices(cfg config.APIAIManagementConfig, pool *pgxpool.Pool, aiEnabled bool, log *slog.Logger) (airegistry.DraftStore, airegistry.CredentialManager, *aimanager.Tests, *aimanager.Configurations, error) {
	if !cfg.Enabled {
		return nil, nil, nil, nil, nil
	}
	if len(cfg.Destinations) > 1024 {
		return nil, nil, nil, nil, fmt.Errorf("api.ai_management: too many destination rules")
	}
	rules := make([]aiendpoint.Rule, 0, len(cfg.Destinations))
	for _, d := range cfg.Destinations {
		if len(d.PrivateIPs) > 16 {
			return nil, nil, nil, nil, fmt.Errorf("api.ai_management: too many private addresses")
		}
		r := aiendpoint.Rule{BaseURL: d.BaseURL, Public: d.Public, AllowUnauthenticated: d.AllowUnauthenticated, AllowedUpstreams:d.AllowedUpstreams, AllowFreeBilling:d.AllowFreeBilling}
		for _, raw := range d.PrivateIPs {
			ip, err := netip.ParseAddr(raw)
			if err != nil {
				return nil, nil, nil, nil, fmt.Errorf("api.ai_management: invalid private address")
			}
			r.PrivateIPs = append(r.PrivateIPs, ip)
		}
		rules = append(rules, r)
	}
	policy, err := aiendpoint.New(rules)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("api.ai_management: invalid destination policy")
	}
	drafts := aimanager.NewDrafts(postgres.NewAIRegistryDraftStore(pool), policy)
	configurations := aimanager.NewConfigurations(postgres.NewAIRegistryReleaseStore(pool), drafts)
	if cfg.CredentialKeyFile == "" {
		return drafts, nil, aimanager.NewTests(postgres.NewAIRegistryTestStore(pool), drafts, nil, aiEnabled, log), configurations, nil
	}
	cipher, err := aicredentials.Load(cfg.CredentialKeyFile)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("api.ai_management: credential authority key is unavailable or invalid")
	}
	credentials := postgres.NewAICredentialStore(pool, cipher)
	return drafts, aimanager.NewCredentials(credentials, drafts), aimanager.NewTests(postgres.NewAIRegistryTestStore(pool), drafts, credentials, aiEnabled, log), configurations, nil
}
