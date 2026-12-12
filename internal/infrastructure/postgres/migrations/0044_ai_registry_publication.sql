-- Publish by cloning an immutable candidate into a new sealed release.
ALTER TABLE ai_registry_configuration_head
    ADD COLUMN active_revision bigint REFERENCES ai_registry_releases(revision);

CREATE TABLE ai_registry_publications (
    revision bigint PRIMARY KEY REFERENCES ai_registry_releases(revision),
    source_revision bigint NOT NULL REFERENCES ai_registry_releases(revision),
    previous_revision bigint REFERENCES ai_registry_releases(revision),
    action text NOT NULL CHECK (action IN ('activate','rollback')),
    actor text NOT NULL CHECK (octet_length(actor) BETWEEN 1 AND 128),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_registry_role_observations (
    instance_id uuid PRIMARY KEY,
    role text NOT NULL CHECK(role IN ('api','worker-vision','worker-embedding')),
    observed_revision bigint NOT NULL CHECK(observed_revision >= 0),
    clients jsonb NOT NULL DEFAULT '{}'::jsonb,
    seen_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX ai_registry_role_seen_idx ON ai_registry_role_observations(role, seen_at);
