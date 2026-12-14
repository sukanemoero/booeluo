-- Credential bytes are AES-256-GCM ciphertext only. The operator's master
-- key is not stored in the database. The key identity detects accidental
-- mismatch; master-key rotation requires a separate protected procedure.
CREATE TABLE ai_registry_credential_authority (
    singleton boolean PRIMARY KEY CHECK (singleton),
    key_id text NOT NULL CHECK (key_id ~ '^[0-9a-f]{64}$')
);
CREATE TRIGGER ai_registry_credential_authority_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_credential_authority
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();

CREATE TABLE ai_registry_credentials (
    kind text NOT NULL DEFAULT 'connections' CHECK (kind='connections'),
    connection_id text NOT NULL,
    connection_revision bigint NOT NULL,
    generation bigint NOT NULL CHECK (generation>0),
    encrypted bytea,
    revoked boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (connection_id,connection_revision),
    FOREIGN KEY (kind,connection_id,connection_revision)
        REFERENCES ai_registry_draft_versions(kind,id,revision),
    CHECK ((revoked AND encrypted IS NULL) OR
           (NOT revoked AND encrypted IS NOT NULL AND octet_length(encrypted) BETWEEN 29 AND 4124))
);

CREATE TABLE ai_registry_credential_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    connection_id text NOT NULL,
    connection_revision bigint NOT NULL,
    generation bigint NOT NULL CHECK(generation>0),
    action text NOT NULL CHECK (action IN ('set','revoke')),
    actor text NOT NULL CHECK(octet_length(actor) BETWEEN 1 AND 128),
    request_id text NOT NULL CHECK(octet_length(request_id) BETWEEN 1 AND 128),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (connection_id,connection_revision)
        REFERENCES ai_registry_credentials(connection_id,connection_revision)
);
CREATE TRIGGER ai_registry_credential_audit_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_credential_audit
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();

-- The live credential may only advance generations. Historical metadata
-- remains in audit; the previous secret is not retained on rotation.
CREATE FUNCTION ai_registry_credential_guard() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'credential metadata must be retained' USING ERRCODE='integrity_constraint_violation';
    END IF;
    IF NEW.kind IS DISTINCT FROM OLD.kind OR NEW.connection_id IS DISTINCT FROM OLD.connection_id
       OR NEW.connection_revision IS DISTINCT FROM OLD.connection_revision
       OR NEW.generation<>OLD.generation+1 THEN
        RAISE EXCEPTION 'credential generation must advance exactly once' USING ERRCODE='integrity_constraint_violation';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER ai_registry_credential_guard
    BEFORE UPDATE OR DELETE ON ai_registry_credentials
    FOR EACH ROW EXECUTE FUNCTION ai_registry_credential_guard();
