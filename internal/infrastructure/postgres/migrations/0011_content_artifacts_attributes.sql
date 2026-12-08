-- 0011_content_artifacts_attributes: stored content identity, derived
-- artifacts and objective image attributes (S1).
--
-- Collection processing reads only a verified stored revision: an
-- asset_storage row in state 'stored'. Every derived row repeats the
-- stored digest and is bound to the storage record by a foreign key on
-- (asset_id, asset_revision, stored_sha256), so a result can never be
-- attributed to different bytes. (The 'stored' state itself is checked by
-- the writing transaction, which also fences on the asset generation.)
-- See internal/core/content and internal/core/attributes.

ALTER TABLE asset_storage
    ADD CONSTRAINT asset_storage_stored_content_key UNIQUE (asset_id, asset_revision, stored_sha256);

-- Versioned, immutable preprocessing recipes.
CREATE TABLE preprocess_profiles (
    id                text        PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    kind              text        NOT NULL CHECK (kind IN ('whole', 'detector_input', 'region_crop', 'tile', 'ocr_input')),
    algorithm_version text        NOT NULL CHECK (algorithm_version ~ '^[!-~]{1,128}$'),
    params            jsonb       NOT NULL DEFAULT '{}'::jsonb
        CHECK (jsonb_typeof(params) = 'object' AND octet_length(params::text) <= 16384),
    -- content.PreprocessProfile.Fingerprint.
    fingerprint       bytea       NOT NULL CHECK (octet_length(fingerprint) = 32),
    created_at        timestamptz NOT NULL DEFAULT now()
);

CREATE TRIGGER preprocess_profiles_no_update
    BEFORE UPDATE ON preprocess_profiles
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Derived images (whole-image inputs, detector inputs, crops, tiles, OCR
-- inputs) of a verified stored revision. Bytes live in Processing artifact
-- storage under storage_ref; never in the Booru.
CREATE TABLE artifacts (
    id                    uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id              uuid        NOT NULL,
    asset_revision        integer     NOT NULL,
    source_sha256         bytea       NOT NULL CHECK (octet_length(source_sha256) = 32),
    preprocess_profile_id text        NOT NULL REFERENCES preprocess_profiles (id),
    region_key            text        NOT NULL DEFAULT ''
        CHECK (region_key = '' OR region_key ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    -- content.Transform (orientation, crop, padding, output size) and its
    -- canonical digest.
    transform             jsonb       NOT NULL
        CHECK (jsonb_typeof(transform) = 'object' AND octet_length(transform::text) <= 4096),
    transform_digest      bytea       NOT NULL CHECK (octet_length(transform_digest) = 32),
    -- A fixed crop used to exercise transport, not a detector result.
    synthetic             boolean     NOT NULL DEFAULT false,
    media_type            text        NOT NULL CHECK (media_type IN ('image/png', 'image/jpeg', 'image/webp')),
    width                 integer     NOT NULL CHECK (width BETWEEN 1 AND 65535),
    height                integer     NOT NULL CHECK (height BETWEEN 1 AND 65535),
    sha256                bytea       NOT NULL CHECK (octet_length(sha256) = 32),
    size_bytes            bigint      NOT NULL CHECK (size_bytes > 0),
    storage_ref           text        NOT NULL CHECK (
        length(storage_ref) BETWEEN 1 AND 512
        AND left(storage_ref, 1) <> '/'
        AND storage_ref !~ '(^|/)\.'
        AND position(E'\\' IN storage_ref) = 0
    ),
    lifecycle             text        NOT NULL DEFAULT 'active' CHECK (lifecycle IN ('active', 'invalidated', 'deleted')),
    -- Provenance of the producing attempt.
    job_id                uuid        REFERENCES jobs (id),
    step_id               uuid        REFERENCES job_steps (id),
    attempt               integer     CHECK (attempt >= 1),
    fencing_token         bigint      CHECK (fencing_token >= 1),
    created_at            timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision, source_sha256)
        REFERENCES asset_storage (asset_id, asset_revision, stored_sha256),
    UNIQUE (asset_id, asset_revision, preprocess_profile_id, region_key, transform_digest),
    -- Target of foreign keys that bind an artifact to the same revision.
    UNIQUE (id, asset_id, asset_revision)
);

CREATE INDEX artifacts_revision_idx ON artifacts (asset_id, asset_revision);

CREATE TRIGGER artifacts_identity_no_update
    BEFORE UPDATE ON artifacts
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('lifecycle');

-- Raw objective measurements, one per revision and algorithm version.
CREATE TABLE image_measurements (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    asset_id          uuid        NOT NULL,
    asset_revision    integer     NOT NULL,
    source_sha256     bytea       NOT NULL CHECK (octet_length(source_sha256) = 32),
    algorithm_version text        NOT NULL CHECK (algorithm_version ~ '^[!-~]{1,128}$'),
    exif_orientation  smallint    NOT NULL CHECK (exif_orientation BETWEEN 1 AND 8),
    oriented_width    integer     NOT NULL CHECK (oriented_width BETWEEN 1 AND 1000000),
    oriented_height   integer     NOT NULL CHECK (oriented_height BETWEEN 1 AND 1000000),
    -- Exact reduced ratio and its value.
    aspect_num        integer     NOT NULL CHECK (aspect_num >= 1),
    aspect_den        integer     NOT NULL CHECK (aspect_den >= 1),
    aspect_ratio      double precision NOT NULL,
    orientation       text        NOT NULL CHECK (orientation IN ('landscape', 'portrait', 'square')),
    alpha_mode        text        NOT NULL
        CHECK (alpha_mode IN ('opaque', 'transparent_excluded', 'composited_black', 'composited_white')),
    opaque_fraction   double precision NOT NULL CHECK (opaque_fraction BETWEEN 0 AND 1),
    color_assumption  text        NOT NULL CHECK (color_assumption IN ('srgb', 'icc_converted', 'assumed_srgb', 'unknown')),
    -- Relative luminance statistics in [0, 1]; all NULL exactly for a fully
    -- transparent image.
    luma_mean         double precision CHECK (luma_mean BETWEEN 0 AND 1),
    luma_median       double precision CHECK (luma_median BETWEEN 0 AND 1),
    luma_p05          double precision CHECK (luma_p05 BETWEEN 0 AND 1),
    luma_p95          double precision CHECK (luma_p95 BETWEEN 0 AND 1),
    luma_stddev       double precision CHECK (luma_stddev BETWEEN 0 AND 1),
    extra             jsonb       NOT NULL DEFAULT '{}'::jsonb
        CHECK (jsonb_typeof(extra) = 'object' AND octet_length(extra::text) <= 16384),
    job_id            uuid        REFERENCES jobs (id),
    step_id           uuid        REFERENCES job_steps (id),
    attempt           integer     CHECK (attempt >= 1),
    fencing_token     bigint      CHECK (fencing_token >= 1),
    created_at        timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (asset_id, asset_revision, source_sha256)
        REFERENCES asset_storage (asset_id, asset_revision, stored_sha256),
    UNIQUE (asset_id, asset_revision, algorithm_version),
    CHECK (gcd(aspect_num, aspect_den) = 1),
    CHECK (aspect_num::bigint * oriented_height = aspect_den::bigint * oriented_width),
    CHECK (aspect_ratio = aspect_num::double precision / aspect_den::double precision),
    CHECK (orientation = CASE WHEN oriented_width > oriented_height THEN 'landscape'
                              WHEN oriented_width < oriented_height THEN 'portrait'
                              ELSE 'square' END),
    CHECK (alpha_mode <> 'opaque' OR opaque_fraction = 1),
    CHECK (num_nulls(luma_mean, luma_median, luma_p05, luma_p95, luma_stddev) IN (0, 5)),
    CHECK ((luma_mean IS NULL) = (opaque_fraction = 0))
);

CREATE TRIGGER image_measurements_no_update
    BEFORE UPDATE ON image_measurements
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();

-- Bounded categories of a measurement under a policy version. A threshold
-- change is a new policy version, not a new measurement.
CREATE TABLE image_classifications (
    measurement_id    uuid        NOT NULL REFERENCES image_measurements (id),
    policy_version    text        NOT NULL CHECK (policy_version ~ '^[!-~]{1,128}$'),
    brightness_class  text        NOT NULL CHECK (brightness_class IN ('dark', 'mid', 'bright', 'undetermined')),
    orientation_class text        NOT NULL CHECK (orientation_class IN ('landscape', 'portrait', 'square')),
    -- Technical tag proposals (attributes.Classification); writeback is a
    -- separate guarded mechanism.
    technical_tags    text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(technical_tags) <= 32),
    created_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (measurement_id, policy_version)
);

CREATE INDEX image_classifications_brightness_idx ON image_classifications (policy_version, brightness_class);

CREATE TRIGGER image_classifications_no_update
    BEFORE UPDATE ON image_classifications
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable();
