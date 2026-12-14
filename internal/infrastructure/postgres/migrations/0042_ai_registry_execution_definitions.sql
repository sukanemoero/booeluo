-- Pin managed execution profiles to their exact immutable draft revisions.
-- Registered legacy identities are not automatically managed definitions.
CREATE TABLE ai_registry_execution_definitions (
    execution_profile_id text PRIMARY KEY REFERENCES ai_registry_profile_versions(execution_profile_id),
    profile_kind text NOT NULL DEFAULT 'profiles' CHECK (profile_kind='profiles'),
    profile_id text NOT NULL,
    profile_revision bigint NOT NULL,
    model_kind text NOT NULL DEFAULT 'models' CHECK (model_kind='models'),
    model_id text NOT NULL,
    model_revision bigint NOT NULL,
    connection_kind text NOT NULL DEFAULT 'connections' CHECK (connection_kind='connections'),
    connection_id text NOT NULL,
    connection_revision bigint NOT NULL,
    analysis_preprocessing text NOT NULL CHECK (octet_length(analysis_preprocessing)<=128),
    FOREIGN KEY (profile_kind,profile_id,profile_revision)
        REFERENCES ai_registry_draft_versions(kind,id,revision),
    FOREIGN KEY (model_kind,model_id,model_revision)
        REFERENCES ai_registry_draft_versions(kind,id,revision),
    FOREIGN KEY (connection_kind,connection_id,connection_revision)
        REFERENCES ai_registry_draft_versions(kind,id,revision)
);
CREATE TRIGGER ai_registry_execution_definition_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_execution_definitions
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();

-- Conservative initial policy: a managed embedding execution identity owns
-- a NEW vector space. Never infer cross-model compatibility from dimensions
-- or a matching space fingerprint. Existing legacy spaces are not adopted.
CREATE TABLE ai_registry_managed_spaces (
    space_id text PRIMARY KEY REFERENCES vector_spaces(id),
    execution_profile_id text NOT NULL UNIQUE REFERENCES provider_profiles(id)
);
CREATE TRIGGER ai_registry_managed_space_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_managed_spaces
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();

CREATE FUNCTION ai_registry_managed_space_member_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    owner_id text;
BEGIN
    SELECT execution_profile_id INTO owner_id FROM ai_registry_managed_spaces WHERE space_id=NEW.space_id;
    IF owner_id IS NOT NULL AND owner_id <> NEW.profile_id THEN
        RAISE EXCEPTION 'managed vector space belongs to another execution profile'
            USING ERRCODE='integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER ai_registry_managed_space_member_guard
    BEFORE INSERT OR UPDATE ON vector_space_members
    FOR EACH ROW EXECUTE FUNCTION ai_registry_managed_space_member_guard();
