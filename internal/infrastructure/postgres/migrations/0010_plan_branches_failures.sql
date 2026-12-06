-- 0010_plan_branches_failures: plan model extension and typed failures (S1).
--
-- Additive and backward compatible: every existing step keeps its meaning
-- (no optional dependencies, required, no fan-out, no children, no failure
-- class). See internal/core/jobs/plan_branches.go and failure_class.go.
--
--   job_steps.optional             the step's failure does not fail the job
--   job_steps.optional_depends_on  earlier steps waited for, outcome not required
--   job_steps.fan_in_of            fan-out step whose children this step waits for
--   job_steps.parent_step_id,      a fan-out child: its parent (the fan-out
--   job_steps.branch_key           step) and its key within the manifest
--   job_steps.failure_class        typed class of the latest failure
--   job_step_branches              the at-most-once manifest of a fan-out
--   job_step_failures              append-only safe failure history per attempt
--
-- Children share the template step name (it is also the dispatch subject
-- token), so step names are unique per job among static steps only, and
-- (parent, branch_key) is unique among children.

-- A generic immutability guard: rejects any change to a row except to the
-- columns named as trigger arguments.
CREATE FUNCTION row_identity_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    n jsonb := to_jsonb(NEW);
    o jsonb := to_jsonb(OLD);
BEGIN
    FOR i IN 0 .. TG_NARGS - 1 LOOP
        n := n - TG_ARGV[i];
        o := o - TG_ARGV[i];
    END LOOP;
    IF n IS DISTINCT FROM o THEN
        RAISE EXCEPTION '% rows are immutable except for their state columns', TG_TABLE_NAME
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

-- Target of composite foreign keys that bind a row to a step of the same job.
ALTER TABLE job_steps ADD CONSTRAINT job_steps_id_job_key UNIQUE (id, job_id);

CREATE TABLE job_step_branches (
    -- The fan-out (parent) step; one manifest per step, ever.
    step_id           uuid        PRIMARY KEY,
    job_id            uuid        NOT NULL,
    kind              text        NOT NULL CHECK (kind IN ('region', 'tile', 'candidate', 'comparison')),
    child_step        text        NOT NULL CHECK (child_step ~ '^[a-z][a-z0-9_]{0,63}$'),
    outcome           text        NOT NULL CHECK (outcome IN ('not_selected', 'empty', 'expanded')),
    child_count       integer     NOT NULL CHECK (child_count >= 0),
    max_children      integer     NOT NULL CHECK (max_children BETWEEN 1 AND 64),
    children_optional boolean     NOT NULL,
    -- jobs.BranchManifest.Digest.
    manifest_digest   bytea       NOT NULL CHECK (octet_length(manifest_digest) = 32),
    -- The committing attempt of the parent step.
    attempt           integer     NOT NULL CHECK (attempt >= 1),
    fencing_token     bigint      NOT NULL CHECK (fencing_token >= 1),
    created_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (step_id, job_id),
    FOREIGN KEY (step_id, job_id) REFERENCES job_steps (id, job_id),
    CHECK (child_count <= max_children),
    CHECK ((outcome = 'expanded') = (child_count > 0))
);

CREATE TRIGGER job_step_branches_no_update
    BEFORE UPDATE ON job_step_branches
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

ALTER TABLE job_steps
    ADD COLUMN optional            boolean NOT NULL DEFAULT false,
    ADD COLUMN optional_depends_on text[]  NOT NULL DEFAULT '{}'
        CHECK (cardinality(optional_depends_on) <= 32),
    ADD COLUMN fan_in_of           text
        CHECK (fan_in_of ~ '^[a-z][a-z0-9_]{0,63}$'),
    ADD COLUMN parent_step_id      uuid,
    ADD COLUMN branch_key          text    NOT NULL DEFAULT ''
        CHECK (branch_key = '' OR branch_key ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    ADD COLUMN failure_class       text
        CHECK (failure_class IN ('invalid_input', 'security_rejected', 'transient',
            'blocked_auth_payment_config', 'unsupported_capability', 'data_integrity',
            'resource_pressure', 'ambiguous_external_mutation')),
    -- A child has a parent and a key, a static step neither.
    ADD CONSTRAINT job_steps_branch_child_check CHECK ((parent_step_id IS NULL) = (branch_key = '')),
    -- A child belongs to the same job as its parent's manifest.
    ADD CONSTRAINT job_steps_parent_branch_fkey
        FOREIGN KEY (parent_step_id, job_id) REFERENCES job_step_branches (step_id, job_id);
-- No class/category CHECK on job_steps: existing code paths rewrite or
-- clear error_category alone (fail, retry reset). Writers that set
-- failure_class must set or clear it together with error_category; the
-- history table below enforces the class -> category rule.

-- Unique step names among static steps; unique keys among a parent's
-- children (replaces UNIQUE (job_id, name) from 0001).
ALTER TABLE job_steps DROP CONSTRAINT job_steps_job_id_name_key;
CREATE UNIQUE INDEX job_steps_static_name_idx ON job_steps (job_id, name) WHERE parent_step_id IS NULL;
CREATE UNIQUE INDEX job_steps_branch_child_idx ON job_steps (parent_step_id, branch_key) WHERE parent_step_id IS NOT NULL;

-- The extension columns are part of a step's immutable identity (0002).
CREATE OR REPLACE FUNCTION job_steps_identity_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.job_id IS DISTINCT FROM OLD.job_id
       OR NEW.name IS DISTINCT FROM OLD.name
       OR NEW.depends_on IS DISTINCT FROM OLD.depends_on
       OR NEW.profile_id IS DISTINCT FROM OLD.profile_id
       OR NEW.max_attempts IS DISTINCT FROM OLD.max_attempts
       OR NEW.optional IS DISTINCT FROM OLD.optional
       OR NEW.optional_depends_on IS DISTINCT FROM OLD.optional_depends_on
       OR NEW.fan_in_of IS DISTINCT FROM OLD.fan_in_of
       OR NEW.parent_step_id IS DISTINCT FROM OLD.parent_step_id
       OR NEW.branch_key IS DISTINCT FROM OLD.branch_key THEN
        RAISE EXCEPTION 'job step identity (job_id, name, depends_on, profile_id, max_attempts, optional, optional_depends_on, fan_in_of, parent_step_id, branch_key) is immutable'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

-- Append-only safe failure history (jobs.SafeError); the step row keeps
-- only the latest error.
CREATE TABLE job_step_failures (
    id             bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    job_id         uuid        NOT NULL,
    step_id        uuid        NOT NULL,
    -- 0 when the failure was assigned without a claim (e.g. by the
    -- coordinator).
    attempt        integer     NOT NULL CHECK (attempt >= 0),
    fencing_token  bigint      NOT NULL CHECK (fencing_token >= 0),
    failure_class  text        NOT NULL CHECK (failure_class IN ('invalid_input', 'security_rejected', 'transient',
        'blocked_auth_payment_config', 'unsupported_capability', 'data_integrity',
        'resource_pressure', 'ambiguous_external_mutation')),
    error_category text        NOT NULL CHECK (error_category IN ('transient', 'permanent')),
    error_code     text        NOT NULL CHECK (error_code ~ '^[a-z0-9_.]{1,64}$'),
    source         text        NOT NULL CHECK (source ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    message        text        NOT NULL DEFAULT '' CHECK (length(message) <= 512),
    retryable      boolean     NOT NULL,
    next_action    text        NOT NULL CHECK (next_action IN
        ('none', 'retry_scheduled', 'reconcile', 'operator_action', 'rescan', 'review')),
    next_retry_at  timestamptz,
    request_ref    text        CHECK (request_ref ~ '^[!-~]{1,128}$'),
    occurred_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (step_id, job_id) REFERENCES job_steps (id, job_id),
    CHECK (error_category = CASE WHEN failure_class IN ('transient', 'resource_pressure')
                                 THEN 'transient' ELSE 'permanent' END),
    CHECK (NOT retryable OR error_category = 'transient'),
    CHECK ((next_action = 'retry_scheduled') = (next_retry_at IS NOT NULL))
);

CREATE INDEX job_step_failures_step_idx ON job_step_failures (step_id, id);
CREATE INDEX job_step_failures_job_idx ON job_step_failures (job_id, id);

CREATE TRIGGER job_step_failures_no_update
    BEFORE UPDATE ON job_step_failures
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();
