-- Fine-grained representation inputs retain their exact subject/crop source.
-- Existing full, region, text and legacy enriched identities remain valid.
ALTER TABLE embedding_vectors ADD COLUMN subject_ref text;
ALTER TABLE embedding_vectors DROP CONSTRAINT embedding_vectors_input_identity_check;
ALTER TABLE embedding_vectors ADD CONSTRAINT embedding_vectors_input_identity_check
    CHECK (CASE input_scope
        WHEN 'full' THEN asset_id IS NOT NULL AND semantic_snapshot_id IS NULL AND text_digest IS NULL
        WHEN 'region' THEN asset_id IS NOT NULL AND artifact_id IS NOT NULL
                           AND semantic_snapshot_id IS NULL AND text_digest IS NULL
        WHEN 'text' THEN text_digest IS NOT NULL AND artifact_id IS NULL
                        AND (semantic_snapshot_id IS NULL OR (asset_id IS NOT NULL AND text_kind = 'snapshot'))
        WHEN 'enriched' THEN asset_id IS NOT NULL AND semantic_snapshot_id IS NOT NULL
                            AND (artifact_id IS NULL OR (text_digest IS NOT NULL AND text_kind IS NOT DISTINCT FROM 'snapshot'))
        ELSE false END);
ALTER TABLE embedding_vectors ADD CONSTRAINT embedding_vectors_subject_ref_check
    CHECK (subject_ref IS NULL OR (
        subject_ref ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/s[1-8]$'
        AND input_scope = 'text' AND asset_id IS NOT NULL AND semantic_snapshot_id IS NOT NULL
        AND text_kind IS NOT DISTINCT FROM 'snapshot'));
