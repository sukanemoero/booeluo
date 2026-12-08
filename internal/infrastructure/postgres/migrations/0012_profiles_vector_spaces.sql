-- 0012_profiles_vector_spaces: capability profiles, vector spaces and
-- scoped embeddings (S1).
--
-- provider_profiles gains the non-embedding capabilities (vision, rerank,
-- comparison, detection, ocr, tagger). Only embedding profiles have a
-- dimension. connection / contract_version / params extend the immutable
-- identity (jobs.Profile; profile.v2 fingerprint); existing rows keep them
-- NULL and their profile.v1 fingerprint.
--
-- vector_spaces are immutable, verified-compatible coordinate systems;
-- vector_space_members bind embedding profiles into a space with a role.
-- embedding_vectors stores full-image, region, text and enriched vectors
-- keyed by (space, profile, input key) (internal/core/vectors). The P0
-- embeddings table is unchanged and keeps serving the mock plan.

ALTER TABLE provider_profiles DROP CONSTRAINT provider_profiles_capability_check;
ALTER TABLE provider_profiles ADD CONSTRAINT provider_profiles_capability_check
    CHECK (capability IN ('embedding', 'vision', 'rerank', 'comparison', 'detection', 'ocr', 'tagger'));
ALTER TABLE provider_profiles ALTER COLUMN dimension DROP NOT NULL;
ALTER TABLE provider_profiles
    ADD CONSTRAINT provider_profiles_dimension_capability_check
        CHECK ((capability = 'embedding') = (dimension IS NOT NULL)),
    -- Named provider connection from configuration (no endpoint or secret).
    ADD COLUMN connection       text CHECK (connection ~ '^[a-z][a-z0-9_-]{0,62}$'),
    ADD COLUMN contract_version text CHECK (contract_version ~ '^[!-~]{1,128}$'),
    -- Canonical JSON object text (jobs.CanonicalParams); stored as text so
    -- the fingerprinted bytes round-trip exactly.
    ADD COLUMN params           text CHECK (length(params) <= 8192 AND jsonb_typeof(params::jsonb) = 'object');

CREATE TABLE vector_spaces (
    id            text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    dimension     integer     NOT NULL CHECK (dimension BETWEEN 1 AND 16000),
    metric        text        NOT NULL CHECK (metric IN ('cosine', 'l2', 'inner_product')),
    normalization text        NOT NULL CHECK (normalization IN ('none', 'l2')),
    description   text        NOT NULL DEFAULT '' CHECK (length(description) <= 512),
    -- vectors.Space.Fingerprint.
    fingerprint   bytea       NOT NULL CHECK (octet_length(fingerprint) = 32),
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (id, dimension)
);

CREATE TRIGGER vector_spaces_no_update
    BEFORE UPDATE ON vector_spaces
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE vector_space_members (
    space_id     text        NOT NULL,
    dimension    integer     NOT NULL,
    profile_id   text        NOT NULL,
    role         text        NOT NULL CHECK (role IN ('query', 'document', 'both')),
    input_scopes text[]      NOT NULL CHECK (
        cardinality(input_scopes) BETWEEN 1 AND 4
        AND input_scopes <@ ARRAY['full', 'region', 'text', 'enriched']::text[]),
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (space_id, profile_id),
    FOREIGN KEY (space_id, dimension) REFERENCES vector_spaces (id, dimension),
    -- Only embedding profiles have a dimension, and it must be the space's.
    FOREIGN KEY (profile_id, dimension) REFERENCES provider_profiles (id, dimension)
);

CREATE TRIGGER vector_space_members_no_update
    BEFORE UPDATE ON vector_space_members
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE embedding_vectors (
    id                   uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    space_id             text        NOT NULL,
    profile_id           text        NOT NULL,
    dimension            integer     NOT NULL,
    input_scope          text        NOT NULL CHECK (input_scope IN ('full', 'region', 'text', 'enriched')),
    -- vectors.Input.Key: canonical digest of every input reference below.
    input_key            bytea       NOT NULL CHECK (octet_length(input_key) = 32),
    asset_id             uuid,
    asset_revision       integer,
    source_sha256        bytea       CHECK (octet_length(source_sha256) = 32),
    artifact_id          uuid,
    -- Foreign key added by 0013 (semantic_snapshots).
    semantic_snapshot_id uuid,
    text_digest          bytea       CHECK (octet_length(text_digest) = 32),
    text_kind            text        CHECK (text_kind IN ('caption', 'tags', 'query', 'snapshot')),
    embedding            vector      NOT NULL,
    lifecycle            text        NOT NULL DEFAULT 'active' CHECK (lifecycle IN ('active', 'invalidated', 'deleted')),
    job_id               uuid        REFERENCES jobs (id),
    step_id              uuid        REFERENCES job_steps (id),
    attempt              integer     CHECK (attempt >= 1),
    fencing_token        bigint      CHECK (fencing_token >= 1),
    created_at           timestamptz NOT NULL DEFAULT now(),
    UNIQUE (space_id, profile_id, input_key),
    FOREIGN KEY (space_id, profile_id) REFERENCES vector_space_members (space_id, profile_id),
    FOREIGN KEY (space_id, dimension) REFERENCES vector_spaces (id, dimension),
    FOREIGN KEY (asset_id, asset_revision, source_sha256)
        REFERENCES asset_storage (asset_id, asset_revision, stored_sha256),
    FOREIGN KEY (artifact_id, asset_id, asset_revision) REFERENCES artifacts (id, asset_id, asset_revision),
    CHECK (vector_dims(embedding) = dimension),
    CHECK (num_nulls(asset_id, asset_revision, source_sha256) IN (0, 3)),
    CHECK ((text_digest IS NULL) = (text_kind IS NULL)),
    -- Each scope has exactly the references it needs (vectors.Input.Validate).
    CHECK (CASE input_scope
        WHEN 'full' THEN asset_id IS NOT NULL AND semantic_snapshot_id IS NULL AND text_digest IS NULL
        WHEN 'region' THEN asset_id IS NOT NULL AND artifact_id IS NOT NULL
                           AND semantic_snapshot_id IS NULL AND text_digest IS NULL
        WHEN 'text' THEN text_digest IS NOT NULL AND artifact_id IS NULL AND semantic_snapshot_id IS NULL
        WHEN 'enriched' THEN asset_id IS NOT NULL AND semantic_snapshot_id IS NOT NULL AND artifact_id IS NULL
        ELSE false END)
);

-- Exact search scans one space's active rows.
CREATE INDEX embedding_vectors_space_idx ON embedding_vectors (space_id, input_scope) WHERE lifecycle = 'active';
CREATE INDEX embedding_vectors_revision_idx ON embedding_vectors (asset_id, asset_revision) WHERE asset_id IS NOT NULL;

CREATE TRIGGER embedding_vectors_identity_no_update
    BEFORE UPDATE ON embedding_vectors
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('lifecycle');
