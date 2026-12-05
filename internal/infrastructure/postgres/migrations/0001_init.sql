-- 0001_init: P0 processing schema.
--
-- Applied by cmd/migrate inside one transaction. Never edit an applied
-- migration: the migrator refuses to run when a recorded checksum differs.
-- Add a new, higher-numbered file instead.
--
-- Conventions: timestamps are timestamptz (UTC sessions); leases, due times
-- and event times use database time, never host clocks. State vocabularies
-- match internal/core/jobs.

-- pgvector. Installed into public so every schema on the search path can use
-- it; requires a role allowed to create the extension.
CREATE EXTENSION IF NOT EXISTS vector WITH SCHEMA public;

-- Input assets ---------------------------------------------------------------

CREATE TABLE assets (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    source_type      text        NOT NULL CHECK (source_type IN ('fixture', 'staged_mock')),
    -- Stable registration key within the source (the storage reference of
    -- the first revision for fixtures).
    source_key       text        NOT NULL CHECK (length(source_key) BETWEEN 1 AND 512),
    lifecycle        text        NOT NULL DEFAULT 'active' CHECK (lifecycle IN ('active', 'deleted')),
    -- Bumped on every invalidation or lifecycle change; jobs bind the value
    -- they were accepted with and results are rejected when it moved.
    generation       bigint      NOT NULL DEFAULT 1 CHECK (generation >= 1),
    current_revision integer     NOT NULL DEFAULT 1 CHECK (current_revision >= 1),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (source_type, source_key)
);

CREATE TABLE asset_revisions (
    asset_id    uuid        NOT NULL REFERENCES assets (id),
    revision    integer     NOT NULL CHECK (revision >= 1),
    sha256      bytea       NOT NULL CHECK (octet_length(sha256) = 32),
    size_bytes  bigint      NOT NULL CHECK (size_bytes > 0),
    -- Clean relative reference inside the source's storage root; never an
    -- absolute host path (validated by the application, guarded here).
    storage_ref text        NOT NULL CHECK (
        length(storage_ref) BETWEEN 1 AND 512
        AND left(storage_ref, 1) <> '/'
        AND storage_ref !~ '(^|/)\.'
        AND position(E'\\' IN storage_ref) = 0
    ),
    lifecycle   text        NOT NULL DEFAULT 'active' CHECK (lifecycle IN ('active', 'invalidated')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (asset_id, revision)
);

-- Provider profiles (immutable) ---------------------------------------------

CREATE TABLE provider_profiles (
    id                        text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    capability                text        NOT NULL CHECK (capability IN ('embedding')),
    provider                  text        NOT NULL CHECK (length(provider) BETWEEN 1 AND 128),
    model                     text        NOT NULL CHECK (length(model) BETWEEN 1 AND 128),
    model_revision            text        NOT NULL CHECK (length(model_revision) BETWEEN 1 AND 128),
    dimension                 integer     NOT NULL CHECK (dimension BETWEEN 1 AND 16000),
    preprocessing_fingerprint text        NOT NULL CHECK (length(preprocessing_fingerprint) BETWEEN 1 AND 128),
    -- SHA-256 over the canonical identity above (jobs.Profile.Fingerprint).
    fingerprint               bytea       NOT NULL CHECK (octet_length(fingerprint) = 32),
    created_at                timestamptz NOT NULL DEFAULT now(),
    -- Target of the embeddings (profile_id, dimension) foreign key.
    UNIQUE (id, dimension)
);

CREATE FUNCTION provider_profiles_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'provider_profiles rows are immutable; register a new profile id'
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$;

CREATE TRIGGER provider_profiles_no_update
    BEFORE UPDATE ON provider_profiles
    FOR EACH ROW EXECUTE FUNCTION provider_profiles_immutable();

-- Jobs ------------------------------------------------------------------------

CREATE TABLE jobs (
    id                  uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Request identity: the idempotency key is scoped to caller and endpoint
    -- and bound to the request content hash.
    principal           text        NOT NULL CHECK (length(principal) BETWEEN 1 AND 128),
    scope               text        NOT NULL CHECK (length(scope) BETWEEN 1 AND 128),
    idempotency_key     text        NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 128),
    request_hash        bytea       NOT NULL CHECK (octet_length(request_hash) = 32),
    -- Bound input.
    asset_id            uuid        NOT NULL,
    asset_revision      integer     NOT NULL,
    asset_generation    bigint      NOT NULL CHECK (asset_generation >= 1),
    -- Immutable execution plan with pinned profile bindings.
    plan_version        text        NOT NULL CHECK (plan_version ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    plan                jsonb       NOT NULL,
    -- Aggregate state derived from the steps (jobs.Aggregate).
    state               text        NOT NULL DEFAULT 'pending' CHECK (state IN (
        'pending', 'queued', 'running', 'retry_wait', 'cancel_requested',
        'succeeded', 'failed', 'canceled', 'superseded')),
    -- Per-job event cursor; incremented under the job row lock.
    last_event_seq      bigint      NOT NULL DEFAULT 0 CHECK (last_event_seq >= 0),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    cancel_requested_at timestamptz,
    finished_at         timestamptz,
    UNIQUE (principal, scope, idempotency_key),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision)
);

CREATE INDEX jobs_asset_idx ON jobs (asset_id, asset_revision);

CREATE FUNCTION jobs_plan_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.plan IS DISTINCT FROM OLD.plan
       OR NEW.plan_version IS DISTINCT FROM OLD.plan_version
       OR NEW.asset_id IS DISTINCT FROM OLD.asset_id
       OR NEW.asset_revision IS DISTINCT FROM OLD.asset_revision
       OR NEW.asset_generation IS DISTINCT FROM OLD.asset_generation
       OR NEW.request_hash IS DISTINCT FROM OLD.request_hash
       OR NEW.principal IS DISTINCT FROM OLD.principal
       OR NEW.scope IS DISTINCT FROM OLD.scope
       OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key THEN
        RAISE EXCEPTION 'job request identity, bound input and plan are immutable'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER jobs_plan_no_update
    BEFORE UPDATE ON jobs
    FOR EACH ROW EXECUTE FUNCTION jobs_plan_immutable();

CREATE TABLE job_steps (
    id                  uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    job_id              uuid        NOT NULL REFERENCES jobs (id),
    name                text        NOT NULL CHECK (name ~ '^[a-z][a-z0-9_]{0,63}$'),
    depends_on          text[]      NOT NULL DEFAULT '{}',
    profile_id          text        REFERENCES provider_profiles (id),
    state               text        NOT NULL DEFAULT 'pending' CHECK (state IN (
        'pending', 'queued', 'running', 'retry_wait', 'cancel_requested',
        'succeeded', 'failed', 'canceled', 'superseded')),
    -- Number of claims so far; an expired lease counts as a used attempt.
    attempt             integer     NOT NULL DEFAULT 0,
    max_attempts        integer     NOT NULL CHECK (max_attempts BETWEEN 1 AND 100),
    lease_owner         text        CHECK (length(lease_owner) BETWEEN 1 AND 128),
    lease_expires_at    timestamptz,
    -- Monotonic per step; bumped on every claim and reclaim.
    fencing_token       bigint      NOT NULL DEFAULT 0 CHECK (fencing_token >= 0),
    -- Bumped on every (re)dispatch; messages carry the generation they were
    -- created for.
    dispatch_generation bigint      NOT NULL DEFAULT 0 CHECK (dispatch_generation >= 0),
    due_at              timestamptz,
    error_category      text        CHECK (error_category IN ('transient', 'permanent')),
    error_code          text        CHECK (error_code ~ '^[a-z0-9_.]{1,64}$'),
    error_message       text        CHECK (length(error_message) <= 1024),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    started_at          timestamptz,
    finished_at         timestamptz,
    UNIQUE (job_id, name),
    CHECK (attempt BETWEEN 0 AND max_attempts),
    -- A lease exists exactly while a worker attempt owns the step.
    CHECK ((state IN ('running', 'cancel_requested'))
           = (lease_owner IS NOT NULL AND lease_expires_at IS NOT NULL)),
    CHECK (state <> 'retry_wait' OR due_at IS NOT NULL),
    CHECK ((state IN ('succeeded', 'failed', 'canceled', 'superseded')) = (finished_at IS NOT NULL)),
    CHECK (state <> 'queued' OR dispatch_generation >= 1)
);

CREATE INDEX job_steps_job_idx ON job_steps (job_id);
CREATE INDEX job_steps_due_idx ON job_steps (due_at) WHERE state = 'retry_wait';
CREATE INDEX job_steps_lease_idx ON job_steps (lease_expires_at) WHERE state IN ('running', 'cancel_requested');
CREATE INDEX job_steps_pending_idx ON job_steps (created_at) WHERE state = 'pending';

-- Job events (replayable, per-job gapless cursor) -----------------------------

CREATE TABLE job_events (
    job_id     uuid        NOT NULL REFERENCES jobs (id),
    seq        bigint      NOT NULL CHECK (seq >= 1),
    type       text        NOT NULL CHECK (type ~ '^[a-z][a-z0-9_.]{0,63}$'),
    payload    jsonb       NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (job_id, seq)
);

CREATE INDEX job_events_created_idx ON job_events (created_at);

-- Transactional outbox ----------------------------------------------------------

CREATE TABLE outbox (
    id               bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    message_id       uuid        NOT NULL UNIQUE,
    subject          text        NOT NULL CHECK (subject ~ '^[a-z0-9_-]+(\.[a-z0-9_-]+)*$' AND length(subject) <= 255),
    schema_version   integer     NOT NULL CHECK (schema_version >= 1),
    payload          jsonb       NOT NULL,
    job_id           uuid        REFERENCES jobs (id),
    step_id          uuid        REFERENCES job_steps (id),
    status           text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'published', 'dead')),
    attempts         integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at  timestamptz NOT NULL DEFAULT now(),
    claimed_by       text        CHECK (length(claimed_by) BETWEEN 1 AND 128),
    claim_expires_at timestamptz,
    last_error       text        CHECK (length(last_error) <= 1024),
    created_at       timestamptz NOT NULL DEFAULT now(),
    published_at     timestamptz,
    CHECK ((status = 'published') = (published_at IS NOT NULL)),
    CHECK ((claimed_by IS NULL) = (claim_expires_at IS NULL))
);

CREATE INDEX outbox_pending_idx ON outbox (next_attempt_at) WHERE status = 'pending';

-- Embeddings (one effective result per revision + profile) ------------------

CREATE TABLE embeddings (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id       uuid        NOT NULL,
    asset_revision integer     NOT NULL,
    profile_id     text        NOT NULL,
    dimension      integer     NOT NULL,
    embedding      vector      NOT NULL,
    -- Provenance of the attempt that produced the effective result.
    job_id         uuid        NOT NULL REFERENCES jobs (id),
    step_id        uuid        NOT NULL REFERENCES job_steps (id),
    attempt        integer     NOT NULL CHECK (attempt >= 1),
    fencing_token  bigint      NOT NULL CHECK (fencing_token >= 1),
    created_at     timestamptz NOT NULL DEFAULT now(),
    UNIQUE (asset_id, asset_revision, profile_id),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision),
    -- The stored dimension must be the profile's dimension ...
    FOREIGN KEY (profile_id, dimension) REFERENCES provider_profiles (id, dimension),
    -- ... and the vector must have that dimension.
    CHECK (vector_dims(embedding) = dimension)
);
