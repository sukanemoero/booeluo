-- Automatic additive writeback is authorized only for newly admitted work.
-- Bootstrap is INSERT-if-absent in the composition root, never a migration
-- that enables an existing installation. Historical audit remains intact.
CREATE TABLE writeback_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    enabled boolean NOT NULL,
    revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by text NOT NULL CHECK (length(updated_by) BETWEEN 1 AND 64)
);
CREATE TABLE writeback_settings_events (
    revision bigint PRIMARY KEY,
    enabled boolean NOT NULL,
    actor text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE jobs ADD COLUMN writeback_opt_out boolean NOT NULL DEFAULT false,
    ADD COLUMN writeback_revision bigint,
    ADD COLUMN writeback_reason text NOT NULL DEFAULT 'legacy',
    ADD CONSTRAINT jobs_writeback_revision_positive CHECK (writeback_revision IS NULL OR writeback_revision > 0);
CREATE FUNCTION jobs_writeback_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (NEW.writeback_opt_out, NEW.writeback_revision, NEW.writeback_reason)
       IS DISTINCT FROM (OLD.writeback_opt_out, OLD.writeback_revision, OLD.writeback_reason) THEN
        RAISE EXCEPTION 'writeback admission is immutable' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER jobs_writeback_no_update BEFORE UPDATE ON jobs
    FOR EACH ROW EXECUTE FUNCTION jobs_writeback_immutable();
CREATE TABLE writeback_requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    source_key text NOT NULL UNIQUE,
    job_id uuid REFERENCES jobs(id),
    step_id uuid REFERENCES job_steps(id),
    asset_id uuid NOT NULL,
    asset_revision integer NOT NULL,
    asset_generation bigint NOT NULL CHECK (asset_generation > 0),
    snapshot_id uuid NOT NULL REFERENCES semantic_snapshots(id),
    booru_instance_id text NOT NULL REFERENCES booru_instances(id),
    external_post_id bigint NOT NULL CHECK (external_post_id > 0),
    settings_revision bigint NOT NULL CHECK (settings_revision > 0),
    actor text NOT NULL CHECK (length(actor) BETWEEN 1 AND 64),
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','processing','blocked','applied','no_change','skipped','stale','failed')),
    reason text NOT NULL DEFAULT '',
    failures integer NOT NULL DEFAULT 0 CHECK (failures >= 0),
    claim_token uuid,
    lease_until timestamptz,
    due_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY(asset_id,asset_revision) REFERENCES asset_revisions(asset_id,revision)
);
CREATE INDEX writeback_requests_due ON writeback_requests(due_at,id)
    WHERE state IN ('queued','blocked','processing');
CREATE TRIGGER writeback_requests_identity_no_update BEFORE UPDATE ON writeback_requests
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('state','reason','failures','claim_token','lease_until','due_at','updated_at');
ALTER TABLE writeback_proposals ADD COLUMN request_id uuid REFERENCES writeback_requests(id);
CREATE INDEX writeback_proposals_request ON writeback_proposals(request_id);
-- Never activate old approvals or removals. In-flight operations still reconcile.
UPDATE writeback_proposals SET state='superseded', error_code='legacy_not_authorized', updated_at=now()
    WHERE state IN ('proposed','approved');
