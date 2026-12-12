package main

import (
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/airegistry"
	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/infrastructure/aicredentials"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/aimanager"
	"github.com/sukanemoero/booeluo/internal/modules/aiwire"
)

func aiManagementServices(cfg config.APIAIManagementConfig, pool *pgxpool.Pool, aiEnabled bool, log *slog.Logger) (airegistry.DraftStore, airegistry.CredentialManager, *aimanager.Tests, *aimanager.Configurations, error) {
	if !cfg.Enabled {
		return nil, nil, nil, nil, nil
	}
	policy, err := aiwire.ManagedPolicy(cfg)
	if err != nil { return nil, nil, nil, nil, err }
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
