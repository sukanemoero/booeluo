-- 0026_budget_runtime: what the native budget ledger runtime
-- (postgres.BudgetLedger) needs beyond the tables of 0025.
--
--   * budget_accounts.max_concurrent_paid: the cross-process limit of open
--     paid reservations (the legacy ledger hard-coded 1).
--   * budget_reservations.free: a reservation of a free model or of a
--     connection billed as free (self-hosted). It holds no money and does
--     not occupy a paid slot, but it is recorded and counts as an attempt.
--   * budget_reconciliations: the explicit, append-only resolution of a
--     reservation settled as unknown. The reservation row itself stays
--     immutable (budget_reservations_guard); its held amount leaves
--     budget_accounts.unresolved_usd only through a row here.
--   * budget_account_events: append-only audit of account creation, limit
--     changes and imported opening balances, so lowering a cap never
--     destroys the record of what the limits were.
--   * provider_requests.cost_status gains 'estimated': a metered provider
--     that reports no per-request cost is settled with the configured price
--     estimate (billing: estimated) instead of holding the reservation as
--     unknown forever.

ALTER TABLE budget_accounts
    ADD COLUMN max_concurrent_paid integer NOT NULL DEFAULT 1
        CHECK (max_concurrent_paid BETWEEN 1 AND 64);

ALTER TABLE budget_reservations
    ADD COLUMN free boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT budget_reservations_free_holds_nothing CHECK (NOT free OR reserved_usd = 0);

CREATE INDEX budget_reservations_unknown_idx ON budget_reservations (account_id) WHERE status = 'settled_unknown';

CREATE TABLE budget_reconciliations (
    reservation_id text        PRIMARY KEY REFERENCES budget_reservations (id),
    account_id     text        NOT NULL REFERENCES budget_accounts (id),
    -- released_usd left unresolved_usd; resolved_usd was added to settled_usd.
    released_usd   numeric(14, 9) NOT NULL CHECK (released_usd >= 0),
    resolved_usd   numeric(14, 9) NOT NULL CHECK (resolved_usd >= 0),
    note           text        NOT NULL CHECK (octet_length(note) BETWEEN 1 AND 512),
    resolved_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE budget_account_events (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id text        NOT NULL REFERENCES budget_accounts (id),
    kind       text        NOT NULL CHECK (kind IN ('created', 'imported', 'limits_changed')),
    -- Limits and amounts only (decimal strings, integers, the import reference).
    detail     jsonb       NOT NULL CHECK (jsonb_typeof(detail) = 'object' AND octet_length(detail::text) <= 2048),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX budget_account_events_account_idx ON budget_account_events (account_id, id);

CREATE FUNCTION budget_append_only() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% is append-only', TG_TABLE_NAME USING ERRCODE = 'integrity_constraint_violation';
END;
$$;

CREATE TRIGGER budget_reconciliations_append_only
    BEFORE UPDATE OR DELETE ON budget_reconciliations
    FOR EACH ROW EXECUTE FUNCTION budget_append_only();

CREATE TRIGGER budget_account_events_append_only
    BEFORE UPDATE OR DELETE ON budget_account_events
    FOR EACH ROW EXECUTE FUNCTION budget_append_only();

-- Reservations and accounts are never deleted: usage must survive restarts,
-- recreated containers and configuration changes.
CREATE TRIGGER budget_reservations_no_delete
    BEFORE DELETE ON budget_reservations
    FOR EACH ROW EXECUTE FUNCTION budget_append_only();

CREATE TRIGGER budget_accounts_no_delete
    BEFORE DELETE ON budget_accounts
    FOR EACH ROW EXECUTE FUNCTION budget_append_only();

ALTER TABLE provider_requests
    DROP CONSTRAINT provider_requests_cost_status_check,
    DROP CONSTRAINT provider_requests_check2,
    ADD CONSTRAINT provider_requests_cost_status_check
        CHECK (cost_status IN ('reported', 'estimated', 'unknown', 'none')),
    ADD CONSTRAINT provider_requests_cost_known_check
        CHECK ((cost_status IN ('reported', 'estimated')) = (cost_usd IS NOT NULL));
