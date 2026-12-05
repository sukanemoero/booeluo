-- 0002_job_steps_immutable: a step's identity and plan-derived bounds are
-- fixed once the step is created. Only execution state (state, attempt,
-- lease, fencing token, dispatch generation, due time, error and
-- timestamps) may change.

CREATE FUNCTION job_steps_identity_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.job_id IS DISTINCT FROM OLD.job_id
       OR NEW.name IS DISTINCT FROM OLD.name
       OR NEW.depends_on IS DISTINCT FROM OLD.depends_on
       OR NEW.profile_id IS DISTINCT FROM OLD.profile_id
       OR NEW.max_attempts IS DISTINCT FROM OLD.max_attempts THEN
        RAISE EXCEPTION 'job step identity (job_id, name, depends_on, profile_id, max_attempts) is immutable'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER job_steps_identity_no_update
    BEFORE UPDATE ON job_steps
    FOR EACH ROW EXECUTE FUNCTION job_steps_identity_immutable();
