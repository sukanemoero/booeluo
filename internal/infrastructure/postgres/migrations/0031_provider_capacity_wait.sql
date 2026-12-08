-- Physical claim identity remains monotonic within a job retry epoch.
-- Only a fenced, pre-reservation deferral can credit a claim back to the
-- execution retry budget. Preserve existing claims and all budget history.
DO $$
DECLARE
    old_check text;
BEGIN
    SELECT conname INTO STRICT old_check
    FROM pg_constraint
    WHERE conrelid = 'job_steps'::regclass AND contype = 'c'
      AND cardinality(conkey) = 2
      AND conkey @> ARRAY[
          (SELECT attnum FROM pg_attribute WHERE attrelid = 'job_steps'::regclass AND attname = 'attempt'),
          (SELECT attnum FROM pg_attribute WHERE attrelid = 'job_steps'::regclass AND attname = 'max_attempts')
      ];
    EXECUTE format('ALTER TABLE job_steps DROP CONSTRAINT %I', old_check);
END $$;

ALTER TABLE job_steps
    ADD COLUMN capacity_deferrals integer NOT NULL DEFAULT 0,
    ADD COLUMN capacity_wait_account text REFERENCES budget_accounts (id),
    ADD COLUMN capacity_wait_since timestamptz,
    ADD CONSTRAINT job_steps_retry_budget_check CHECK (
        attempt >= 0 AND capacity_deferrals BETWEEN 0 AND attempt
        AND attempt - capacity_deferrals <= max_attempts),
    ADD CONSTRAINT job_steps_capacity_wait_check CHECK (
        num_nulls(capacity_wait_account, capacity_wait_since) IN (0, 2)
        AND (capacity_wait_account IS NULL OR state IN ('retry_wait', 'queued', 'running', 'cancel_requested')));

CREATE INDEX job_steps_capacity_wait_idx ON job_steps (capacity_wait_account, state, capacity_wait_since)
    WHERE capacity_wait_account IS NOT NULL;

-- A deferral retains its original queue age across dispatch and claim.
-- Genuine failure/retry, cancellation, completion and explicit job reset
-- release the advisory dispatch credit. No money is released by this trigger.
CREATE FUNCTION job_steps_capacity_wait_cleanup() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.state NOT IN ('retry_wait', 'queued', 'running', 'cancel_requested')
       OR (OLD.state IN ('running', 'cancel_requested') AND NEW.state = 'retry_wait'
           AND NEW.capacity_deferrals = OLD.capacity_deferrals) THEN
        NEW.capacity_wait_account := NULL;
        NEW.capacity_wait_since := NULL;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER job_steps_capacity_wait_cleanup BEFORE UPDATE ON job_steps
    FOR EACH ROW EXECUTE FUNCTION job_steps_capacity_wait_cleanup();
