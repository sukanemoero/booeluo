-- A candidate release is a sealed, consistent set of exact registered
-- identities. It is NOT an active configuration. No active pointer or
-- worker activation is introduced until dynamic execution is available.
ALTER TABLE ai_registry_strategy_versions ADD UNIQUE
    (strategy_id, revision, binding, primary_profile_id, primary_profile_revision);

CREATE TABLE ai_registry_releases (
    revision bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor text NOT NULL CHECK (octet_length(actor) BETWEEN 1 AND 128),
    created_at timestamptz NOT NULL DEFAULT now(),
    sealed boolean NOT NULL DEFAULT false
);

CREATE TABLE ai_registry_release_profiles (
    release_revision bigint NOT NULL REFERENCES ai_registry_releases (revision),
    profile_id text NOT NULL,
    profile_revision bigint NOT NULL,
    binding text NOT NULL,
    priority integer NOT NULL CHECK (priority BETWEEN 0 AND 1000000),
    PRIMARY KEY (release_revision, profile_id),
    UNIQUE (release_revision, binding, profile_id, profile_revision),
    FOREIGN KEY (profile_id, profile_revision, binding)
        REFERENCES ai_registry_profile_versions (profile_id, revision, binding)
);

CREATE INDEX ai_registry_release_profiles_binding_idx
    ON ai_registry_release_profiles (release_revision, binding, priority, profile_id);

CREATE TABLE ai_registry_release_strategies (
    release_revision bigint NOT NULL REFERENCES ai_registry_releases (revision),
    strategy_id text NOT NULL,
    strategy_revision bigint NOT NULL,
    binding text NOT NULL,
    primary_profile_id text NOT NULL,
    primary_profile_revision bigint NOT NULL,
    PRIMARY KEY (release_revision, strategy_id),
    UNIQUE (release_revision, binding, strategy_id, strategy_revision),
    FOREIGN KEY (strategy_id, strategy_revision, binding, primary_profile_id, primary_profile_revision)
        REFERENCES ai_registry_strategy_versions
        (strategy_id, revision, binding, primary_profile_id, primary_profile_revision),
    FOREIGN KEY (release_revision, binding, primary_profile_id, primary_profile_revision)
        REFERENCES ai_registry_release_profiles
        (release_revision, binding, profile_id, profile_revision)
);

CREATE TABLE ai_registry_release_bindings (
    release_revision bigint NOT NULL REFERENCES ai_registry_releases (revision),
    binding text NOT NULL CHECK (binding IN (
        'vision', 'content_rating', 'embedding', 'regions', 'compare',
        'semantic', 'affective', 'subject', 'region_embedding', 'enriched', 'rerank'
    )),
    profile_id text,
    profile_revision bigint,
    strategy_id text,
    strategy_revision bigint,
    auto_first boolean NOT NULL DEFAULT false,
    PRIMARY KEY (release_revision, binding),
    CHECK ((profile_id IS NULL) = (profile_revision IS NULL)),
    CHECK ((strategy_id IS NULL) = (strategy_revision IS NULL)),
    CHECK (profile_id IS NULL OR strategy_id IS NULL),
    FOREIGN KEY (release_revision, binding, profile_id, profile_revision)
        REFERENCES ai_registry_release_profiles
        (release_revision, binding, profile_id, profile_revision),
    FOREIGN KEY (release_revision, binding, strategy_id, strategy_revision)
        REFERENCES ai_registry_release_strategies
        (release_revision, binding, strategy_id, strategy_revision)
);

-- A writer may append members only before sealing. Lock the parent row
-- so a concurrent seal cannot race past a member insertion.
CREATE FUNCTION ai_registry_release_member_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    is_sealed boolean;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'AI release member is immutable'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    SELECT sealed INTO is_sealed FROM ai_registry_releases
        WHERE revision = NEW.release_revision FOR UPDATE;
    IF NOT FOUND OR is_sealed THEN
        RAISE EXCEPTION 'AI release is missing or sealed'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER ai_registry_release_profiles_guard
    BEFORE INSERT OR UPDATE OR DELETE ON ai_registry_release_profiles
    FOR EACH ROW EXECUTE FUNCTION ai_registry_release_member_guard();
CREATE TRIGGER ai_registry_release_strategies_guard
    BEFORE INSERT OR UPDATE OR DELETE ON ai_registry_release_strategies
    FOR EACH ROW EXECUTE FUNCTION ai_registry_release_member_guard();
CREATE TRIGGER ai_registry_release_bindings_guard
    BEFORE INSERT OR UPDATE OR DELETE ON ai_registry_release_bindings
    FOR EACH ROW EXECUTE FUNCTION ai_registry_release_member_guard();

CREATE FUNCTION ai_registry_release_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'AI release history is immutable'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    IF OLD.sealed OR NOT NEW.sealed OR NEW.revision IS DISTINCT FROM OLD.revision
       OR NEW.actor IS DISTINCT FROM OLD.actor
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'AI release may only transition once from unsealed to sealed'
            USING ERRCODE = 'integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER ai_registry_release_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_releases
    FOR EACH ROW EXECUTE FUNCTION ai_registry_release_guard();
