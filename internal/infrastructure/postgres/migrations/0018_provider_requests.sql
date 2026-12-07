-- 0018_provider_requests: one row per external provider inference attempt
-- (S2, provider team; allocated 0019, integrated as 0018).
--
-- The authoritative budget is the external campaign ledger
-- (/tmp/claude/booeluo-budget); budget_reservation_ref links a row to its
-- ledger reservation. Rows hold safe metadata only: no request or response
-- bodies, prompts, images, captions or keys. A row is inserted as
-- 'dispatched' before the request leaves the process and finished once;
-- only an 'unknown' outcome may later be reconciled. Identity columns never
-- change.

CREATE TABLE provider_requests (
    id                     uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    capability             text        NOT NULL CHECK (capability IN ('embedding', 'vision', 'rerank', 'comparison',
        'detection', 'ocr', 'tagger')),
    -- e.g. vision.image_json, embedding.image, embedding.text, rerank.text.
    request_class          text        NOT NULL CHECK (request_class ~ '^[a-z][a-z0-9_.]{0,63}$'),
    connection             text        NOT NULL CHECK (connection ~ '^[a-z][a-z0-9_-]{0,62}$'),
    dialect                text        NOT NULL CHECK (dialect IN ('openrouter', 'openai_compatible')),
    profile_id             text        REFERENCES provider_profiles (id),
    model                  text        NOT NULL CHECK (model ~ '^[!-~]{1,128}$'),
    -- Provider routing object sent (only / allow_fallbacks / zdr / ...).
    routing                jsonb       NOT NULL DEFAULT '{}'
        CHECK (jsonb_typeof(routing) = 'object' AND octet_length(routing::text) <= 2048),
    logical_id             text        NOT NULL CHECK (logical_id ~ '^[!-~]{1,128}$'),
    ledger_attempt         integer     NOT NULL CHECK (ledger_attempt >= 1),
    budget_reservation_ref text        NOT NULL UNIQUE CHECK (budget_reservation_ref ~ '^[!-~]{1,128}$'),
    estimated_usd          numeric(14, 9) NOT NULL CHECK (estimated_usd >= 0),
    reserved_usd           numeric(14, 9) NOT NULL CHECK (reserved_usd >= 0),
    free_model             boolean     NOT NULL,
    -- Digest of input identities (artifact digests, candidate IDs), never content.
    input_digest           bytea       NOT NULL CHECK (octet_length(input_digest) = 32),
    -- Counts and bounds only (images, text bytes, dimensions).
    input_summary          jsonb       NOT NULL DEFAULT '{}'
        CHECK (jsonb_typeof(input_summary) = 'object' AND octet_length(input_summary::text) <= 2048),
    job_id                 uuid        REFERENCES jobs (id),
    step_id                uuid        REFERENCES job_steps (id),
    attempt                integer     CHECK (attempt >= 1),
    fencing_token          bigint      CHECK (fencing_token >= 1),
    state                  text        NOT NULL DEFAULT 'dispatched'
        CHECK (state IN ('dispatched', 'succeeded', 'failed', 'unknown', 'not_sent')),
    http_status            integer     CHECK (http_status BETWEEN 100 AND 599),
    failure_class          text        CHECK (failure_class IN ('invalid_input', 'security_rejected', 'transient',
        'blocked_auth_payment_config', 'unsupported_capability', 'data_integrity', 'resource_pressure',
        'ambiguous_external_mutation')),
    error_code             text        CHECK (error_code ~ '^[a-z0-9_.]{1,64}$'),
    provider_request_id    text        CHECK (provider_request_id ~ '^[!-~]{1,128}$'),
    reported_model         text        CHECK (reported_model ~ '^[!-~]{1,128}$'),
    reported_upstream      text        CHECK (reported_upstream ~ '^[!-~]{1,128}$'),
    -- Numeric usage fields only (tokens, search units, cost string).
    usage                  jsonb       CHECK (usage IS NULL OR (jsonb_typeof(usage) = 'object' AND octet_length(usage::text) <= 2048)),
    cost_usd               numeric(14, 9) CHECK (cost_usd >= 0),
    cost_status            text        CHECK (cost_status IN ('reported', 'unknown', 'none')),
    -- Ledger settlement of the reservation.
    settlement             text        CHECK (settlement IN ('ok', 'failed', 'unknown', 'settle_error')),
    -- Safe result facts, e.g. {"dimension":1536,"vectors":1}.
    result_summary         jsonb       CHECK (result_summary IS NULL OR (jsonb_typeof(result_summary) = 'object'
        AND octet_length(result_summary::text) <= 2048)),
    duration_ms            bigint      CHECK (duration_ms >= 0),
    created_at             timestamptz NOT NULL DEFAULT now(),
    finished_at            timestamptz,
    CHECK (num_nulls(job_id, step_id, attempt, fencing_token) IN (0, 4)),
    CHECK ((state = 'dispatched') = (finished_at IS NULL)),
    CHECK ((cost_status = 'reported') = (cost_usd IS NOT NULL)),
    CHECK (state IN ('dispatched', 'succeeded') OR failure_class IS NOT NULL OR state = 'unknown')
);

CREATE INDEX provider_requests_step_idx ON provider_requests (step_id) WHERE step_id IS NOT NULL;
CREATE INDEX provider_requests_open_idx ON provider_requests (created_at) WHERE state IN ('dispatched', 'unknown');

-- Identity columns are immutable; result columns change only from
-- 'dispatched' (finish) or 'unknown' (reconciliation).
CREATE FUNCTION provider_requests_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.state NOT IN ('dispatched', 'unknown') THEN
        RAISE EXCEPTION 'provider request % is final', OLD.id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF NEW.state = 'dispatched' THEN
        RAISE EXCEPTION 'provider request % cannot return to dispatched', OLD.id USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER provider_requests_state_guard
    BEFORE UPDATE ON provider_requests
    FOR EACH ROW EXECUTE FUNCTION provider_requests_guard();

CREATE TRIGGER provider_requests_identity_no_update
    BEFORE UPDATE ON provider_requests
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('state', 'http_status', 'failure_class', 'error_code',
        'provider_request_id', 'reported_model', 'reported_upstream', 'usage', 'cost_usd', 'cost_status',
        'settlement', 'result_summary', 'duration_ms', 'finished_at');
