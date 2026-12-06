-- 0006_asset_owner: the principal that uploaded a staged_mock input.
--
-- POST /v1/jobs may bind an existing asset by ID. Fixture assets are shared
-- by every principal; a staged_mock input belongs to the principal whose
-- upload registered it, and only that principal (or an admin) may submit
-- further jobs for it. Fixture assets keep owner_principal NULL.
--
-- Existing staged inputs are backfilled from their uploading job: a staged
-- asset is always registered in the same transaction as the upload job, so
-- the earliest job bound to it is that job. A staged asset without any job
-- (not created by the API) stays NULL and is usable by admins only.

ALTER TABLE assets ADD COLUMN owner_principal text
    CONSTRAINT assets_owner_principal_check CHECK (
        owner_principal IS NULL
        OR (source_type = 'staged_mock' AND owner_principal ~ '^[!-~]{1,128}$')
    );

UPDATE assets a
SET owner_principal = (SELECT j.principal FROM jobs j WHERE j.asset_id = a.id ORDER BY j.created_at, j.id LIMIT 1)
WHERE a.source_type = 'staged_mock';
