package main

// Knowledge service wiring (integration C1): search, rerank, observations,
// snapshots, graph and Atlas routes (api.Stores.Knowledge). Without
// providers.config_file the service still serves image-origin search,
// snapshots and the graph; text search reports capability_unavailable and
// reranks fall back (or fail when required). With it, text queries are
// embedded by the pinned embedding profile and reranks use the pinned
// TEXT-ONLY reranker (owner decision: captions/tags only, never images),
// every call through the campaign budget gate.

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/aiwire"
	"github.com/sukanemoero/booeluo/internal/modules/graph"
	"github.com/sukanemoero/booeluo/internal/modules/knowledgesvc"
	"github.com/sukanemoero/booeluo/internal/modules/semantic"
)

func knowledgeService(ctx context.Context, cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger) (*knowledgesvc.Facade, error) {
	var ports knowledgesvc.Ports
	if cfg.ProvidersEnabled() {
		prov, err := aiwire.Open(ctx, cfg.Providers, postgres.NewProviderRequestStore(pool), log)
		if err != nil {
			return nil, err
		}
		if prov.Adapters.Embedding != nil {
			p, err := aiwire.EmbeddingProfile(prov.Config, prov.Adapters)
			if err != nil {
				return nil, err
			}
			ports.QueryEmbedder = &aiwire.QueryEmbedder{P: prov, Profile: p}
		}
		if prov.Adapters.Rerank != nil {
			p, err := aiwire.RerankProfile(prov.Config, prov.Adapters)
			if err != nil {
				return nil, err
			}
			if err := aiwire.CheckPinned(p); err != nil {
				return nil, err
			}
			ports.Reranker = &aiwire.TextReranker{P: prov, Profile: p}
		}
		log.Info("knowledge provider ports enabled", "query_embedder", ports.QueryEmbedder != nil,
			"text_reranker", ports.Reranker != nil, "connection", prov.Config.Connection.Name,
			"loopback_endpoint", prov.Loopback, "ledger_phase", prov.Phase)
	} else {
		log.Info("knowledge provider ports disabled (no providers.config_file): text search unavailable, reranks fall back")
	}
	return knowledgesvc.NewPostgres(pool, ports, semantic.DefaultPolicy(), graph.Options{})
}
