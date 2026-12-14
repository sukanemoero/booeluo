-- Prevent an older static worker from consuming a managed job's attempt,
-- even if it joins a shared durable consumer after publication. A failed
-- claim rolls back the state and attempt increment. Renewals are untouched.
CREATE FUNCTION ai_registry_claim_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.state='queued' AND NEW.state='running'
       AND NEW.profile_id ~ '^ai-[a-f0-9]{56}$'
       AND EXISTS(SELECT 1 FROM ai_registry_execution_definitions d WHERE d.execution_profile_id=NEW.profile_id)
       AND NOT EXISTS (
           SELECT 1 FROM ai_registry_role_observations o
           WHERE o.role IN ('worker-vision','worker-embedding')
             AND NEW.lease_owner=o.role||'-'||o.instance_id::text
             AND o.seen_at>clock_timestamp()-interval '30 seconds'
       ) THEN
        RAISE EXCEPTION 'managed execution requires a compatible observed worker'
            USING ERRCODE='40001';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER ai_registry_claim_guard BEFORE UPDATE ON job_steps
    FOR EACH ROW EXECUTE FUNCTION ai_registry_claim_guard();
