package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/budget"
	"github.com/sukanemoero/booeluo/internal/infrastructure/natsjs"
	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/aiwire"
	"github.com/sukanemoero/booeluo/internal/modules/embedding"
	"github.com/sukanemoero/booeluo/internal/runtime/worker"
)

type representationRuntime struct {
	name    string
	profile jobs.Profile
	runtime *worker.Runtime
}

func startRepresentations(ctx context.Context, pool *pgxpool.Pool, conn *natsjs.Conn, profiles *postgres.ProfileStore,
	prov *aiwire.Runtime, opts worker.Options, log *slog.Logger) ([]representationRuntime, error) {
	var out []representationRuntime
	vs := postgres.NewVectorStore(pool)
	for _, rep := range prov.Representations {
		step, consumer := "", ""
		switch rep.Name {
		case "semantic":
			step, consumer = jobs.P2EmbedSemanticStep, natsjs.EmbedSemanticConsumer
		case "affective":
			step, consumer = jobs.P2EmbedAffectiveStep, natsjs.EmbedAffectiveConsumer
		default:
			return nil, fmt.Errorf("unknown representation binding")
		}
		if err := verifyProfile(ctx, profiles, rep.Profile); err != nil {
			return nil, err
		}
		sp, fp, err := vs.Space(ctx, rep.Space.ID)
		if err != nil {
			return nil, fmt.Errorf("representation space is not provisioned (run migrate): %w", err)
		}
		if sp.Fingerprint() != fp || fp != rep.Space.Fingerprint() {
			return nil, fmt.Errorf("%w: representation space fingerprint mismatch", jobs.ErrConflict)
		}
		m, err := vs.Member(ctx, sp.ID, rep.Profile.ID)
		if err != nil {
			return nil, err
		}
		if m.Role != rep.Member.Role || len(m.Scopes) != 1 || m.Scopes[0] != rep.Member.Scopes[0] {
			return nil, fmt.Errorf("%w: representation space member mismatch", jobs.ErrConflict)
		}
		ec := rep.Config
		handler, err := embedding.NewVectorHandler(embedding.VectorOptions{StepName: step, Profile: rep.Profile, Space: sp,
			Revisions: postgres.NewAttributesStore(pool), Profiles: profiles, Embedder: rep.Adapter, Guard: rep.Conn.Guard(), Commit: vs,
			Transfer: postgres.NewTransferStore(pool), Reuse: vs, InputBuilder: embedding.SnapshotBuilder{Name: rep.Name, Snapshots: postgres.NewSemanticStore(pool).Evidence()},
			Routing: ec.Routing, Upstream: ec.Routing.Upstream(), Price: ec.Prices.Snapshot, Bounds: budget.FormatBounds("dimensions", ec.Dimensions), Log: log})
		if err != nil {
			return nil, err
		}
		src, err := natsjs.NewPullConsumer(ctx, conn.JetStream(), natsjs.JobsStream, consumer)
		if err != nil {
			return nil, err
		}
		rt, err := worker.New(src, postgres.NewStepStore(pool), postgres.NewJobStore(pool), handler, opts)
		if err != nil {
			return nil, err
		}
		out = append(out, representationRuntime{name: rep.Name, profile: rep.Profile, runtime: rt})
	}
	return out, nil
}
