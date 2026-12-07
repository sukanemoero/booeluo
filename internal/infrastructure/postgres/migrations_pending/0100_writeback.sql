-- 0100_writeback (S5, pending: the lead renumbers it at merge).
--
-- Booru tag writeback intent ledger. Every intended tag mutation is a row
-- persisted BEFORE any Booru call; one HTTP send per post is an attempt row
-- persisted with its attempt token before the request. Outcomes that may
-- hide an applied mutation are 'ambiguous' and are reconciled by readback,
-- never resent blindly. Writeback stays blocked by default (module mode
-- "off"); see internal/modules/writeback.
--
-- Depends on 0001 (assets, asset_revisions), 0007 (booru_instances) and
-- 0013 (semantic_snapshots).

-- One intended tag operation on one post.
CREATE TABLE writeback_proposals (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    booru_instance_id text        NOT NULL REFERENCES booru_instances (id),
    external_post_id  bigint      NOT NULL CHECK (external_post_id > 0),
    asset_id          uuid        NOT NULL,
    asset_revision    integer     NOT NULL,
    -- Asset generation the proposal was planned under (fencing).
    asset_generation  bigint      NOT NULL CHECK (asset_generation >= 1),
    snapshot_id       uuid        REFERENCES semantic_snapshots (id),
    domain            text        NOT NULL CHECK (domain IN ('technical', 'semantic', 'identity')),
    op                text        NOT NULL CHECK (op IN ('add', 'remove')),
    -- Plain tag name only (the application sanitizer is stricter; this is
    -- defense in depth): no ':' prefix, no leading '-', '~' or '+', no
    -- whitespace, '%', ',' or '*'.
    tag               text        NOT NULL CHECK (tag ~ '^[a-z0-9_()!?''.][a-z0-9_()!?''.-]{0,99}$'),
    policy_version    text        NOT NULL CHECK (policy_version ~ '^[!-~]{1,128}$'),
    state             text        NOT NULL DEFAULT 'proposed' CHECK (state IN (
                                      'proposed', 'approved', 'sending', 'ambiguous', 'applied',
                                      'rejected', 'superseded', 'stale', 'failed', 'blocked')),
    -- Expected version: the post's tag set and Booru change marker read
    -- when the proposal was planned (or re-validated).
    expected_tags     text[]      NOT NULL CHECK (cardinality(expected_tags) <= 1000),
    expected_change   bigint,
    evidence          jsonb       CHECK (evidence IS NULL OR octet_length(evidence::text) <= 8192),
    attempt           integer     NOT NULL DEFAULT 0 CHECK (attempt >= 0),
    attempt_token     uuid,
    error_code        text        CHECK (error_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    decided_by        text        CHECK (length(decided_by) BETWEEN 1 AND 64),
    decided_at        timestamptz,
    decision_note     text        CHECK (length(decision_note) <= 512),
    applied_at        timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision) REFERENCES asset_revisions (asset_id, revision),
    CHECK (state NOT IN ('sending', 'ambiguous') OR attempt_token IS NOT NULL),
    CHECK (state <> 'applied' OR applied_at IS NOT NULL),
    CHECK (state <> 'rejected' OR decided_by IS NOT NULL)
);

-- At most one open intent per (post, tag, op).
CREATE UNIQUE INDEX writeback_proposals_open_key ON writeback_proposals (booru_instance_id, external_post_id, tag, op)
    WHERE state IN ('proposed', 'approved', 'sending', 'ambiguous');
CREATE INDEX writeback_proposals_state_idx ON writeback_proposals (state, created_at, id);
CREATE INDEX writeback_proposals_post_idx ON writeback_proposals (booru_instance_id, external_post_id);
CREATE INDEX writeback_proposals_asset_idx ON writeback_proposals (asset_id);

-- Identity columns never change; only the workflow columns do.
CREATE TRIGGER writeback_proposals_identity_no_update
    BEFORE UPDATE ON writeback_proposals
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable(
        'state', 'expected_tags', 'expected_change', 'attempt', 'attempt_token', 'error_code',
        'decided_by', 'decided_at', 'decision_note', 'applied_at', 'updated_at');

-- One send to the Booru for one post (several proposals). Persisted with
-- its token before the HTTP request; the outcome is filled afterwards.
CREATE TABLE writeback_attempts (
    attempt_token     uuid        PRIMARY KEY,
    booru_instance_id text        NOT NULL REFERENCES booru_instances (id),
    external_post_id  bigint      NOT NULL CHECK (external_post_id > 0),
    proposal_ids      uuid[]      NOT NULL CHECK (cardinality(proposal_ids) BETWEEN 1 AND 64),
    mode              text        NOT NULL CHECK (mode IN ('review', 'guarded_auto')),
    -- true when the expected-tags precondition (verified CAS) was sent.
    guarded           boolean     NOT NULL,
    op                text        NOT NULL CHECK (op IN ('add', 'remove')),
    tags              text[]      NOT NULL CHECK (cardinality(tags) BETWEEN 1 AND 64),
    expected_tags     text[]      NOT NULL,
    outcome           text        CHECK (outcome IN ('applied', 'precondition_failed', 'ambiguous', 'rejected',
                                                     'unauthorized', 'reconciled')),
    http_status       integer,
    error_code        text        CHECK (error_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    readback_tags     text[],
    readback_change   bigint,
    sent_at           timestamptz NOT NULL DEFAULT now(),
    finished_at       timestamptz
);

CREATE INDEX writeback_attempts_post_idx ON writeback_attempts (booru_instance_id, external_post_id, sent_at);

-- Tags booeluo itself added to a post (the only tags it may ever remove).
CREATE TABLE writeback_tag_origins (
    booru_instance_id text        NOT NULL REFERENCES booru_instances (id),
    external_post_id  bigint      NOT NULL CHECK (external_post_id > 0),
    tag               text        NOT NULL,
    proposal_id       uuid        NOT NULL REFERENCES writeback_proposals (id),
    domain            text        NOT NULL CHECK (domain IN ('technical', 'semantic', 'identity')),
    state             text        NOT NULL DEFAULT 'present'
        CHECK (state IN ('present', 'removed_by_booeluo', 'removed_externally')),
    applied_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (booru_instance_id, external_post_id, tag)
);

-- Tags booeluo must never propose again for a post: rejected by the owner,
-- or removed by a user after booeluo added them.
CREATE TABLE writeback_suppressions (
    booru_instance_id  text        NOT NULL REFERENCES booru_instances (id),
    external_post_id   bigint      NOT NULL CHECK (external_post_id > 0),
    tag                text        NOT NULL,
    reason             text        NOT NULL CHECK (reason IN ('owner_rejected', 'user_removed')),
    source_proposal_id uuid        REFERENCES writeback_proposals (id),
    created_by         text        NOT NULL CHECK (length(created_by) BETWEEN 1 AND 64),
    created_at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (booru_instance_id, external_post_id, tag)
);

-- Detected integrity problems around a send (e.g. a tag that disappeared
-- although no intent removed it: a possible lost update). An open incident
-- freezes writeback for that post until an operator resolves it. Lost tags
-- are presented for restore, never restored automatically.
CREATE TABLE writeback_incidents (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    booru_instance_id text        NOT NULL REFERENCES booru_instances (id),
    external_post_id  bigint      NOT NULL CHECK (external_post_id > 0),
    kind              text        NOT NULL CHECK (kind IN ('unexpected_removal', 'intended_tag_missing')),
    attempt_token     uuid        REFERENCES writeback_attempts (attempt_token),
    tags              text[]      NOT NULL CHECK (cardinality(tags) BETWEEN 1 AND 1000),
    state             text        NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'resolved')),
    resolved_by       text        CHECK (length(resolved_by) BETWEEN 1 AND 64),
    resolution_note   text        CHECK (length(resolution_note) <= 512),
    created_at        timestamptz NOT NULL DEFAULT now(),
    resolved_at       timestamptz,
    CHECK ((state = 'resolved') = (resolved_at IS NOT NULL AND resolved_by IS NOT NULL))
);

CREATE INDEX writeback_incidents_open_idx ON writeback_incidents (booru_instance_id, external_post_id) WHERE state = 'open';

-- Result of the last active verification of the Booru's conditional-update
-- capability (the deployment-local writeback guard). guarded_auto is only
-- allowed while verified is true for the instance.
CREATE TABLE writeback_capabilities (
    booru_instance_id text        PRIMARY KEY REFERENCES booru_instances (id),
    guard_version     integer     CHECK (guard_version >= 1),
    verified          boolean     NOT NULL,
    detail            text        NOT NULL CHECK (length(detail) <= 256),
    checked_at        timestamptz NOT NULL DEFAULT now()
);
