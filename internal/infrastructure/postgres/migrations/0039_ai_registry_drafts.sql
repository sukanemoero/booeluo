-- Offline drafts are not executable identities. Exact historical references
-- remain intact even when an unused logical draft is removed from the list.
-- No credential bytes, active release or runtime configuration live here.
CREATE TABLE ai_registry_drafts (
    kind text NOT NULL CHECK (kind IN ('connections','models','profiles','strategies')),
    id text NOT NULL CHECK (id ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    head_revision bigint NOT NULL CHECK (head_revision > 0),
    deleted boolean NOT NULL DEFAULT false,
    PRIMARY KEY (kind,id)
);

CREATE TABLE ai_registry_draft_versions (
    kind text NOT NULL,
    id text NOT NULL,
    revision bigint NOT NULL CHECK (revision > 0),
    definition jsonb NOT NULL CHECK (jsonb_typeof(definition)='object' AND octet_length(definition::text)<=16384),
    dependency_kind text,
    dependency_id text,
    dependency_revision bigint,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind,id,revision),
    FOREIGN KEY (kind,id) REFERENCES ai_registry_drafts(kind,id),
    FOREIGN KEY (dependency_kind,dependency_id,dependency_revision)
        REFERENCES ai_registry_draft_versions(kind,id,revision) MATCH FULL,
    CHECK (CASE kind
        WHEN 'connections' THEN dependency_kind IS NULL
        WHEN 'models' THEN dependency_kind IS NOT DISTINCT FROM 'connections'
        WHEN 'profiles' THEN dependency_kind IS NOT DISTINCT FROM 'models'
        WHEN 'strategies' THEN dependency_kind IS NOT DISTINCT FROM 'profiles'
        ELSE false END)
);
ALTER TABLE ai_registry_drafts ADD FOREIGN KEY (kind,id,head_revision)
    REFERENCES ai_registry_draft_versions(kind,id,revision) DEFERRABLE INITIALLY DEFERRED;
CREATE INDEX ai_registry_draft_dependency_idx ON ai_registry_draft_versions
    (dependency_kind,dependency_id,dependency_revision);
CREATE INDEX ai_registry_drafts_list_idx ON ai_registry_drafts (kind,id) WHERE NOT deleted;

CREATE TRIGGER ai_registry_draft_version_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_draft_versions
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();

CREATE TABLE ai_registry_draft_audit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind text NOT NULL,
    resource_id text NOT NULL,
    revision bigint NOT NULL,
    action text NOT NULL CHECK (action IN ('create','revise','delete')),
    actor text NOT NULL CHECK (octet_length(actor) BETWEEN 1 AND 128),
    request_id text NOT NULL CHECK (octet_length(request_id) BETWEEN 1 AND 128),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (kind,resource_id,revision) REFERENCES ai_registry_draft_versions(kind,id,revision)
);
CREATE TRIGGER ai_registry_draft_audit_immutable
    BEFORE UPDATE OR DELETE ON ai_registry_draft_audit
    FOR EACH ROW EXECUTE FUNCTION ai_registry_version_immutable();
