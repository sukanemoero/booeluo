-- 0023: provenance of comparison evidence normalization (S6).
--
-- Providers repeat evidence items (live: one identical item up to the
-- schema bound). The comparison adapter now drops exact repeats and keeps
-- at most 6 distinct items per dimension (acg-evidence-norm.v1); the
-- counts of removed items are recorded with the result. Rows written
-- before this migration have 0 (no normalization was applied).
ALTER TABLE comparison_results
    ADD COLUMN evidence_duplicates_dropped integer NOT NULL DEFAULT 0
        CHECK (evidence_duplicates_dropped BETWEEN 0 AND 64),
    ADD COLUMN evidence_over_cap_dropped   integer NOT NULL DEFAULT 0
        CHECK (evidence_over_cap_dropped BETWEEN 0 AND 64);
