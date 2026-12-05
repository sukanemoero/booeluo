-- 0003_coordinator: durable state used by the Coordinator role.
--
--   jobs.trace_id              per-job trace ID carried by every dispatch
--                              envelope; immutable once set.
--   jobs.retry_count           explicit job retries so far (JobStore.Retry).
--   job_steps.dispatched_at    when the current dispatch generation was
--                              created; required while queued.
--   job_steps.dispatch_message_id
--                              outbox message ID of the current dispatch
--                              generation (to detect a dead or stale one).
--   job_steps.redispatch_count deliberate redispatches of lost dispatches
--                              (queued -> queued), bounded by the
--                              Coordinator's budget (<= 100, the
--                              jobs.MaxRedispatches limit).
--
-- Existing queued rows are backfilled so the new CHECK holds: dispatched_at
-- from updated_at, dispatch_message_id from the step's latest outbox row.

ALTER TABLE jobs
    ADD COLUMN trace_id    uuid    NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN retry_count integer NOT NULL DEFAULT 0 CHECK (retry_count >= 0);

CREATE FUNCTION jobs_trace_id_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'job trace_id is immutable'
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$;

CREATE TRIGGER jobs_trace_id_no_update
    BEFORE UPDATE ON jobs
    FOR EACH ROW
    WHEN (NEW.trace_id IS DISTINCT FROM OLD.trace_id)
    EXECUTE FUNCTION jobs_trace_id_immutable();

ALTER TABLE job_steps
    ADD COLUMN dispatched_at       timestamptz,
    ADD COLUMN dispatch_message_id uuid,
    ADD COLUMN redispatch_count    integer NOT NULL DEFAULT 0
        CHECK (redispatch_count BETWEEN 0 AND 100);

UPDATE job_steps SET dispatched_at = updated_at WHERE state = 'queued';

UPDATE job_steps s
SET dispatch_message_id = (
    SELECT o.message_id FROM outbox o WHERE o.step_id = s.id ORDER BY o.id DESC LIMIT 1)
WHERE s.state = 'queued';

ALTER TABLE job_steps
    ADD CONSTRAINT job_steps_queued_dispatched_check
    CHECK (state <> 'queued' OR dispatched_at IS NOT NULL);

-- Stale/dead dispatch scan of the Coordinator.
CREATE INDEX job_steps_queued_idx ON job_steps (dispatched_at) WHERE state = 'queued';

-- Steps of jobs whose dependencies may need settling are found through
-- job_steps_pending_idx (0001).
