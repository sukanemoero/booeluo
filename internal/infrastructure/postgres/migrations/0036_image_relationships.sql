-- Bounded local fingerprint evidence. Separate from semantic identity
-- comparison and human graph edges; all computed relations are candidates.
CREATE TABLE image_fingerprints(
	asset_id uuid NOT NULL, revision int NOT NULL, generation bigint NOT NULL,
	source_sha256 bytea NOT NULL CHECK(octet_length(source_sha256)=32),
	algorithm text NOT NULL, pixel_sha256 text NOT NULL CHECK(pixel_sha256 ~ '^[0-9a-f]{64}$'),
	bands text[] NOT NULL CHECK(cardinality(bands) BETWEEN 1 AND 40),
	payload jsonb NOT NULL CHECK(octet_length(payload::text)<=32768),
	job_id uuid NOT NULL REFERENCES jobs(id), step_id uuid NOT NULL REFERENCES job_steps(id),
	created_at timestamptz NOT NULL DEFAULT now(),
	PRIMARY KEY(asset_id,revision,generation,algorithm),
	FOREIGN KEY(asset_id,revision,source_sha256) REFERENCES asset_storage(asset_id,asset_revision,stored_sha256)
);
CREATE INDEX image_fingerprints_pixel_idx ON image_fingerprints(algorithm,pixel_sha256);
CREATE INDEX image_fingerprints_bands_idx ON image_fingerprints USING gin(bands);
CREATE TABLE image_relationship_evidence(
	id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	a_asset_id uuid NOT NULL,a_revision int NOT NULL,a_generation bigint NOT NULL,
	b_asset_id uuid NOT NULL,b_revision int NOT NULL,b_generation bigint NOT NULL,
	algorithm text NOT NULL,relation text NOT NULL,directed boolean NOT NULL,
	verdict text NOT NULL DEFAULT 'candidate' CHECK(verdict IN ('candidate','inconclusive','confirmed','rejected','superseded')),
	evidence jsonb NOT NULL CHECK(octet_length(evidence::text)<=8192),
	job_id uuid NOT NULL REFERENCES jobs(id),step_id uuid NOT NULL REFERENCES job_steps(id),
	created_at timestamptz NOT NULL DEFAULT now(),
	CHECK(a_asset_id<>b_asset_id),
	FOREIGN KEY(a_asset_id,a_revision,a_generation,algorithm) REFERENCES image_fingerprints(asset_id,revision,generation,algorithm),
	FOREIGN KEY(b_asset_id,b_revision,b_generation,algorithm) REFERENCES image_fingerprints(asset_id,revision,generation,algorithm),
	UNIQUE(a_asset_id,a_revision,a_generation,b_asset_id,b_revision,b_generation,algorithm,relation)
);
CREATE INDEX image_rel_a_idx ON image_relationship_evidence(a_asset_id,a_revision,id);
CREATE INDEX image_rel_b_idx ON image_relationship_evidence(b_asset_id,b_revision,id);
