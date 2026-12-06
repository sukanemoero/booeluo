-- 0019_retrieval_semantic_graph: retrieval candidate sets, rerank runs,
-- entity/graph records, review queue and Atlas projections (S2/S3
-- retrieval + semantic team).
--
-- Pending: kept outside migrations/ until the lead merges it (versions
-- 0015-0019 belong to other teams and LoadMigrations requires contiguous
-- versions). Depends only on 0001-0014.
--
-- Candidate sets and their candidates are immutable: a rerank run refers
-- to stable candidate IDs and keeps its own scores; the original retrieval
-- order and distances are never overwritten. Query text is never stored
-- (digest only).
--
-- Graph records are typed relations with evidence. AI similarity edges
-- belong to a generation (rebuilt and switched as a whole); AI semantic
-- edges are bound to the semantic snapshot that produced them; human
-- edges carry neither and are never touched by a rebuild.

CREATE TABLE retrieval_candidate_sets (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    principal        text        NOT NULL CHECK (principal ~ '^[!-~]{1,128}$'),
    query_kind       text        NOT NULL CHECK (query_kind IN ('text', 'image', 'hybrid')),
    -- Digest of the query text (never the text itself).
    query_digest     bytea       CHECK (octet_length(query_digest) = 32),
    origin_asset_id  uuid,
    origin_revision  integer,
    -- [{space_id, space_fingerprint, query_profile_id, origin}] and the
    -- bounded parameters (top_k, scopes, fusion).
    spaces           jsonb       NOT NULL CHECK (jsonb_typeof(spaces) = 'array' AND jsonb_array_length(spaces) BETWEEN 1 AND 4),
    params           jsonb       NOT NULL CHECK (jsonb_typeof(params) = 'object' AND octet_length(params::text) <= 4096),
    candidate_count  integer     NOT NULL CHECK (candidate_count BETWEEN 0 AND 100),
    created_at       timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (origin_asset_id, origin_revision) REFERENCES asset_revisions (asset_id, revision),
    CHECK ((query_kind = 'image') = (query_digest IS NULL)),
    CHECK ((query_kind = 'text') = (origin_asset_id IS NULL)),
    CHECK (num_nulls(origin_asset_id, origin_revision) IN (0, 2))
);

CREATE INDEX retrieval_candidate_sets_principal_idx ON retrieval_candidate_sets (principal, created_at DESC);

CREATE TRIGGER retrieval_candidate_sets_no_update
    BEFORE UPDATE ON retrieval_candidate_sets
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE retrieval_candidates (
    -- Stable candidate ID referenced by rerank scores and the API.
    id             uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    set_id         uuid             NOT NULL REFERENCES retrieval_candidate_sets (id),
    -- Original retrieval order (0-based).
    ordinal        integer          NOT NULL CHECK (ordinal BETWEEN 0 AND 99),
    asset_id       uuid             NOT NULL,
    asset_revision integer          NOT NULL,
    artifact_id    uuid,
    -- Per-strategy hits: [{space_id, embedding_id, input_scope, rank,
    -- distance, metric}]; raw values, never averaged.
    components     jsonb            NOT NULL CHECK (jsonb_typeof(components) = 'array'
        AND jsonb_array_length(components) BETWEEN 1 AND 8),
    -- Reciprocal-rank fusion score (hybrid only; computed from ranks).
    fusion_score   double precision CHECK (fusion_score > '-Infinity'::double precision AND fusion_score < 'Infinity'::double precision),
    UNIQUE (set_id, ordinal),
    UNIQUE (set_id, asset_id, asset_revision, artifact_id),
    UNIQUE (id, set_id),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision)
);

CREATE TRIGGER retrieval_candidates_no_update
    BEFORE UPDATE ON retrieval_candidates
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE rerank_runs (
    id                     uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    set_id                 uuid        NOT NULL REFERENCES retrieval_candidate_sets (id),
    principal              text        NOT NULL CHECK (principal ~ '^[!-~]{1,128}$'),
    strategy               text        NOT NULL CHECK (strategy IN ('text_query', 'caption_assisted')),
    -- Which capability the request exercised.
    capability             text        NOT NULL CHECK (capability IN ('text_to_text', 'text_to_image', 'text_to_mixed')),
    reranker_profile_id    text        NOT NULL REFERENCES provider_profiles (id),
    query_digest           bytea       NOT NULL CHECK (octet_length(query_digest) = 32),
    -- Caption provenance (caption_assisted only).
    caption_observation_id uuid        REFERENCES observations (id),
    caption_snapshot_id    uuid        REFERENCES semantic_snapshots (id),
    -- succeeded; fallback = the reranker failed and the original ranking
    -- is served (degraded, reported); failed = required rerank failed.
    status                 text        NOT NULL CHECK (status IN ('succeeded', 'fallback', 'failed')),
    error_code             text        CHECK (error_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    error_class            text        CHECK (error_class ~ '^[a-z][a-z0-9_]{0,63}$'),
    required               boolean     NOT NULL,
    score_direction        text        NOT NULL DEFAULT 'higher_is_better' CHECK (score_direction IN ('higher_is_better')),
    candidate_count        integer     NOT NULL CHECK (candidate_count BETWEEN 0 AND 100),
    top_n                  integer     NOT NULL CHECK (top_n BETWEEN 1 AND 100),
    created_at             timestamptz NOT NULL DEFAULT now(),
    CHECK ((strategy = 'caption_assisted') = (caption_observation_id IS NOT NULL)),
    CHECK (caption_snapshot_id IS NULL OR strategy = 'caption_assisted'),
    CHECK ((status = 'succeeded') = (error_code IS NULL)),
    CHECK (status <> 'fallback' OR NOT required),
    CHECK (status <> 'failed' OR required)
);

CREATE INDEX rerank_runs_set_idx ON rerank_runs (set_id, created_at);

CREATE TRIGGER rerank_runs_no_update
    BEFORE UPDATE ON rerank_runs
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE rerank_scores (
    run_id       uuid             NOT NULL REFERENCES rerank_runs (id),
    candidate_id uuid             NOT NULL REFERENCES retrieval_candidates (id),
    rank         integer          NOT NULL CHECK (rank BETWEEN 0 AND 99),
    -- Raw relevance (score kind rerank_relevance); not a probability.
    score        double precision NOT NULL
        CHECK (score > '-Infinity'::double precision AND score < 'Infinity'::double precision),
    PRIMARY KEY (run_id, candidate_id),
    UNIQUE (run_id, rank)
);

CREATE TRIGGER rerank_scores_no_update
    BEFORE UPDATE ON rerank_scores
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Graph nodes: one image node per asset; entity nodes (character, work,
-- artist, style, concept) are candidates until confirmed by a human.
-- Anonymous entity candidates have a stable anon_key and no name.
CREATE TABLE graph_nodes (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    node_type    text        NOT NULL CHECK (node_type IN ('image', 'character', 'work', 'artist', 'style', 'concept')),
    asset_id     uuid        UNIQUE REFERENCES assets (id),
    display_name text        CHECK (length(display_name) BETWEEN 1 AND 256),
    anon_key     bytea       UNIQUE CHECK (octet_length(anon_key) = 32),
    status       text        NOT NULL DEFAULT 'candidate' CHECK (status IN ('candidate', 'confirmed', 'merged', 'rejected')),
    merged_into  uuid        REFERENCES graph_nodes (id),
    origin       text        NOT NULL CHECK (origin IN ('pipeline', 'human', 'booru_source')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CHECK ((node_type = 'image') = (asset_id IS NOT NULL)),
    CHECK ((status = 'merged') = (merged_into IS NOT NULL)),
    CHECK (merged_into IS NULL OR merged_into <> id),
    CHECK (anon_key IS NULL OR (display_name IS NULL AND node_type <> 'image'))
);

CREATE TRIGGER graph_nodes_identity_no_update
    BEFORE UPDATE ON graph_nodes
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('status', 'merged_into', 'updated_at');

-- Aliases are namespaced so same-named characters of different works never
-- collide; the namespace is part of the identity.
CREATE TABLE entity_aliases (
    node_id     uuid        NOT NULL REFERENCES graph_nodes (id),
    namespace   text        NOT NULL CHECK (namespace ~ '^[a-z][a-z0-9_:.-]{0,127}$'),
    alias       text        NOT NULL CHECK (length(alias) BETWEEN 1 AND 256),
    language    text        NOT NULL DEFAULT '' CHECK (language = '' OR language ~ '^[a-z]{2,3}(-[A-Za-z0-9]{2,8})?$'),
    source_kind text        NOT NULL CHECK (source_kind IN ('model', 'computed', 'human', 'booru_source')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (namespace, alias, node_id)
);

CREATE INDEX entity_aliases_node_idx ON entity_aliases (node_id);

CREATE TABLE graph_generations (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    kind         text        NOT NULL CHECK (kind IN ('similarity')),
    space_id     text        NOT NULL REFERENCES vector_spaces (id),
    params       jsonb       NOT NULL CHECK (jsonb_typeof(params) = 'object' AND octet_length(params::text) <= 4096),
    input_digest bytea       NOT NULL CHECK (octet_length(input_digest) = 32),
    status       text        NOT NULL DEFAULT 'building' CHECK (status IN ('building', 'active', 'retired')),
    node_count   integer     NOT NULL DEFAULT 0 CHECK (node_count >= 0),
    edge_count   integer     NOT NULL DEFAULT 0 CHECK (edge_count >= 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    activated_at timestamptz
);

CREATE UNIQUE INDEX graph_generations_one_active ON graph_generations (kind, space_id) WHERE status = 'active';

CREATE TRIGGER graph_generations_identity_no_update
    BEFORE UPDATE ON graph_generations
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('status', 'activated_at', 'node_count', 'edge_count');

CREATE TABLE graph_edges (
    id                   uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    from_node            uuid             NOT NULL REFERENCES graph_nodes (id),
    to_node              uuid             NOT NULL REFERENCES graph_nodes (id),
    relation             text             NOT NULL CHECK (relation IN ('similar_visual', 'similar_semantic', 'depicts',
        'appears_in', 'created_by', 'has_style', 'has_mood', 'co_occurs_with', 'user_related')),
    -- Directed top-K membership is not symmetric even when the distance is.
    directed             boolean          NOT NULL DEFAULT true,
    origin               text             NOT NULL CHECK (origin IN ('ai', 'human', 'booru_source')),
    generation_id        uuid             REFERENCES graph_generations (id),
    semantic_snapshot_id uuid             REFERENCES semantic_snapshots (id),
    status               text             NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'candidate', 'retired', 'rejected')),
    score_kind           text             NOT NULL DEFAULT 'none' CHECK (score_kind IN ('none', 'cosine_similarity',
        'distance', 'rerank_relevance', 'model_confidence_uncalibrated', 'tagger_probability_uncalibrated', 'rank', 'measurement')),
    raw_score            double precision,
    rank                 integer          CHECK (rank >= 0),
    created_by           text             CHECK (created_by ~ '^[!-~]{1,128}$'),
    created_at           timestamptz      NOT NULL DEFAULT now(),
    updated_at           timestamptz      NOT NULL DEFAULT now(),
    CHECK (from_node <> to_node),
    CHECK ((score_kind = 'none') = (raw_score IS NULL)),
    CHECK (raw_score IS NULL OR (raw_score > '-Infinity'::double precision AND raw_score < 'Infinity'::double precision)),
    -- AI edges belong to a generation or a snapshot; human edges to neither.
    CHECK (origin <> 'ai' OR num_nonnulls(generation_id, semantic_snapshot_id) = 1),
    CHECK (origin = 'ai' OR num_nonnulls(generation_id, semantic_snapshot_id) = 0),
    CHECK (origin <> 'human' OR created_by IS NOT NULL)
);

CREATE INDEX graph_edges_from_idx ON graph_edges (from_node) WHERE status IN ('active', 'candidate');
CREATE INDEX graph_edges_to_idx ON graph_edges (to_node) WHERE status IN ('active', 'candidate');
CREATE INDEX graph_edges_generation_idx ON graph_edges (generation_id) WHERE generation_id IS NOT NULL;
CREATE INDEX graph_edges_snapshot_idx ON graph_edges (semantic_snapshot_id) WHERE semantic_snapshot_id IS NOT NULL;
CREATE UNIQUE INDEX graph_edges_generation_key ON graph_edges (generation_id, from_node, to_node, relation)
    WHERE generation_id IS NOT NULL;

CREATE TRIGGER graph_edges_identity_no_update
    BEFORE UPDATE ON graph_edges
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('status', 'updated_at', 'from_node', 'to_node');

CREATE TABLE graph_edge_evidence (
    edge_id    uuid        NOT NULL REFERENCES graph_edges (id),
    relation   text        NOT NULL CHECK (relation IN ('supporting', 'conflicting', 'unobservable')),
    ref_kind   text        NOT NULL CHECK (ref_kind IN ('observation', 'embedding', 'snapshot', 'review_item')),
    ref_id     text        NOT NULL CHECK (ref_id ~ '^[!-~]{1,128}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (edge_id, ref_kind, ref_id, relation)
);

CREATE TRIGGER graph_edge_evidence_no_update
    BEFORE UPDATE ON graph_edge_evidence
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Review queue. subject_key is unique per kind, so a rejected proposal is
-- never proposed again automatically (human corrections prevail).
CREATE TABLE review_items (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    kind           text        NOT NULL CHECK (kind IN ('entity_merge', 'entity_link')),
    subject_key    bytea       NOT NULL CHECK (octet_length(subject_key) = 32),
    node_a         uuid        REFERENCES graph_nodes (id),
    node_b         uuid        REFERENCES graph_nodes (id),
    asset_id       uuid,
    asset_revision integer,
    payload        jsonb       NOT NULL CHECK (jsonb_typeof(payload) = 'object' AND octet_length(payload::text) <= 8192),
    state          text        NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'approved', 'rejected')),
    decided_by     text        CHECK (decided_by ~ '^[!-~]{1,128}$'),
    decided_at     timestamptz,
    decision_note  text        CHECK (length(decision_note) <= 512),
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (kind, subject_key),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision),
    CHECK ((state = 'open') = (decided_by IS NULL)),
    CHECK ((state = 'open') = (decided_at IS NULL)),
    CHECK (kind <> 'entity_merge' OR (node_a IS NOT NULL AND node_b IS NOT NULL AND node_a <> node_b))
);

CREATE INDEX review_items_open_idx ON review_items (created_at, id) WHERE state = 'open';

CREATE TRIGGER review_items_identity_no_update
    BEFORE UPDATE ON review_items
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('state', 'decided_by', 'decided_at', 'decision_note');

-- Append-only history of human entity decisions (merge, split, ...).
CREATE TABLE entity_history (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    action         text        NOT NULL CHECK (action IN ('merge', 'split', 'confirm', 'reject')),
    node_id        uuid        NOT NULL REFERENCES graph_nodes (id),
    other_node_id  uuid        REFERENCES graph_nodes (id),
    principal      text        NOT NULL CHECK (principal ~ '^[!-~]{1,128}$'),
    review_item_id uuid        REFERENCES review_items (id),
    details        jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(details) = 'object' AND octet_length(details::text) <= 8192),
    created_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX entity_history_node_idx ON entity_history (node_id, created_at);

CREATE TRIGGER entity_history_no_update
    BEFORE UPDATE ON entity_history
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Atlas: a projection of one space for exploration (never identity
-- evidence). Identity = space + algorithm + params + input digest. Below
-- the minimum point count the projection is recorded as insufficient_data
-- and has no points.
CREATE TABLE atlas_projections (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id      text        NOT NULL REFERENCES vector_spaces (id),
    algorithm     text        NOT NULL CHECK (algorithm ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    params        jsonb       NOT NULL CHECK (jsonb_typeof(params) = 'object' AND octet_length(params::text) <= 4096),
    params_digest bytea       NOT NULL CHECK (octet_length(params_digest) = 32),
    input_digest  bytea       NOT NULL CHECK (octet_length(input_digest) = 32),
    status        text        NOT NULL CHECK (status IN ('ready', 'insufficient_data')),
    input_count   integer     NOT NULL CHECK (input_count >= 0),
    min_points    integer     NOT NULL CHECK (min_points >= 1),
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (space_id, algorithm, params_digest, input_digest),
    CHECK (status <> 'ready' OR input_count >= min_points)
);

CREATE TRIGGER atlas_projections_no_update
    BEFORE UPDATE ON atlas_projections
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE atlas_points (
    projection_id  uuid             NOT NULL REFERENCES atlas_projections (id),
    embedding_id   uuid             NOT NULL REFERENCES embedding_vectors (id),
    asset_id       uuid             NOT NULL,
    asset_revision integer          NOT NULL,
    x              double precision NOT NULL CHECK (x > '-Infinity'::double precision AND x < 'Infinity'::double precision),
    y              double precision NOT NULL CHECK (y > '-Infinity'::double precision AND y < 'Infinity'::double precision),
    PRIMARY KEY (projection_id, embedding_id)
);

CREATE TRIGGER atlas_points_no_update
    BEFORE UPDATE ON atlas_points
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();
