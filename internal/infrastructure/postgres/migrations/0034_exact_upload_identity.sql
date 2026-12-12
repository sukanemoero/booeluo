-- Per-owner reservation; do not turn a shared Booru into a cross-owner oracle.
-- A receipt is historical upload evidence, not a second searchable asset.
ALTER TABLE assets DROP CONSTRAINT assets_lifecycle_check;
ALTER TABLE assets ADD CONSTRAINT assets_lifecycle_check CHECK(lifecycle IN ('active','deleted','receipt'));
CREATE TABLE exact_upload_claims (
	owner_principal text NOT NULL,
	booru_instance_id text NOT NULL REFERENCES booru_instances(id),
	upload_sha256 bytea NOT NULL CHECK(octet_length(upload_sha256)=32),
	upload_size bigint NOT NULL CHECK(upload_size>0),
	operation_id uuid NOT NULL REFERENCES booru_upload_operations(id),
	PRIMARY KEY(owner_principal,booru_instance_id,upload_sha256,upload_size)
);
CREATE INDEX asset_storage_exact_digest_idx ON asset_storage(booru_instance_id,upload_sha256,upload_size)
	WHERE state='stored' AND transformed=false;
CREATE TABLE exact_upload_reuses(
	job_id uuid PRIMARY KEY REFERENCES jobs(id),
	canonical_asset_id uuid NOT NULL,
	canonical_revision int NOT NULL,
	canonical_generation bigint NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	FOREIGN KEY(canonical_asset_id,canonical_revision) REFERENCES asset_revisions(asset_id,revision)
);
