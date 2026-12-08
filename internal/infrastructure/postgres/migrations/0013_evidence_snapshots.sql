-- 0013_evidence_snapshots: source-aware observations, evidence links and
-- immutable semantic snapshots (S1; internal/core/evidence).
--
-- Raw scores keep their kind and are never averaged across kinds.
-- Observations are immutable except for their lifecycle (superseded,
-- rejected by a human, deleted with their revision). A snapshot binds a
-- fixed set of adopted observations under a policy version; new evidence
-- or a correction creates a new version.

CREATE TABLE observations (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id       uuid        NOT NULL,
    asset_revision integer     NOT NULL,
    source_sha256  bytea       NOT NULL CHECK (octet_length(source_sha256) = 32),
    -- Optional region artifact the observation is about.
    artifact_id    uuid,
    kind           text        NOT NULL CHECK (kind IN ('classification', 'caption', 'tag', 'technical_tag',
        'comparison', 'ocr_text', 'entity_candidate', 'region')),
    source_kind    text        NOT NULL CHECK (source_kind IN ('model', 'computed', 'human', 'booru_source',
        'pipeline_readback')),
    -- Provider profile ID, algorithm version or human principal.
    source_ref     text        NOT NULL CHECK (source_ref ~ '^[!-~]{1,128}$'),
    request_ref    text        CHECK (request_ref ~ '^[!-~]{1,128}$'),
    value          jsonb       NOT NULL CHECK (jsonb_typeof(value) = 'object' AND octet_length(value::text) <= 65536),
    score_kind     text        NOT NULL DEFAULT 'none' CHECK (score_kind IN ('none', 'cosine_similarity', 'distance',
        'rerank_relevance', 'model_confidence_uncalibrated', 'tagger_probability_uncalibrated', 'rank', 'measurement')),
    raw_score      double precision,
    lifecycle      text        NOT NULL DEFAULT 'active' CHECK (lifecycle IN ('active', 'superseded', 'rejected', 'deleted')),
    job_id         uuid        REFERENCES jobs (id),
    step_id        uuid        REFERENCES job_steps (id),
    attempt        integer     CHECK (attempt >= 1),
    fencing_token  bigint      CHECK (fencing_token >= 1),
    created_at     timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision, source_sha256)
        REFERENCES asset_storage (asset_id, asset_revision, stored_sha256),
    FOREIGN KEY (artifact_id, asset_id, asset_revision) REFERENCES artifacts (id, asset_id, asset_revision),
    CHECK ((score_kind = 'none') = (raw_score IS NULL)),
    -- Finite (NaN sorts above Infinity in PostgreSQL).
    CHECK (raw_score IS NULL OR (raw_score > '-Infinity'::double precision AND raw_score < 'Infinity'::double precision))
);

CREATE INDEX observations_revision_idx ON observations (asset_id, asset_revision, kind) WHERE lifecycle = 'active';

CREATE TRIGGER observations_identity_no_update
    BEFORE UPDATE ON observations
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('lifecycle');

CREATE TABLE observation_evidence (
    observation_id uuid        NOT NULL REFERENCES observations (id),
    relation       text        NOT NULL CHECK (relation IN ('supporting', 'conflicting', 'unobservable')),
    ref_kind       text        NOT NULL CHECK (ref_kind IN ('observation', 'artifact', 'embedding', 'asset_revision', 'booru_post')),
    ref_id         text        NOT NULL CHECK (ref_id ~ '^[!-~]{1,128}$'),
    note           text        NOT NULL DEFAULT '' CHECK (length(note) <= 512),
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (observation_id, ref_kind, ref_id, relation)
);

CREATE TRIGGER observation_evidence_no_update
    BEFORE UPDATE ON observation_evidence
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE semantic_snapshots (
    id                   uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id             uuid        NOT NULL,
    asset_revision       integer     NOT NULL,
    source_sha256        bytea       NOT NULL CHECK (octet_length(source_sha256) = 32),
    snapshot_version     integer     NOT NULL CHECK (snapshot_version >= 1),
    policy_version       text        NOT NULL CHECK (policy_version ~ '^[!-~]{1,128}$'),
    -- evidence.Snapshot.InputDigest. Not unique: the same inputs may be
    -- adopted again after a different intermediate version.
    input_digest         bytea       NOT NULL CHECK (octet_length(input_digest) = 32),
    content              jsonb       NOT NULL CHECK (jsonb_typeof(content) = 'object' AND octet_length(content::text) <= 131072),
    previous_snapshot_id uuid        REFERENCES semantic_snapshots (id),
    job_id               uuid        REFERENCES jobs (id),
    step_id              uuid        REFERENCES job_steps (id),
    attempt              integer     CHECK (attempt >= 1),
    fencing_token        bigint      CHECK (fencing_token >= 1),
    created_at           timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision, source_sha256)
        REFERENCES asset_storage (asset_id, asset_revision, stored_sha256),
    UNIQUE (asset_id, asset_revision, snapshot_version),
    -- Target of foreign keys that bind a snapshot to the same revision.
    UNIQUE (id, asset_id, asset_revision),
    CHECK ((snapshot_version = 1) = (previous_snapshot_id IS NULL))
);

CREATE INDEX semantic_snapshots_digest_idx ON semantic_snapshots (asset_id, asset_revision, input_digest);

CREATE TRIGGER semantic_snapshots_no_update
    BEFORE UPDATE ON semantic_snapshots
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE semantic_snapshot_observations (
    snapshot_id    uuid NOT NULL REFERENCES semantic_snapshots (id),
    observation_id uuid NOT NULL REFERENCES observations (id),
    PRIMARY KEY (snapshot_id, observation_id)
);

CREATE INDEX semantic_snapshot_observations_obs_idx ON semantic_snapshot_observations (observation_id);

-- Enriched embeddings bind a snapshot of the same revision.
ALTER TABLE embedding_vectors ADD CONSTRAINT embedding_vectors_snapshot_fkey
    FOREIGN KEY (semantic_snapshot_id, asset_id, asset_revision)
    REFERENCES semantic_snapshots (id, asset_id, asset_revision);
