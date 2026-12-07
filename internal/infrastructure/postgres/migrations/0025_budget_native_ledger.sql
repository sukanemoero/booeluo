-- 0025_budget_native_ledger: native PostgreSQL implementation of the
-- budget.Ledger contract (internal/infrastructure/budget), replacing the
-- external Python campaign ledger (/tmp/claude/booeluo-budget) as the
-- normal application path's budget authority. The Python CLI remains
-- available as an explicit opt-in (budget.CLI), e.g. for comparing
-- historical campaign data; it is never required by this table.
--
-- One row of budget_accounts is one stable budget account identity
-- (PLAN.md W3: "stable budget account identity"); several provider
-- connections/IDs may share one configured account, so the account row,
-- not a provider ID, is what Reserve/Settle serialize and cap against.
--
-- All money arithmetic happens in SQL (exact numeric), never in Go: Go only
-- ever passes/reads decimal strings. reserved_open_usd and unresolved_usd
-- are running totals maintained atomically together with each reservation
-- row so cap enforcement is a single locked read, not a live SUM() over
-- every reservation ever made.
CREATE TABLE budget_accounts (
    id                  text        PRIMARY KEY CHECK (id ~ '^[a-z][a-z0-9_-]{0,62}$'),
    -- Total and smoke-phase sub-ceilings (budget.PhaseSmoke is a bounded
    -- subset of the total budget, matching the legacy ledger's two-tier
    -- policy; a non-smoke "campaign" phase reservation is checked against
    -- cap_usd only).
    cap_usd             numeric(14, 9) NOT NULL CHECK (cap_usd >= 0),
    smoke_cap_usd       numeric(14, 9) NOT NULL CHECK (smoke_cap_usd >= 0 AND smoke_cap_usd <= cap_usd),
    max_attempts        integer     NOT NULL CHECK (max_attempts >= 1),
    -- max_logical_attempts bounds retries of one logical_id (BUD02): a
    -- crashed/duplicated execution may reserve again for the same logical
    -- id, but only up to this many times.
    max_logical_attempts integer    NOT NULL DEFAULT 5 CHECK (max_logical_attempts >= 1),
    attempts            integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    settled_usd         numeric(14, 9) NOT NULL DEFAULT 0 CHECK (settled_usd >= 0),
    reserved_open_usd   numeric(14, 9) NOT NULL DEFAULT 0 CHECK (reserved_open_usd >= 0),
    -- unresolved_usd: reservations settled with status=unknown (provider
    -- response never confirmed; BUD03). The estimated cost stays counted
    -- against the cap until an explicit reconciliation resolves it: a crash
    -- or timeout must never look like freed budget.
    unresolved_usd      numeric(14, 9) NOT NULL DEFAULT 0 CHECK (unresolved_usd >= 0),
    smoke_committed_usd numeric(14, 9) NOT NULL DEFAULT 0 CHECK (smoke_committed_usd >= 0),
    -- import_ref: set when this account was created by an explicit,
    -- verified import/reconciliation of a pre-existing (e.g. legacy
    -- Python ledger) campaign, so a fresh row can never silently gain the
    -- unlimited allowance of a brand new account (PLAN.md W3, BUD06).
    -- NULL means an ordinary fresh account.
    import_ref          text        CHECK (import_ref IS NULL OR import_ref ~ '^[!-~]{1,128}$'),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
    -- No blanket "committed <= cap" CHECK here: a settlement reporting an
    -- actual cost above its reservation (BUD04) legitimately pushes
    -- settled_usd past cap_usd after the fact. The cap is enforced at
    -- admission time (Reserve), inside the row-locking transaction in
    -- postgres.go, which is the only place a new commitment is created.
);

COMMENT ON TABLE budget_accounts IS
    'One native budget account; cap_usd/smoke_cap_usd lowered here take effect on the next Reserve, never retroactively.';

CREATE TABLE budget_reservations (
    id                   text        PRIMARY KEY CHECK (id ~ '^res-[0-9a-f]{16}$'),
    account_id           text        NOT NULL REFERENCES budget_accounts (id),
    logical_id           text        NOT NULL CHECK (logical_id ~ '^[!-~]{1,128}$'),
    attempt              integer     NOT NULL CHECK (attempt >= 1),
    phase                text        NOT NULL CHECK (phase IN ('smoke', 'campaign')),
    capability           text        NOT NULL CHECK (capability ~ '^[!-~]{1,128}$'),
    model                text        NOT NULL CHECK (model ~ '^[!-~]{1,128}$'),
    upstream             text        CHECK (upstream IS NULL OR upstream ~ '^[!-~]{0,128}$'),
    purpose              text        CHECK (purpose IS NULL OR octet_length(purpose) <= 512),
    fixture_ref          text        CHECK (fixture_ref IS NULL OR fixture_ref ~ '^[!-~]{0,128}$'),
    price_snapshot       text        CHECK (price_snapshot IS NULL OR price_snapshot ~ '^[!-~]{0,128}$'),
    bounds               text        CHECK (bounds IS NULL OR octet_length(bounds) <= 512),
    estimated_usd        numeric(14, 9) NOT NULL CHECK (estimated_usd >= 0),
    -- reserved_usd is the amount actually admitted and held (equal to
    -- estimated_usd in this implementation: the estimate itself is what is
    -- reserved; see ledger.go ReserveRequest.EstUSD).
    reserved_usd         numeric(14, 9) NOT NULL CHECK (reserved_usd >= 0),
    status               text        NOT NULL DEFAULT 'open'
        CHECK (status IN ('open', 'settled_ok', 'settled_failed', 'settled_unknown')),
    actual_usd           numeric(14, 9) CHECK (actual_usd >= 0),
    provider_request_id  text        CHECK (provider_request_id IS NULL OR provider_request_id ~ '^[!-~]{1,128}$'),
    usage_json           jsonb       CHECK (usage_json IS NULL OR (jsonb_typeof(usage_json) = 'object' AND octet_length(usage_json::text) <= 2048)),
    note                 text        CHECK (note IS NULL OR octet_length(note) <= 512),
    created_at           timestamptz NOT NULL DEFAULT now(),
    settled_at           timestamptz,
    CHECK ((status = 'open') = (settled_at IS NULL)),
    CHECK ((status = 'open') = (actual_usd IS NULL)),
    UNIQUE (account_id, logical_id, attempt)
);

CREATE INDEX budget_reservations_open_idx ON budget_reservations (account_id) WHERE status = 'open';
CREATE INDEX budget_reservations_logical_idx ON budget_reservations (account_id, logical_id);

-- Identity columns are immutable; only a genuine settlement transition
-- (open -> settled_*, exactly once) may change the result columns.
CREATE FUNCTION budget_reservations_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status <> 'open' THEN
        RAISE EXCEPTION 'budget reservation % is already settled (%)', OLD.id, OLD.status
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER budget_reservations_state_guard
    BEFORE UPDATE ON budget_reservations
    FOR EACH ROW EXECUTE FUNCTION budget_reservations_guard();

CREATE TRIGGER budget_reservations_identity_no_update
    BEFORE UPDATE ON budget_reservations
    FOR EACH ROW EXECUTE FUNCTION row_identity_immutable('status', 'actual_usd', 'provider_request_id', 'usage_json', 'note', 'settled_at');
