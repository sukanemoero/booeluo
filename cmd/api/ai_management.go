package main

import (
	"fmt"
	"net/netip"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/airegistry"
	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/infrastructure/aiendpoint"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/aimanager"
)

func aiDraftService(cfg config.APIAIManagementConfig, pool *pgxpool.Pool) (airegistry.DraftStore, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if len(cfg.Destinations) > 1024 {
		return nil, fmt.Errorf("api.ai_management: too many destination rules")
	}
	rules := make([]aiendpoint.Rule, 0, len(cfg.Destinations))
	for _, d := range cfg.Destinations {
		if len(d.PrivateIPs) > 16 {
			return nil, fmt.Errorf("api.ai_management: too many private addresses")
		}
		r := aiendpoint.Rule{BaseURL: d.BaseURL, Public: d.Public, AllowUnauthenticated: d.AllowUnauthenticated}
		for _, raw := range d.PrivateIPs {
			ip, err := netip.ParseAddr(raw)
			if err != nil {
				return nil, fmt.Errorf("api.ai_management: invalid private address")
			}
			r.PrivateIPs = append(r.PrivateIPs, ip)
		}
		rules = append(rules, r)
	}
	policy, err := aiendpoint.New(rules)
	if err != nil {
		return nil, fmt.Errorf("api.ai_management: invalid destination policy")
	}
	return aimanager.NewDrafts(postgres.NewAIRegistryDraftStore(pool), policy), nil
}
