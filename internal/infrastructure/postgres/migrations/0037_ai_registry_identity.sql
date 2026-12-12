-- Dynamic AI registry, identity-only foundation. No configuration is
-- activated by this migration. Existing profiles, vector spaces and budget
-- accounts remain the authorities for their respective domains.
--
-- Connection revisions intentionally contain no endpoint/credential material
-- yet. Adapter configuration and credentials require a reviewed destination
-- policy and secret backend before their write APIs can be enabled.

CREATE TABLE ai_registry_connections (
    id text PRIMARY KEY CHECK (id ~ '^[a-z][a-z0-9_-]{0,62}$'),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_registry_connection_versions (
    connection_id text NOT NULL REFERENCES ai_registry_connections (id),
    revision bigint NOT NULL CHECK (revision > 0),
    dialect text NOT NULL CHECK (dialect IN ('openrouter', 'openai_compatible')),
    target text NOT NULL CHECK (target IN ('openrouter', 'groq', 'litellm', 'ollama', 'vllm', 'openai', 'custom')),
    budget_account_id text NOT NULL REFERENCES budget_accounts (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connection_id, revision),
    CHECK ((dialect = 'openrouter') = (target = 'openrouter'))
);

CREATE TABLE ai_registry_models (
    id text PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_registry_model_versions (
    model_id text NOT NULL REFERENCES ai_registry_models (id),
    revision bigint NOT NULL CHECK (revision > 0),
    connection_id text NOT NULL,
    connection_revision bigint NOT NULL,
    model_name text NOT NULL CHECK (model_name ~ '^[!-~]{1,128}$'),
    model_revision text NOT NULL CHECK (model_revision ~ '^[!-~]{1,128}$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (model_id, revision),
    FOREIGN KEY (connection_id, connection_revision)
        REFERENCES ai_registry_connection_versions (connection_id, revision)
);

CREATE INDEX ai_registry_model_connection_idx
    ON ai_registry_model_versions (connection_id, connection_revision);

CREATE TABLE ai_registry_profiles (
    id text PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    created_at timestamptz NOT NULL DEFAULT now()
);

-- One physical execution identity maps to exactly one immutable registry
-- definition. Non-semantic display changes must not create another version
-- of this identity. Existing physical profile definitions remain unchanged.
CREATE TABLE ai_registry_profile_versions (
    profile_id text NOT NULL REFERENCES ai_registry_profiles (id),
    revision bigint NOT NULL CHECK (revision > 0),
    model_id text NOT NULL,
    model_revision bigint NOT NULL,
    execution_profile_id text NOT NULL UNIQUE REFERENCES provider_profiles (id),
    binding text NOT NULL CHECK (binding IN (
        'vision', 'content_rating', 'embedding', 'regions', 'compare',
        'semantic', 'affective', 'subject', 'region_embedding', 'enriched', 'rerank'
    )),
    space_id text,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (profile_id, revision),
    UNIQUE (profile_id, revision, binding),
    FOREIGN KEY (model_id, model_revision)
        REFERENCES ai_registry_model_versions (model_id, revision),
    FOREIGN KEY (space_id, execution_profile_id)
        REFERENCES vector_space_members (space_id, profile_id),
    CHECK ((space_id IS NOT NULL) = (binding IN (
        'embedding', 'semantic', 'affective', 'subject', 'region_embedding', 'enriched'
    )))
);

CREATE INDEX ai_registry_profile_model_idx
    ON ai_registry_profile_versions (model_id, model_revision);
CREATE INDEX ai_registry_profile_binding_idx
    ON ai_registry_profile_versions (binding, profile_id, revision);

CREATE TABLE ai_registry_strategies (
    id text PRIMARY KEY CHECK (id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ai_registry_strategy_versions (
    strategy_id text NOT NULL REFERENCES ai_registry_strategies (id),
    revision bigint NOT NULL CHECK (revision > 0),
    binding text NOT NULL,
    primary_profile_id text NOT NULL,
    primary_profile_revision bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (strategy_id, revision),
    FOREIGN KEY (primary_profile_id, primary_profile_revision, binding)
        REFERENCES ai_registry_profile_versions (profile_id, revision, binding)
);

CREATE INDEX ai_registry_strategy_primary_idx
    ON ai_registry_strategy_versions (primary_profile_id, primary_profile_revision, binding);

-- Retain version rows even when a logical resource is retired. Draft
-- deletion is a separate future contract; these tables contain only
-- immutable execution identity metadata, not editable draft payloads.
CREATE FUNCTION ai_registry_version_immutable() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'AI registry execution revision is immutable'
        USING ERRCODE = 'integrity_constraint_violation';
END;
$$;

CREATE TRIGGER ai_registry_connection_version_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_connection_versions
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();
CREATE TRIGGER ai_registry_model_version_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_model_versions
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();
CREATE TRIGGER ai_registry_profile_version_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_profile_versions
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();
CREATE TRIGGER ai_registry_strategy_version_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_strategy_versions
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();
