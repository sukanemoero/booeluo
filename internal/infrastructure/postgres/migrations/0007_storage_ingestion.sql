-- 0007_storage_ingestion: permanent image storage in the Booru (P1 B3).
--
-- A staged_upload input (plan p1-storage-v1) is uploaded to a Booru
-- instance by the ingestion worker through the Booru HTTP API, verified by
-- reading the stored original back, and bound to the post. Processing
-- never writes the Booru's own tables or files.
--
-- Hashes are kept separately: asset_storage.upload_sha256 is the submitted
-- content (= asset_revisions.sha256), stored_sha256 the bytes read back from
-- the Booru, booru_md5 the digest the Booru reports. They may legitimately
-- differ (Moebooru strips JPEG metadata segments); transformed records it.

-- New input source type: retained uploads for permanent storage. staged_mock
-- (P0) keeps its rules.
ALTER TABLE assets DROP CONSTRAINT assets_source_type_check;
ALTER TABLE assets ADD CONSTRAINT assets_source_type_check
    CHECK (source_type IN ('fixture', 'staged_mock', 'staged_upload'));
ALTER TABLE assets DROP CONSTRAINT assets_owner_principal_check;
ALTER TABLE assets ADD CONSTRAINT assets_owner_principal_check CHECK (
    owner_principal IS NULL
    OR (source_type IN ('staged_mock', 'staged_upload') AND owner_principal ~ '^[!-~]{1,128}$')
);

-- The ingestion worker writes heartbeats.
ALTER TABLE service_heartbeats DROP CONSTRAINT service_heartbeats_role_check;
ALTER TABLE service_heartbeats ADD CONSTRAINT service_heartbeats_role_check
    CHECK (role IN ('api', 'coordinator', 'outbox', 'worker-embedding', 'worker-ingestion'));

-- Booru collections, by stable logical identity (booru.instance_id). No
-- endpoint or credential is stored: the endpoint may change without
-- changing the collection.
CREATE TABLE booru_instances (
    id         text        PRIMARY KEY CHECK (id ~ '^[a-z][a-z0-9_-]{0,62}$'),
    kind       text        NOT NULL CHECK (kind IN ('moebooru')),
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Booru posts known to Processing. External post IDs are unique only
-- within an instance.
CREATE TABLE booru_posts (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    booru_instance_id text        NOT NULL REFERENCES booru_instances (id),
    external_post_id  bigint      NOT NULL CHECK (external_post_id > 0),
    created_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (booru_instance_id, external_post_id)
);

-- Durable upload operation: one per input per instance, independent of
-- jobs, attempts and retries. send_count counts sends recorded before the
-- HTTP request (a send may have reached the Booru even when no response
-- arrived).
CREATE TABLE booru_upload_operations (
    id                 uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id           uuid        NOT NULL,
    asset_revision     integer     NOT NULL,
    booru_instance_id  text        NOT NULL REFERENCES booru_instances (id),
    state              text        NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'sending', 'uncertain', 'uploaded', 'verified', 'failed', 'unresolved')),
    send_count         integer     NOT NULL DEFAULT 0 CHECK (send_count >= 0),
    -- Sends since the last operator reconcile (JobStore.ReconcileStorage):
    -- the per-budget count ingestion.max_sends is compared with. send_count
    -- stays cumulative.
    sends_since_reconcile integer  NOT NULL DEFAULT 0 CHECK (sends_since_reconcile >= 0),
    reconcile_count    integer     NOT NULL DEFAULT 0 CHECK (reconcile_count >= 0),
    last_send_at       timestamptz,
    last_fencing_token bigint,
    external_post_id   bigint      CHECK (external_post_id > 0),
    provenance         text        CHECK (provenance IN ('created', 'duplicate_existing', 'reconciled')),
    error_code         text        CHECK (error_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    evidence           jsonb       CHECK (octet_length(evidence::text) <= 4096),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision),
    UNIQUE (asset_id, asset_revision, booru_instance_id),
    CHECK (state NOT IN ('uploaded', 'verified') OR external_post_id IS NOT NULL),
    CHECK (sends_since_reconcile <= send_count)
);

-- Storage of one asset revision: at most one record, hence at most one
-- effective post binding, per revision (primary key). A post may back
-- several revisions (identical content uploaded twice).
CREATE TABLE asset_storage (
    asset_id          uuid        NOT NULL,
    asset_revision    integer     NOT NULL,
    booru_instance_id text        NOT NULL REFERENCES booru_instances (id),
    state             text        NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'uploading', 'uncertain', 'verification_pending', 'stored', 'failed', 'unresolved')),
    booru_post_id     uuid        REFERENCES booru_posts (id),
    upload_sha256     bytea       NOT NULL CHECK (octet_length(upload_sha256) = 32),
    upload_size       bigint      NOT NULL CHECK (upload_size > 0),
    media_type        text        NOT NULL CHECK (media_type IN ('image/png', 'image/jpeg')),
    stored_sha256     bytea       CHECK (octet_length(stored_sha256) = 32),
    stored_size       bigint      CHECK (stored_size > 0),
    booru_md5         text        CHECK (booru_md5 ~ '^[0-9a-f]{32}$'),
    transformed       boolean,
    provenance        text        CHECK (provenance IN ('created', 'duplicate_existing', 'reconciled')),
    unresolved_reason text        CHECK (length(unresolved_reason) <= 512),
    staging_released  boolean     NOT NULL DEFAULT false,
    verified_at       timestamptz,
    -- Provenance of the committing attempt (like embeddings).
    job_id            uuid        REFERENCES jobs (id),
    step_id           uuid        REFERENCES job_steps (id),
    attempt           integer,
    fencing_token     bigint,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (asset_id, asset_revision),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision),
    -- A stored record is complete and verified; transformed follows the
    -- hashes; staging is released only after verified storage.
    CHECK (state <> 'stored' OR (booru_post_id IS NOT NULL AND stored_sha256 IS NOT NULL AND stored_size IS NOT NULL
                                 AND booru_md5 IS NOT NULL AND verified_at IS NOT NULL AND provenance IS NOT NULL)),
    CHECK (transformed IS NULL OR stored_sha256 IS NOT NULL),
    CHECK (transformed IS NULL OR transformed = (stored_sha256 IS DISTINCT FROM upload_sha256)),
    CHECK (NOT staging_released OR state = 'stored')
);

CREATE INDEX asset_storage_post_idx ON asset_storage (booru_post_id) WHERE booru_post_id IS NOT NULL;
CREATE INDEX asset_storage_state_idx ON asset_storage (state) WHERE state <> 'stored';
