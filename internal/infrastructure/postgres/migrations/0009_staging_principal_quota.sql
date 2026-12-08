-- 0009_staging_principal_quota: per-principal staging quota (P1 B5).
--
-- POST /v1/uploads bounds what one principal holds in staging
-- (api.uploads.max_bytes_per_principal / max_files_per_principal). The
-- accepting transaction sums the principal's retained staged inputs; this
-- index keeps that lookup proportional to the principal's own inputs.

CREATE INDEX assets_owner_principal_idx ON assets (owner_principal) WHERE owner_principal IS NOT NULL;
