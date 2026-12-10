-- Dedicated moderation evidence is not an ordinary image-understanding
-- classification. Preserve all existing kinds and rows; no data rewrite.
ALTER TABLE observations DROP CONSTRAINT observations_kind_check;
ALTER TABLE observations ADD CONSTRAINT observations_kind_check
    CHECK (kind IN ('classification', 'caption', 'tag', 'technical_tag',
        'comparison', 'ocr_text', 'entity_candidate', 'region', 'content_rating'));
