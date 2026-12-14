-- Explicit repair lineage, separate from the immutable historical jobs.
CREATE TABLE reprocess_requests (
    job_id uuid PRIMARY KEY REFERENCES jobs(id),
    intent_hash bytea NOT NULL CHECK (octet_length(intent_hash) = 32),
    capability text NOT NULL CHECK (length(capability) BETWEEN 1 AND 64),
    source_job_id uuid REFERENCES jobs(id),
    source_step_id uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (source_step_id, source_job_id) REFERENCES job_steps(id, job_id),
    CHECK ((source_job_id IS NULL) = (source_step_id IS NULL))
);
CREATE INDEX reprocess_source_idx ON reprocess_requests(source_job_id, source_step_id);
CREATE INDEX jobs_asset_created_idx ON jobs(asset_id, created_at DESC, id DESC);
CREATE TRIGGER reprocess_requests_no_update BEFORE UPDATE ON reprocess_requests
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();
