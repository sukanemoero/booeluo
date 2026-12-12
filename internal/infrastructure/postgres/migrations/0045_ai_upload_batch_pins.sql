-- A batch label is already owner scoped in upload receipts. Prepare the
-- exact plan before staging; concurrent uploads cannot change its release.
CREATE TABLE ai_upload_batch_pins (
    principal text NOT NULL,
    batch text NOT NULL CHECK(batch ~ '^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$'),
    plan_version text NOT NULL,
    release_revision bigint REFERENCES ai_registry_releases(revision),
    plan jsonb NOT NULL CHECK(octet_length(plan::text)<=65536),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY(principal,batch)
);
CREATE INDEX ai_upload_batch_pin_created_idx ON ai_upload_batch_pins(created_at);
