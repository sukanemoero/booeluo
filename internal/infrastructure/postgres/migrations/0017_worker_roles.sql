-- 0017_worker_roles: heartbeat roles of the new S2 worker binaries
-- (worker-attributes: attributes step; worker-vision: vision step). The
-- CHECK lists the union of every role binary that writes heartbeats.
ALTER TABLE service_heartbeats DROP CONSTRAINT service_heartbeats_role_check;
ALTER TABLE service_heartbeats ADD CONSTRAINT service_heartbeats_role_check
    CHECK (role IN ('api', 'coordinator', 'outbox', 'worker-embedding', 'worker-ingestion', 'worker-metadata',
                    'worker-attributes', 'worker-vision'));
