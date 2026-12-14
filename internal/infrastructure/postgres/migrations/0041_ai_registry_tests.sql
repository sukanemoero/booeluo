-- Separate, bounded management test history. No production job, vector
-- or observation is created. This increment permits only static validation
-- and approved non-inference metadata probes.
CREATE TABLE ai_registry_tests (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor text NOT NULL CHECK(octet_length(actor) BETWEEN 1 AND 128),
    idempotency_key text NOT NULL CHECK(idempotency_key ~ '^[!-~]{1,128}$'),
    kind text NOT NULL,
    resource_id text NOT NULL,
    resource_revision bigint NOT NULL,
    connection_kind text NOT NULL DEFAULT 'connections' CHECK(connection_kind='connections'),
    connection_id text NOT NULL,
    connection_revision bigint NOT NULL,
    credential_generation bigint NOT NULL CHECK(credential_generation>=0),
    mode text NOT NULL CHECK(mode IN ('validate','probe')),
    allow_external boolean NOT NULL,
    discovery boolean NOT NULL,
    status text NOT NULL DEFAULT 'queued'
        CHECK(status IN ('queued','running','passed','failed','inconclusive','canceled')),
    code text CHECK(code ~ '^[a-z0-9_]{1,64}$'),
    models text[] CHECK(cardinality(models)<=100),
    lease_id uuid,
    lease_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz,
    UNIQUE(actor,idempotency_key),
    FOREIGN KEY(kind,resource_id,resource_revision) REFERENCES ai_registry_draft_versions(kind,id,revision),
    FOREIGN KEY(connection_kind,connection_id,connection_revision) REFERENCES ai_registry_draft_versions(kind,id,revision),
    CHECK((mode='probe')=allow_external),
    CHECK(NOT discovery OR (kind='connections' AND mode='probe')),
    CHECK(models IS NULL OR discovery),
    CHECK((status='running')=(lease_id IS NOT NULL)),
    CHECK((lease_id IS NULL)=(lease_until IS NULL)),
    CHECK((status IN ('queued','running'))=(finished_at IS NULL))
);
CREATE INDEX ai_registry_tests_queue_idx ON ai_registry_tests(id) WHERE status='queued';
CREATE INDEX ai_registry_tests_running_idx ON ai_registry_tests(lease_until) WHERE status='running';
CREATE INDEX ai_registry_tests_actor_idx ON ai_registry_tests(actor,created_at);
CREATE INDEX ai_registry_tests_retention_idx ON ai_registry_tests(finished_at) WHERE finished_at IS NOT NULL;

CREATE TABLE ai_registry_test_dependencies (
    test_id bigint NOT NULL REFERENCES ai_registry_tests(id) ON DELETE CASCADE,
    kind text NOT NULL,
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    PRIMARY KEY(test_id,kind),
    FOREIGN KEY(kind,resource_id,revision) REFERENCES ai_registry_draft_versions(kind,id,revision)
);
