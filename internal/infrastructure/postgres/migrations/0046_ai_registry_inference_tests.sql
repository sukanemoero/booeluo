-- Inference is explicit, bounded and uses only built-in fixtures. The
-- provider request and reservation stay in the existing durable ledger.
ALTER TABLE ai_registry_tests DROP CONSTRAINT ai_registry_tests_mode_check;
DO $$
DECLARE n text;
BEGIN
    SELECT conname INTO STRICT n FROM pg_constraint
        WHERE conrelid='ai_registry_tests'::regclass AND contype='c'
          AND pg_get_constraintdef(oid) LIKE '%mode%'
          AND pg_get_constraintdef(oid) LIKE '%allow_external%';
    EXECUTE format('ALTER TABLE ai_registry_tests DROP CONSTRAINT %I',n);
END $$;
ALTER TABLE ai_registry_tests
    ADD COLUMN fixture_id text NOT NULL DEFAULT '',
    ADD COLUMN allow_billable boolean NOT NULL DEFAULT false,
    ADD COLUMN test_profile_id text,
    ADD COLUMN test_profile_revision bigint,
    ADD COLUMN test_profile_kind text GENERATED ALWAYS AS ('profiles'::text) STORED,
    ADD CONSTRAINT ai_registry_tests_profile_fk FOREIGN KEY(test_profile_kind,test_profile_id,test_profile_revision)
      REFERENCES ai_registry_draft_versions(kind,id,revision),
    ADD CONSTRAINT ai_registry_tests_mode_v2 CHECK(mode IN ('validate','probe','inference')),
    ADD CONSTRAINT ai_registry_tests_external_v2 CHECK((mode<>'validate')=allow_external),
    ADD CONSTRAINT ai_registry_tests_fixture CHECK(
      (mode='inference' AND kind IN ('models','profiles','strategies') AND fixture_id ~ '^[a-z_]+-standard-v1$')
      OR (mode<>'inference' AND fixture_id='' AND NOT allow_billable)),
    ADD CONSTRAINT ai_registry_tests_profile_pair CHECK(
      (test_profile_id IS NULL AND test_profile_revision IS NULL AND NOT (kind='models' AND mode='inference'))
      OR (kind='models' AND mode='inference' AND test_profile_id IS NOT NULL AND test_profile_revision>0));
CREATE INDEX provider_requests_ai_test_idx ON provider_requests(logical_id) WHERE request_class='test.inference';
