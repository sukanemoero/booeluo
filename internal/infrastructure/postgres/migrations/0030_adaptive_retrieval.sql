-- Adaptive sets have 0..6 vector spaces (zero for local evidence search).
-- Legacy sets retain their 1..4 spaces requirement. The original checks
-- were inline column checks; discover only the owning single-column check.
DO $$
DECLARE
    check_name name;
    matches integer;
BEGIN
    SELECT count(*), min(conname::text)::name INTO matches, check_name
    FROM pg_constraint WHERE conrelid='retrieval_candidate_sets'::regclass
      AND contype='c' AND conkey=ARRAY[(SELECT attnum FROM pg_attribute
        WHERE attrelid='retrieval_candidate_sets'::regclass AND attname='spaces')];
    IF matches<>1 THEN RAISE EXCEPTION 'expected one retrieval spaces check, got %',matches; END IF;
    EXECUTE format('ALTER TABLE retrieval_candidate_sets DROP CONSTRAINT %I',check_name);
    SELECT count(*), min(conname::text)::name INTO matches, check_name
    FROM pg_constraint WHERE conrelid='retrieval_candidates'::regclass
      AND contype='c' AND conkey=ARRAY[(SELECT attnum FROM pg_attribute
        WHERE attrelid='retrieval_candidates'::regclass AND attname='components')];
    IF matches<>1 THEN RAISE EXCEPTION 'expected one retrieval components check, got %',matches; END IF;
    EXECUTE format('ALTER TABLE retrieval_candidates DROP CONSTRAINT %I',check_name);
END $$;
ALTER TABLE retrieval_candidate_sets ADD CONSTRAINT retrieval_spaces_versioned_check
    CHECK (jsonb_typeof(spaces)='array' AND
       CASE WHEN params ? 'adaptive' THEN jsonb_array_length(spaces) BETWEEN 0 AND 6
       ELSE jsonb_array_length(spaces) BETWEEN 1 AND 4 END);
ALTER TABLE retrieval_candidates ADD COLUMN assessment jsonb;
ALTER TABLE retrieval_candidates ADD COLUMN evidence_snapshot_id uuid;
ALTER TABLE retrieval_candidates ADD CONSTRAINT retrieval_assessment_snapshot_fkey
    FOREIGN KEY (evidence_snapshot_id, asset_id, asset_revision)
    REFERENCES semantic_snapshots (id, asset_id, asset_revision);
ALTER TABLE retrieval_candidates ADD CONSTRAINT retrieval_assessment_check
    CHECK ((assessment IS NULL AND evidence_snapshot_id IS NULL) OR
      (assessment IS NOT NULL AND jsonb_typeof(assessment)='object'
       AND octet_length(assessment::text)<=8192
       AND fusion_score IS NOT NULL AND fusion_score BETWEEN 0 AND 1
       AND coalesce(assessment->>'snapshot_id','')=coalesce(evidence_snapshot_id::text,'')));
ALTER TABLE retrieval_candidates ADD CONSTRAINT retrieval_components_versioned_check
    CHECK (jsonb_typeof(components)='array' AND
      (jsonb_array_length(components) BETWEEN 1 AND 8 OR
       (jsonb_array_length(components)=0 AND assessment IS NOT NULL AND evidence_snapshot_id IS NOT NULL)));
