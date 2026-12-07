-- 0101_lifecycle (S5, pending: the lead renumbers it at merge).
--
-- Integrity watchdog state. The watchdog only reads (Booru API, stored
-- originals) and records evidence; it never deletes an original. A status
-- other than 'active' is adopted only after several consecutive
-- observations behind a passed health gate; a confirmed deletion goes
-- through lifecycle.Service.ConfirmDeletion, which bumps the asset
-- generation and invalidates derived, readable data in one transaction.
--
-- Status vocabulary (internal/modules/lifecycle):
--   active            post present, original readable, digest equal
--   missing           post present, original confirmed absent, storage healthy
--   changed           post present, stored digest differs (changed or corrupted): quarantined
--   deletion_pending  the Booru reports the post deleted; awaiting an intent or operator confirmation
--   deleted           confirmed deletion (tombstone; generation bumped, derived data invalidated)
--   unknown           post absent/unauthorized or otherwise ambiguous: never treated as deleted
--
-- Depends on 0001 (assets, asset_revisions) and 0007 (booru_instances).

CREATE TABLE asset_integrity (
    asset_id          uuid        NOT NULL,
    asset_revision    integer     NOT NULL,
    booru_instance_id text        NOT NULL REFERENCES booru_instances (id),
    external_post_id  bigint      NOT NULL CHECK (external_post_id > 0),
    status            text        NOT NULL DEFAULT 'active' CHECK (status IN (
                                      'active', 'missing', 'changed', 'deletion_pending', 'deleted', 'unknown')),
    -- Status the latest consecutive observations point to and how many
    -- scans in a row observed it (adopted at the configured threshold).
    candidate_status  text        CHECK (candidate_status IN (
                                      'active', 'missing', 'changed', 'deletion_pending', 'unknown')),
    candidate_count   integer     NOT NULL DEFAULT 0 CHECK (candidate_count >= 0),
    -- The Booru confirmed the deletion while the original is still served.
    orphaned          boolean     NOT NULL DEFAULT false,
    -- Excluded from readable surfaces until an operator decides (changed).
    quarantined       boolean     NOT NULL DEFAULT false,
    last_observation  text        CHECK (last_observation ~ '^[a-z][a-z0-9_]{0,63}$'),
    last_seen_at      timestamptz,
    last_verified_at  timestamptz,
    status_changed_at timestamptz NOT NULL DEFAULT now(),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (asset_id, asset_revision),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision),
    CHECK ((candidate_status IS NULL) = (candidate_count = 0))
);

CREATE INDEX asset_integrity_status_idx ON asset_integrity (status) WHERE status <> 'active';
CREATE INDEX asset_integrity_post_idx ON asset_integrity (booru_instance_id, external_post_id);

-- One bounded watchdog pass.
CREATE TABLE integrity_scans (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    state         text        NOT NULL DEFAULT 'running' CHECK (state IN (
                                  'running', 'completed', 'aborted_health_gate', 'aborted_mass_change', 'failed')),
    checked       integer     NOT NULL DEFAULT 0 CHECK (checked >= 0),
    transitions   integer     NOT NULL DEFAULT 0 CHECK (transitions >= 0),
    health        jsonb       CHECK (health IS NULL OR octet_length(health::text) <= 4096),
    error_code    text        CHECK (error_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    started_at    timestamptz NOT NULL DEFAULT now(),
    finished_at   timestamptz,
    CHECK ((state = 'running') = (finished_at IS NULL))
);

-- Append-only evidence of every check.
CREATE TABLE integrity_observations (
    id             bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    scan_id        uuid        NOT NULL REFERENCES integrity_scans (id),
    asset_id       uuid        NOT NULL,
    asset_revision integer     NOT NULL,
    kind           text        NOT NULL CHECK (kind IN (
                                   'ok', 'post_absent', 'post_deleted', 'md5_mismatch', 'original_missing',
                                   'digest_mismatch', 'unauthorized', 'unavailable', 'throttled', 'error')),
    detail         jsonb       CHECK (detail IS NULL OR octet_length(detail::text) <= 2048),
    observed_at    timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision)
);

CREATE INDEX integrity_observations_asset_idx ON integrity_observations (asset_id, asset_revision, id DESC);

CREATE TRIGGER integrity_observations_no_update
    BEFORE UPDATE ON integrity_observations
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Resumable scan position (advanced only after the batch's evidence and
-- transitions are committed).
CREATE TABLE integrity_cursors (
    name           text        PRIMARY KEY CHECK (name ~ '^[a-z][a-z0-9_]{0,63}$'),
    asset_id       uuid,
    asset_revision integer,
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CHECK ((asset_id IS NULL) = (asset_revision IS NULL))
);

-- Owner's recorded intention to delete an asset (the Booru deletion itself
-- is done by the owner in the Booru; booeluo never deletes originals).
CREATE TABLE deletion_intents (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id     uuid        NOT NULL REFERENCES assets (id),
    requested_by text        NOT NULL CHECK (length(requested_by) BETWEEN 1 AND 64),
    reason       text        CHECK (length(reason) <= 512),
    state        text        NOT NULL DEFAULT 'requested' CHECK (state IN ('requested', 'confirmed', 'canceled')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    closed_at    timestamptz,
    CHECK ((state = 'requested') = (closed_at IS NULL))
);

CREATE UNIQUE INDEX deletion_intents_open ON deletion_intents (asset_id) WHERE state = 'requested';

-- Append-only audit of lifecycle transitions.
CREATE TABLE lifecycle_events (
    id                bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    asset_id          uuid        NOT NULL REFERENCES assets (id),
    asset_revision    integer,
    from_status       text,
    to_status         text        NOT NULL,
    actor             text        NOT NULL CHECK (length(actor) BETWEEN 1 AND 64),
    reason            text        NOT NULL CHECK (reason ~ '^[a-z][a-z0-9_]{0,63}$'),
    generation_before bigint,
    generation_after  bigint,
    invalidated       jsonb       CHECK (invalidated IS NULL OR octet_length(invalidated::text) <= 2048),
    created_at        timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX lifecycle_events_asset_idx ON lifecycle_events (asset_id, id DESC);

CREATE TRIGGER lifecycle_events_no_update
    BEFORE UPDATE ON lifecycle_events
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();
