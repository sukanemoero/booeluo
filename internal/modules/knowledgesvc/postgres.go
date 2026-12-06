package knowledgesvc

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sukanemoero/booeluo/internal/infrastructure/postgres"
	"github.com/sukanemoero/booeluo/internal/modules/graph"
	"github.com/sukanemoero/booeluo/internal/modules/rerank"
	"github.com/sukanemoero/booeluo/internal/modules/retrieval"
	"github.com/sukanemoero/booeluo/internal/modules/semantic"
)

// retrievalStore and graphStore combine the PostgreSQL adapters each
// module needs.
type retrievalStore struct {
	*postgres.VectorStore
	*postgres.RetrievalStore
}

type graphStore struct {
	*postgres.VectorStore
	*postgres.GraphStore
}

// Ports are the provider-side dependencies (nil allowed: text queries
// then report capability_unavailable and reranks fall back or fail as
// requested).
type Ports struct {
	QueryEmbedder retrieval.QueryEmbedder
	Reranker      rerank.Reranker
}

// NewPostgres wires the facade over one Processing database pool.
func NewPostgres(pool *pgxpool.Pool, ports Ports, policy semantic.Policy, gopts graph.Options) (*Facade, error) {
	vs := postgres.NewVectorStore(pool)
	sem, err := semantic.New(postgres.NewSemanticStore(pool), policy)
	if err != nil {
		return nil, err
	}
	return New(
		retrieval.New(retrievalStore{vs, postgres.NewRetrievalStore(pool)}, ports.QueryEmbedder, ports.Reranker),
		sem,
		graph.New(graphStore{vs, postgres.NewGraphStore(pool)}, gopts),
	), nil
}
