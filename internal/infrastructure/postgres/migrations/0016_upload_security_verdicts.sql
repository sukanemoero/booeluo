-- 0016_upload_security_verdicts: the upload security gate (S2 security-image).
--
-- One immutable row per gate decision about the exact bytes of a staged
-- upload (asset revision + upload SHA-256 + size), recorded as a fenced
-- checkpoint of the ingestion attempt that asked. Only state 'passed' clears
-- content for the Booru; a passed row must carry every binding that made
-- it valid (detected format and dimensions, scanner engine + signature
-- version + signature time, validator version, isolation, policy version
-- and fingerprint). Blocked rows are retryable "no decision" outcomes and
-- never clear anything; rejected rows are final for these bytes.
-- See internal/modules/security.

CREATE TABLE upload_security_verdicts (
    id                 uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id           uuid        NOT NULL,
    asset_revision     integer     NOT NULL,
    asset_generation   bigint      NOT NULL CHECK (asset_generation >= 1),
    upload_sha256      bytea       NOT NULL CHECK (octet_length(upload_sha256) = 32),
    size_bytes         bigint      NOT NULL CHECK (size_bytes > 0),
    state              text        NOT NULL CHECK (state IN (
        'passed',
        'rejected_unsupported_type', 'rejected_invalid_image', 'rejected_resource_limit',
        'rejected_malware', 'rejected_suspicious',
        'blocked_scan_unavailable', 'blocked_scan_inconclusive', 'blocked_signatures_stale',
        'blocked_validator_unavailable')),
    code               text        NOT NULL CHECK (code ~ '^[a-z0-9_]{1,64}$'),
    -- Scanner signature name (detections, heuristics, limit alerts only).
    signature          text        CHECK (signature ~ '^[A-Za-z0-9._:/+-]{1,200}$'),
    detected_format    text        CHECK (detected_format IN ('png', 'jpeg')),
    width              integer     CHECK (width >= 1),
    height             integer     CHECK (height >= 1),
    frames             integer     CHECK (frames >= 1),
    engine             text        CHECK (engine ~ '^[!-~][ -~]{0,63}$'),
    signature_version  bigint      CHECK (signature_version >= 1),
    signature_time     timestamptz,
    validator_version  text        NOT NULL CHECK (validator_version ~ '^[!-~]{1,128}$'),
    isolation          text        NOT NULL CHECK (isolation IN ('', 'namespaces', 'rlimits')),
    policy_version     text        NOT NULL CHECK (policy_version ~ '^[!-~]{1,128}$'),
    policy_fingerprint bytea       NOT NULL CHECK (octet_length(policy_fingerprint) = 32),
    -- Provenance of the deciding attempt.
    job_id             uuid        NOT NULL REFERENCES jobs (id),
    step_id            uuid        NOT NULL REFERENCES job_steps (id),
    attempt            integer     NOT NULL CHECK (attempt >= 1),
    fencing_token      bigint      NOT NULL CHECK (fencing_token >= 1),
    decided_at         timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision),
    CHECK (state <> 'passed' OR (
        detected_format IS NOT NULL AND width IS NOT NULL AND height IS NOT NULL AND frames = 1
        AND engine IS NOT NULL AND signature_version IS NOT NULL AND signature_time IS NOT NULL
        AND isolation <> '' AND signature IS NULL AND code = 'passed')),
    CHECK ((state = 'passed') = (code = 'passed')),
    CHECK (signature IS NULL OR state IN ('rejected_malware', 'rejected_suspicious', 'rejected_resource_limit')),
    -- Target of the preview foreign key (previews only for passed rows).
    UNIQUE (id, state)
);

CREATE INDEX upload_security_verdicts_revision_idx
    ON upload_security_verdicts (asset_id, asset_revision, decided_at DESC);

CREATE TRIGGER upload_security_verdicts_no_update
    BEFORE UPDATE ON upload_security_verdicts
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Safe re-encoded preview of a passed verdict (re-encoded in the isolated
-- validator, metadata stripped, bounded). Never created for blocked or
-- rejected content: the composite foreign key pins verdict_state = 'passed'.
CREATE TABLE upload_security_previews (
    verdict_id    uuid        PRIMARY KEY,
    verdict_state text        NOT NULL DEFAULT 'passed' CHECK (verdict_state = 'passed'),
    media_type    text        NOT NULL CHECK (media_type IN ('image/png', 'image/jpeg')),
    width         integer     NOT NULL CHECK (width BETWEEN 1 AND 2048),
    height        integer     NOT NULL CHECK (height BETWEEN 1 AND 2048),
    sha256        bytea       NOT NULL CHECK (octet_length(sha256) = 32),
    bytes         bytea       NOT NULL CHECK (octet_length(bytes) BETWEEN 1 AND 2097152),
    lifecycle     text        NOT NULL DEFAULT 'active' CHECK (lifecycle IN ('active', 'deleted')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (verdict_id, verdict_state) REFERENCES upload_security_verdicts (id, state),
    CHECK (sha256 = sha256(bytes))
);

CREATE TRIGGER upload_security_previews_no_update
    BEFORE UPDATE ON upload_security_previews
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('lifecycle');
