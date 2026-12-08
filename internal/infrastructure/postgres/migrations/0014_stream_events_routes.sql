-- 0014_stream_events_routes: non-job event streams for SSE and the route
-- identity of outbox rows (S1).
--
-- stream_events: committed notifications not owned by one job (asset,
-- attribute, semantic, backend and provider changes), with a gapless
-- per-stream cursor allocated under the event_streams row lock in the
-- writing transaction (internal/core/events). Job progress stays in
-- job_events.
--
-- outbox.backend / outbox.route_revision bind every row, at creation, to
-- the messaging backend and route revision it must be published with
-- (internal/core/messaging Route). Existing and legacy rows are bound to
-- ('default', 1), the top-level nats backend with the IMAGEGRAPH_JOBS
-- stream. The binding of a row never changes.

CREATE TABLE event_streams (
    stream            text        PRIMARY KEY CHECK (stream ~ '^[a-z][a-z0-9_.-]{0,62}$'),
    last_seq          bigint      NOT NULL DEFAULT 0 CHECK (last_seq >= 0),
    -- First sequence still retained; retention advances it.
    retained_from_seq bigint      NOT NULL DEFAULT 1 CHECK (retained_from_seq >= 1),
    created_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (retained_from_seq <= last_seq + 1)
);

INSERT INTO event_streams (stream) VALUES ('system'), ('assets');

CREATE TABLE stream_events (
    stream       text        NOT NULL REFERENCES event_streams (stream),
    seq          bigint      NOT NULL CHECK (seq >= 1),
    type         text        NOT NULL CHECK (type ~ '^[a-z][a-z0-9_.]{0,63}$'),
    subject_kind text        NOT NULL CHECK (subject_kind IN ('system', 'asset', 'job', 'backend', 'provider', 'snapshot')),
    subject_id   text        NOT NULL DEFAULT '' CHECK (subject_id = '' OR subject_id ~ '^[!-~]{1,128}$'),
    job_id       uuid        REFERENCES jobs (id),
    payload      jsonb       NOT NULL DEFAULT '{}'::jsonb
        CHECK (jsonb_typeof(payload) = 'object' AND octet_length(payload::text) <= 16384),
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (stream, seq)
);

CREATE INDEX stream_events_created_idx ON stream_events (created_at);

CREATE TRIGGER stream_events_no_update
    BEFORE UPDATE ON stream_events
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Immutable meaning of each route revision of a backend
-- (messaging.RouteSpec.Fingerprint; NULL only for the seeded legacy route).
CREATE TABLE messaging_route_revisions (
    backend     text        NOT NULL CHECK (backend ~ '^[a-z][a-z0-9_-]{0,62}$'),
    revision    integer     NOT NULL CHECK (revision >= 1),
    fingerprint bytea       CHECK (octet_length(fingerprint) = 32),
    description text        NOT NULL DEFAULT '' CHECK (length(description) <= 256),
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (backend, revision),
    CHECK (fingerprint IS NOT NULL OR (backend = 'default' AND revision = 1))
);

INSERT INTO messaging_route_revisions (backend, revision, description)
VALUES ('default', 1, 'legacy single backend: top-level nats, stream IMAGEGRAPH_JOBS, subjects imagegraph.jobs.<step>');

CREATE TRIGGER messaging_route_revisions_no_update
    BEFORE UPDATE ON messaging_route_revisions
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

ALTER TABLE outbox
    ADD COLUMN backend        text    NOT NULL DEFAULT 'default',
    ADD COLUMN route_revision integer NOT NULL DEFAULT 1,
    ADD CONSTRAINT outbox_route_fkey FOREIGN KEY (backend, route_revision)
        REFERENCES messaging_route_revisions (backend, revision);

-- Per-backend publishing (no head-of-line blocking across backends).
CREATE INDEX outbox_backend_pending_idx ON outbox (backend, next_attempt_at) WHERE status = 'pending';

-- A row's route never changes: re-targeting accepted work is an explicit,
-- audited migration that writes new rows, never an UPDATE.
CREATE FUNCTION outbox_route_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'outbox backend and route_revision are immutable'
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$;

CREATE TRIGGER outbox_route_no_update
    BEFORE UPDATE ON outbox
    FOR EACH ROW
    WHEN (NEW.backend IS DISTINCT FROM OLD.backend OR NEW.route_revision IS DISTINCT FROM OLD.route_revision)
    EXECUTE FUNCTION outbox_route_immutable();
