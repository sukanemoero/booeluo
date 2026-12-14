-- The canonical draft pointer references a sealed, non-active candidate.
-- Saving bindings cannot activate a provider or publish a worker config.
CREATE TABLE ai_registry_configuration_head (
    singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
    draft_revision bigint REFERENCES ai_registry_releases(revision)
);
INSERT INTO ai_registry_configuration_head(singleton) VALUES(true);
