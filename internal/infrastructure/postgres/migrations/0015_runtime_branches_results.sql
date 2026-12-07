-- 0015_runtime_branches_results: runtime support for the plan extension
-- (S2 runtime team).
--
--   job_steps.branch_input_ref   a fan-out child's opaque input reference
--                                 (jobs.BranchChild.InputRef), part of the
--                                 child's immutable identity
--   job_steps failure class sync  failure_class is cleared whenever the
--                                 error is cleared or no longer matches its
--                                 category, so code paths that only write
--                                 error_category can never leave a stale class
--   job_step_results             the bounded, immutable JSON output of a
--                                 succeeded step committed through the generic
--                                 result API (postgres.StepStore.CompleteStep),
--                                 bound to the committing attempt
--   event_streams 'backends'     stream for messaging backend status events
--
-- Additive: existing rows keep their meaning (no input reference, no
-- result row, unchanged classes).

ALTER TABLE job_steps
    ADD COLUMN branch_input_ref text NOT NULL DEFAULT ''
        CHECK (branch_input_ref = '' OR branch_input_ref ~ '^[!-~]{1,128}$'),
    ADD CONSTRAINT job_steps_branch_input_ref_child_check CHECK (branch_input_ref = '' OR parent_step_id IS NOT NULL);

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
       OR NEW.branch_key IS DISTINCT FROM OLD.branch_key
       OR NEW.branch_input_ref IS DISTINCT FROM OLD.branch_input_ref THEN
        RAISE EXCEPTION 'job step identity (job_id, name, depends_on, profile_id, max_attempts, optional, optional_depends_on, fan_in_of, parent_step_id, branch_key, branch_input_ref) is immutable'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

-- failure_class follows error_category: cleared with it, and cleared when
-- a writer records a category the class does not belong to.
CREATE FUNCTION job_steps_failure_class_sync() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.error_category IS NULL
       OR (NEW.failure_class IS NOT NULL AND NEW.error_category IS DISTINCT FROM
           CASE WHEN NEW.failure_class IN ('transient', 'resource_pressure') THEN 'transient' ELSE 'permanent' END) THEN
        NEW.failure_class := NULL;
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER job_steps_failure_class_sync
    BEFORE INSERT OR UPDATE ON job_steps
    FOR EACH ROW EXECUTE FUNCTION job_steps_failure_class_sync();

CREATE TABLE job_step_results (
    step_id       uuid        PRIMARY KEY,
    job_id        uuid        NOT NULL,
    attempt       integer     NOT NULL CHECK (attempt >= 1),
    fencing_token bigint      NOT NULL CHECK (fencing_token >= 1),
    result        jsonb       NOT NULL
        CHECK (jsonb_typeof(result) = 'object' AND octet_length(result::text) <= 16384),
    created_at    timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (step_id, job_id) REFERENCES job_steps (id, job_id)
);

CREATE INDEX job_step_results_job_idx ON job_step_results (job_id);

CREATE TRIGGER job_step_results_no_update
    BEFORE UPDATE ON job_step_results
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Fan-in readiness looks up the children of a parent.
CREATE INDEX job_steps_parent_idx ON job_steps (parent_step_id) WHERE parent_step_id IS NOT NULL;

INSERT INTO event_streams (stream) VALUES ('backends');
