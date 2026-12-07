-- 0022_regions_comparison: S4 regions + ACG comparison (pending 0110
-- renumbered at integration).
--
-- External transfer approvals, region detection sets, regions and their
-- per-region outputs (crop artifact, region observation, optional region
-- vector), comparison runs over retrieval candidate sets, planned pairs,
-- per-pair results and their evidence items.
--
-- Every result row is bound to the verified stored revision (stored
-- digest foreign keys) and to the producing job step attempt, and is
-- immutable. Depends only on objects of 0001-0019.

-- ---- External transfer approval ------------------------------------------

-- An asset may be sent to an external model provider only while it has an
-- active (not revoked) approval of scope external_model. No row: denied.
CREATE TABLE asset_transfer_approvals (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id    uuid        NOT NULL REFERENCES assets (id),
    scope       text        NOT NULL CHECK (scope IN ('external_model')),
    approved_by text        NOT NULL CHECK (approved_by ~ '^[!-~]{1,128}$'),
    approved_at timestamptz NOT NULL DEFAULT now(),
    note        text        NOT NULL DEFAULT '' CHECK (length(note) <= 512),
    revoked_by  text        CHECK (revoked_by ~ '^[!-~]{1,128}$'),
    revoked_at  timestamptz,
    CHECK ((revoked_by IS NULL) = (revoked_at IS NULL))
);

CREATE UNIQUE INDEX asset_transfer_approvals_active_idx
    ON asset_transfer_approvals (asset_id, scope) WHERE revoked_at IS NULL;

-- Only revocation may change a row, and only once.
CREATE FUNCTION asset_transfer_approvals_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.revoked_at IS NOT NULL THEN
        RAISE EXCEPTION 'a revoked transfer approval is final' USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER asset_transfer_approvals_identity
    BEFORE UPDATE ON asset_transfer_approvals
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('revoked_by', 'revoked_at');

CREATE TRIGGER asset_transfer_approvals_final
    BEFORE UPDATE ON asset_transfer_approvals
    FOR EACH ROW EXECUTE FUNCTION asset_transfer_approvals_guard();

-- ---- Regions ----------------------------------------------------------------

CREATE TABLE region_sets (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id          uuid        NOT NULL,
    asset_revision    integer     NOT NULL,
    source_sha256     bytea       NOT NULL CHECK (octet_length(source_sha256) = 32),
    contract_version  text        NOT NULL CHECK (contract_version ~ '^[!-~]{1,128}$'),
    detector_id       text        NOT NULL CHECK (detector_id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    detector_kind     text        NOT NULL CHECK (detector_kind IN ('synthetic', 'vlm', 'local')),
    detector_version  text        NOT NULL CHECK (detector_version ~ '^[!-~]{1,128}$'),
    detector_remote   boolean     NOT NULL,
    -- Detector input derivative and its transform relative to the
    -- oriented source (boxes were mapped back through it).
    input_artifact_id uuid,
    input_transform   jsonb       NOT NULL
        CHECK (jsonb_typeof(input_transform) = 'object' AND octet_length(input_transform::text) <= 4096),
    outcome           text        NOT NULL CHECK (outcome IN ('not_selected', 'empty', 'expanded')),
    reason            text        NOT NULL CHECK (reason ~ '^[a-z][a-z0-9_]{0,63}$'),
    -- Fixed rectangles exercising transport; never a detection.
    synthetic         boolean     NOT NULL,
    -- A real detector ran (false for synthetic and not_selected sets).
    detected          boolean     NOT NULL,
    policy            jsonb       NOT NULL CHECK (jsonb_typeof(policy) = 'object' AND octet_length(policy::text) <= 2048),
    rejected_count    integer     NOT NULL CHECK (rejected_count BETWEEN 0 AND 64),
    filtered_count    integer     NOT NULL CHECK (filtered_count BETWEEN 0 AND 64),
    truncated_count   integer     NOT NULL CHECK (truncated_count BETWEEN 0 AND 64),
    region_count      integer     NOT NULL CHECK (region_count BETWEEN 0 AND 64),
    request_ref       text        CHECK (request_ref ~ '^[!-~]{1,128}$'),
    job_id            uuid        NOT NULL REFERENCES jobs (id),
    step_id           uuid        NOT NULL UNIQUE REFERENCES job_steps (id),
    attempt           integer     NOT NULL CHECK (attempt >= 1),
    fencing_token     bigint      NOT NULL CHECK (fencing_token >= 1),
    created_at        timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision, source_sha256)
        REFERENCES asset_storage (asset_id, asset_revision, stored_sha256),
    FOREIGN KEY (input_artifact_id, asset_id, asset_revision) REFERENCES artifacts (id, asset_id, asset_revision),
    UNIQUE (id, asset_id, asset_revision),
    CHECK (synthetic = (detector_kind = 'synthetic')),
    CHECK (NOT (synthetic AND detected)),
    CHECK (outcome <> 'not_selected' OR (NOT detected AND region_count = 0)),
    CHECK ((outcome = 'expanded') = (region_count > 0)),
    CHECK (NOT detector_remote OR outcome = 'not_selected' OR input_artifact_id IS NOT NULL)
);

CREATE INDEX region_sets_revision_idx ON region_sets (asset_id, asset_revision, created_at DESC);

CREATE TRIGGER region_sets_no_update
    BEFORE UPDATE ON region_sets
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE regions (
    id             uuid             PRIMARY KEY DEFAULT gen_random_uuid(),
    set_id         uuid             NOT NULL,
    asset_id       uuid             NOT NULL,
    asset_revision integer          NOT NULL,
    region_key     text             NOT NULL CHECK (region_key ~ '^r[0-9]{2}$'),
    label          text             NOT NULL CHECK (label IN ('face', 'person', 'character', 'animal', 'object', 'text', 'other')),
    -- Box in oriented source pixels.
    x              integer          NOT NULL CHECK (x >= 0),
    y              integer          NOT NULL CHECK (y >= 0),
    w              integer          NOT NULL CHECK (w >= 1),
    h              integer          NOT NULL CHECK (h >= 1),
    score_kind     text             NOT NULL CHECK (score_kind IN ('none', 'model_confidence_uncalibrated',
        'tagger_probability_uncalibrated', 'rank')),
    raw_score      double precision CHECK (raw_score > '-Infinity'::double precision AND raw_score < 'Infinity'::double precision),
    synthetic      boolean          NOT NULL,
    created_at     timestamptz      NOT NULL DEFAULT now(),
    FOREIGN KEY (set_id, asset_id, asset_revision) REFERENCES region_sets (id, asset_id, asset_revision),
    UNIQUE (set_id, region_key),
    UNIQUE (id, asset_id, asset_revision),
    CHECK ((score_kind = 'none') = (raw_score IS NULL))
);

CREATE TRIGGER regions_no_update
    BEFORE UPDATE ON regions
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- What a region's child step produced (written once by its fenced commit).
CREATE TABLE region_outputs (
    region_id        uuid        PRIMARY KEY,
    asset_id         uuid        NOT NULL,
    asset_revision   integer     NOT NULL,
    artifact_id      uuid        NOT NULL,
    observation_id   uuid        NOT NULL REFERENCES observations (id),
    vector_id        uuid        REFERENCES embedding_vectors (id),
    embedding_status text        NOT NULL CHECK (embedding_status IN ('stored', 'disabled',
        'skipped_transfer_not_approved', 'not_applicable')),
    job_id           uuid        NOT NULL REFERENCES jobs (id),
    step_id          uuid        NOT NULL UNIQUE REFERENCES job_steps (id),
    attempt          integer     NOT NULL CHECK (attempt >= 1),
    fencing_token    bigint      NOT NULL CHECK (fencing_token >= 1),
    created_at       timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (region_id, asset_id, asset_revision) REFERENCES regions (id, asset_id, asset_revision),
    FOREIGN KEY (artifact_id, asset_id, asset_revision) REFERENCES artifacts (id, asset_id, asset_revision),
    CHECK ((embedding_status = 'stored') = (vector_id IS NOT NULL))
);

CREATE TRIGGER region_outputs_no_update
    BEFORE UPDATE ON region_outputs
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- ---- ACG comparison -------------------------------------------------------------

CREATE TABLE comparison_runs (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    origin_asset_id  uuid        NOT NULL,
    origin_revision  integer     NOT NULL,
    origin_sha256    bytea       NOT NULL CHECK (octet_length(origin_sha256) = 32),
    candidate_set_id uuid        REFERENCES retrieval_candidate_sets (id),
    contract_version text        NOT NULL CHECK (contract_version ~ '^[!-~]{1,128}$'),
    max_pairs        integer     NOT NULL CHECK (max_pairs BETWEEN 1 AND 16),
    skipped_count    integer     NOT NULL CHECK (skipped_count BETWEEN 0 AND 100),
    pair_count       integer     NOT NULL CHECK (pair_count BETWEEN 0 AND 16),
    outcome          text        NOT NULL CHECK (outcome IN ('not_selected', 'empty', 'expanded')),
    reason           text        NOT NULL CHECK (reason ~ '^[a-z][a-z0-9_]{0,63}$'),
    job_id           uuid        NOT NULL REFERENCES jobs (id),
    step_id          uuid        NOT NULL UNIQUE REFERENCES job_steps (id),
    attempt          integer     NOT NULL CHECK (attempt >= 1),
    fencing_token    bigint      NOT NULL CHECK (fencing_token >= 1),
    created_at       timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (origin_asset_id, origin_revision, origin_sha256)
        REFERENCES asset_storage (asset_id, asset_revision, stored_sha256),
    CHECK ((outcome = 'expanded') = (pair_count > 0)),
    CHECK (outcome = 'not_selected' OR candidate_set_id IS NOT NULL)
);

CREATE INDEX comparison_runs_origin_idx ON comparison_runs (origin_asset_id, created_at DESC);

CREATE TRIGGER comparison_runs_no_update
    BEFORE UPDATE ON comparison_runs
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE comparison_pairs (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id       uuid        NOT NULL REFERENCES comparison_runs (id),
    pair_key     text        NOT NULL CHECK (pair_key ~ '^p[0-9]{2}$'),
    a_asset_id   uuid        NOT NULL,
    a_revision   integer     NOT NULL,
    a_region_id  uuid        REFERENCES regions (id),
    b_asset_id   uuid        NOT NULL,
    b_revision   integer     NOT NULL,
    b_region_id  uuid        REFERENCES regions (id),
    candidate_id uuid        REFERENCES retrieval_candidates (id),
    created_at   timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (a_asset_id, a_revision) REFERENCES asset_revisions (asset_id, revision),
    FOREIGN KEY (b_asset_id, b_revision) REFERENCES asset_revisions (asset_id, revision),
    UNIQUE (run_id, pair_key),
    -- Never a self pair (a different revision of the same asset is not a
    -- comparison target either).
    CHECK (a_asset_id <> b_asset_id)
);

CREATE INDEX comparison_pairs_b_idx ON comparison_pairs (b_asset_id);

CREATE TRIGGER comparison_pairs_no_update
    BEFORE UPDATE ON comparison_pairs
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE comparison_results (
    pair_id                  uuid             PRIMARY KEY REFERENCES comparison_pairs (id),
    profile_id               text             NOT NULL REFERENCES provider_profiles (id),
    contract_version         text             NOT NULL CHECK (contract_version ~ '^[!-~]{1,128}$'),
    policy_version           text             NOT NULL CHECK (policy_version ~ '^[!-~]{1,128}$'),
    -- The stored digests and derivative artifacts actually compared.
    a_sha256                 bytea            NOT NULL CHECK (octet_length(a_sha256) = 32),
    b_sha256                 bytea            NOT NULL CHECK (octet_length(b_sha256) = 32),
    a_artifact_id            uuid             NOT NULL REFERENCES artifacts (id),
    b_artifact_id            uuid             NOT NULL REFERENCES artifacts (id),
    real_person              boolean          NOT NULL,
    character_verdict        text             NOT NULL CHECK (character_verdict IN ('likely_same', 'likely_different', 'inconclusive')),
    character_model_verdict  text             NOT NULL CHECK (character_model_verdict IN ('likely_same', 'likely_different', 'inconclusive')),
    character_confidence     double precision CHECK (character_confidence BETWEEN 0 AND 1),
    character_adjustment     text             NOT NULL DEFAULT '' CHECK (character_adjustment ~ '^([a-z][a-z0-9_]{0,63})?$'),
    work_verdict             text             NOT NULL CHECK (work_verdict IN ('likely_same', 'likely_different', 'inconclusive')),
    work_model_verdict       text             NOT NULL CHECK (work_model_verdict IN ('likely_same', 'likely_different', 'inconclusive')),
    work_confidence          double precision CHECK (work_confidence BETWEEN 0 AND 1),
    work_adjustment          text             NOT NULL DEFAULT '' CHECK (work_adjustment ~ '^([a-z][a-z0-9_]{0,63})?$'),
    -- Confidence is self-reported and uncalibrated, never a probability.
    score_kind               text             NOT NULL DEFAULT 'model_confidence_uncalibrated'
        CHECK (score_kind = 'model_confidence_uncalibrated'),
    request_ref              text             CHECK (request_ref ~ '^[!-~]{1,128}$'),
    character_observation_id uuid             REFERENCES observations (id),
    work_observation_id      uuid             REFERENCES observations (id),
    job_id                   uuid             NOT NULL REFERENCES jobs (id),
    step_id                  uuid             NOT NULL UNIQUE REFERENCES job_steps (id),
    attempt                  integer          NOT NULL CHECK (attempt >= 1),
    fencing_token            bigint           NOT NULL CHECK (fencing_token >= 1),
    created_at               timestamptz      NOT NULL DEFAULT now(),
    -- No identity judgment when a real person was reported.
    CHECK (NOT real_person OR (character_verdict = 'inconclusive' AND work_verdict = 'inconclusive'))
);

CREATE TRIGGER comparison_results_no_update
    BEFORE UPDATE ON comparison_results
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

CREATE TABLE comparison_evidence (
    pair_id    uuid    NOT NULL REFERENCES comparison_results (pair_id),
    ordinal    integer NOT NULL CHECK (ordinal BETWEEN 0 AND 15),
    dimension  text    NOT NULL CHECK (dimension IN ('character', 'work')),
    relation   text    NOT NULL CHECK (relation IN ('supporting', 'conflicting', 'unobservable')),
    cue        text    NOT NULL CHECK (cue IN ('face_features', 'hair', 'eyes', 'outfit', 'accessory', 'body_build',
        'species_traits', 'color_scheme', 'art_style', 'background', 'text_or_logo', 'franchise_marker', 'other')),
    image_side text    NOT NULL CHECK (image_side IN ('a', 'b', 'both')),
    -- Untrusted model text (bounded).
    note       text    NOT NULL DEFAULT '' CHECK (length(note) <= 200),
    PRIMARY KEY (pair_id, ordinal)
);

CREATE TRIGGER comparison_evidence_no_update
    BEFORE UPDATE ON comparison_evidence
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();
