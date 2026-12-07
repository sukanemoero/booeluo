package main

// p2 semantic steps hosted by worker-embedding when providers.config_file
// is set (integration C1): embed_image (the real whole-image embedding of
// the stored revision's whole-jpeg-1536.v1 derivative through the budget
// gate, committed with the step in one fenced transaction) and index
// (verifies the committed vector and rebuilds the space's similarity
// generation).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/artifactfs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/budget"
	"github.com/sukanemoero/booeluo/internal/infrastructure/derivatives"
	"github.com/sukanemoero/booeluo/internal/infrastructure/natsjs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/aiwire"
	"github.com/sukanemoero/booeluo/internal/modules/embedding"
	"github.com/sukanemoero/booeluo/internal/modules/graph"
	"github.com/sukanemoero/booeluo/internal/modules/knowledgesvc"
	"github.com/sukanemoero/booeluo/internal/modules/semanticsteps"
	"github.com/sukanemoero/booeluo/internal/runtime/worker"
)

type p2Runtimes struct {
	embed, index *worker.Runtime
	profile      jobs.Profile
	arts         *artifactfs.Store
}

func (p *p2Runtimes) close() { _ = p.arts.Close() }

// stepCompleter adapts StepStore.CompleteStep to semanticsteps.Completer.
type stepCompleter struct{ s *postgres.StepStore }

func (c stepCompleter) Complete(ctx context.Context, l jobs.Lease, out json.RawMessage) error {
	_, err := c.s.CompleteStep(ctx, l, postgres.StepResult{Output: out})
	return err
}

// vectorLookup reads the vector embed_image committed.
type vectorLookup struct{ v *postgres.VectorStore }

func (l vectorLookup) StepVector(ctx context.Context, job jobs.Job) (string, string, error) {
	sv, err := l.v.JobStepVector(ctx, job, jobs.P2EmbedImageStep)
	return sv.VectorID, sv.SpaceID, err
}

func startP2(ctx context.Context, cfg *config.Config, pool *pgxpool.Pool, conn *natsjs.Conn, profiles *postgres.ProfileStore,
	opts worker.Options, log *slog.Logger) (*p2Runtimes, error) {
	if cfg.Providers.ArtifactRoot == "" {
		return nil, errors.New("providers.artifact_root is required when providers.config_file is set (embed_image reads stored derivatives)")
	}
	prov, err := aiwire.Open(ctx, cfg.Providers, postgres.NewProviderRequestStore(pool), log)
	if err != nil {
		return nil, err
	}
	profile, err := aiwire.EmbeddingProfile(prov.Config, prov.Adapters)
	if err != nil {
		return nil, err
	}
	if err := verifyProfile(ctx, profiles, profile); err != nil {
		return nil, err
	}
	vs := postgres.NewVectorStore(pool)
	sp, fp, err := vs.Space(ctx, jobs.P2VisualSpaceID)
	if err != nil {
		return nil, fmt.Errorf("vector space %q (run migrate -seed-profiles): %w", jobs.P2VisualSpaceID, err)
	}
	if sp.Fingerprint() != fp || sp.Fingerprint() != aiwire.VisualSpace().Fingerprint() {
		return nil, fmt.Errorf("%w: registered vector space %q differs from the pinned space", jobs.ErrConflict, sp.ID)
	}
	arts, err := artifactfs.Open(cfg.Providers.ArtifactRoot)
	if err != nil {
		return nil, fmt.Errorf("open artifact root: %w", err)
	}
	out := &p2Runtimes{profile: profile, arts: arts}
	fail := func(err error) (*p2Runtimes, error) {
		_ = arts.Close()
		return nil, err
	}
	attrs := postgres.NewAttributesStore(pool)
	steps := postgres.NewStepStore(pool)
	ec := prov.Config.Embedding
	eh, err := embedding.NewVectorHandler(embedding.VectorOptions{
		StepName: jobs.P2EmbedImageStep, Profile: profile, Space: sp, Revisions: attrs,
		Derivatives: &derivatives.Source{Artifacts: attrs, Files: arts}, Profiles: profiles,
		Embedder: prov.Adapters.Embedding, Guard: prov.Guard(), Commit: vs, Transfer: postgres.NewTransferStore(pool),
		Routing: ec.Routing, Upstream: ec.Routing.Upstream(), Price: ec.Prices.Snapshot,
		Bounds: budget.FormatBounds("dimensions", ec.Dimensions), Log: log,
	})
	if err != nil {
		return fail(err)
	}
	esrc, err := natsjs.NewPullConsumer(ctx, conn.JetStream(), natsjs.JobsStream, natsjs.EmbedImageConsumer)
	if err != nil {
		return fail(err)
	}
	if out.embed, err = worker.New(esrc, steps, postgres.NewJobStore(pool), eh, opts); err != nil {
		return fail(err)
	}
	ih := &semanticsteps.IndexHandler{Vectors: vectorLookup{vs}, Similarity: knowledgesvc.NewGraphService(pool, graph.Options{}),
		Complete: stepCompleter{steps}, Log: log}
	isrc, err := natsjs.NewPullConsumer(ctx, conn.JetStream(), natsjs.JobsStream, natsjs.IndexConsumer)
	if err != nil {
		return fail(err)
	}
	if out.index, err = worker.New(isrc, steps, postgres.NewJobStore(pool), ih, opts); err != nil {
		return fail(err)
	}
	log.Info("p2 embed_image and index steps enabled", "profile_id", profile.ID, "space_id", sp.ID,
		"connection", prov.Config.Connection.Name, "loopback_endpoint", prov.Loopback, "ledger_phase", prov.Phase)
	return out, nil
}
