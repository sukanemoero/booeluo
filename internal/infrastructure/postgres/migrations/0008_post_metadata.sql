-- 0008_post_metadata: source metadata of Booru posts (P1 B4).
--
-- Snapshots belong to the post identity (booru_posts) and are shared by
-- every asset revision bound to the post; access is decided per asset.
-- A snapshot is identified by the digest of its canonical source fields
-- (internal/core/metadata): an identical observation creates no version.
-- Metadata versions are independent of image content revisions.

-- The metadata worker writes heartbeats.
ALTER TABLE service_heartbeats DROP CONSTRAINT service_heartbeats_role_check;
ALTER TABLE service_heartbeats ADD CONSTRAINT service_heartbeats_role_check
    CHECK (role IN ('api', 'coordinator', 'outbox', 'worker-embedding', 'worker-ingestion', 'worker-metadata'));

CREATE TABLE booru_post_metadata (
    booru_post_id      uuid        NOT NULL REFERENCES booru_posts (id),
    metadata_version   integer     NOT NULL CHECK (metadata_version >= 1),
    digest             bytea       NOT NULL CHECK (octet_length(digest) = 32),
    -- Source fields as reported (bounded; untrusted data).
    tags               text[]      NOT NULL CHECK (cardinality(tags) <= 1000),
    -- The effective bound is the store's 262144 bytes of compact JSON
    -- (metadata.MaxTagTypesBytes); this CHECK is a generous backstop because
    -- PostgreSQL renders jsonb text with extra spaces.
    tag_types          jsonb       NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(tag_types) = 'object'
                                                                      AND octet_length(tag_types::text) <= 524288),
    source             text        NOT NULL DEFAULT '' CHECK (length(source) <= 1000),
    rating             text        NOT NULL CHECK (rating IN ('s', 'q', 'e', '')),
    post_status        text        NOT NULL CHECK (post_status IN ('active', 'pending', 'flagged', 'deleted', '')),
    width              integer     NOT NULL CHECK (width >= 0),
    height             integer     NOT NULL CHECK (height >= 0),
    file_size          bigint      NOT NULL CHECK (file_size >= 0),
    file_ext           text        NOT NULL CHECK (length(file_ext) <= 16),
    booru_md5          text        NOT NULL CHECK (booru_md5 ~ '^[0-9a-f]{32}$'),
    upstream_created_at timestamptz,
    upstream_updated_at timestamptz,
    change_seq         bigint      NOT NULL DEFAULT 0 CHECK (change_seq >= 0),
    -- First and last time this exact snapshot was observed.
    first_observed_at  timestamptz NOT NULL DEFAULT now(),
    last_observed_at   timestamptz NOT NULL DEFAULT now(),
    -- Database time at which the Booru read that created this version
    -- started (metadata.Target ReadAt). A different observation whose read
    -- started earlier, with no upstream signal ordering it, is stale and
    -- never replaces this version (metadata.Superseded).
    fetch_started_at   timestamptz NOT NULL DEFAULT now(),
    -- Provenance of the attempt that created the version.
    job_id             uuid        REFERENCES jobs (id),
    step_id            uuid        REFERENCES job_steps (id),
    attempt            integer,
    fencing_token      bigint,
    PRIMARY KEY (booru_post_id, metadata_version)
);

-- A digest is not unique per post: a post edited A -> B -> A records
-- versions 1, 2 and 3 (versions only grow). Idempotency compares a new
-- observation with the post's current version under the booru_posts row
-- lock; this index serves digest lookups.
CREATE INDEX booru_post_metadata_digest_idx ON booru_post_metadata (booru_post_id, digest);

-- The post's current snapshot.
ALTER TABLE booru_posts ADD COLUMN current_metadata_version integer CHECK (current_metadata_version >= 1);

-- Metadata availability per asset revision (the per-asset view of the
-- post's snapshots; stale is derived on read).
CREATE TABLE asset_metadata (
    asset_id          uuid        NOT NULL,
    asset_revision    integer     NOT NULL,
    booru_post_id     uuid        NOT NULL REFERENCES booru_posts (id),
    state             text        NOT NULL DEFAULT 'not_acquired'
        CHECK (state IN ('not_acquired', 'available', 'failed', 'content_conflict')),
    metadata_version  integer,
    last_attempt_at   timestamptz,
    last_success_at   timestamptz,
    error_code        text        CHECK (error_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    conflict_md5      text        CHECK (conflict_md5 ~ '^[0-9a-f]{32}$'),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (asset_id, asset_revision),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_storage (asset_id, asset_revision),
    FOREIGN KEY (booru_post_id, metadata_version) REFERENCES booru_post_metadata (booru_post_id, metadata_version),
    CHECK (state <> 'available' OR (metadata_version IS NOT NULL AND last_success_at IS NOT NULL)),
    CHECK (state <> 'content_conflict' OR conflict_md5 IS NOT NULL)
);

CREATE INDEX asset_metadata_post_idx ON asset_metadata (booru_post_id);
CREATE INDEX asset_metadata_state_idx ON asset_metadata (state) WHERE state <> 'available';
