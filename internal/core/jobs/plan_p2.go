package jobs

// P2 semantic plan skeleton (S2 runtime). It stores an uploaded image
// exactly like p1-storage-v2 (ingestion, then source metadata), verifies
// the stored revision once, and then runs the image-analysis branches in
// bounded parallel, each dispatched to its own role subject
// (imagegraph.jobs.<step>) so independent workers plug in:
//
//	ingestion ──► metadata (optional)
//	    │
//	    └──► verify_stored ──► attributes (required) ──────────────┐
//	                      ├──► vision (optional) ─────────────────┤
//	                      └──► embed_image (optional) ──► index   ├──► snapshot
//	                                                  (optional)  │
//	         metadata, vision, embed_image: optional deps ────────┘
//
// A failed optional branch is recorded as missing evidence; the job ends
// succeeded with partial results (AggregateOutcomes, MissingEvidence).
// snapshot is the fan-in point: it requires attributes and waits for the
// optional branches to be terminal. No step binds a provider profile yet:
// a provider profile binding changes the plan identity and is introduced
// with a new plan version (for example p2-semantic-v2) once the provider
// team registers its immutable profiles.
const (
	// P2SemanticPlanVersion names the plan.
	P2SemanticPlanVersion = "p2-semantic-v1"
	// P2VerifyStoredStep re-reads the durable storage record of the
	// revision (state stored, stored digest, generation) and records the
	// verified stored identity every analysis step binds to.
	P2VerifyStoredStep = "verify_stored"
	// P2AttributesStep measures technical image attributes (required).
	P2AttributesStep = "attributes"
	// P2VisionStep produces structured vision observations (optional).
	P2VisionStep = "vision"
	// P2EmbedImageStep produces the whole-image vector (optional).
	P2EmbedImageStep = "embed_image"
	// P2IndexStep makes the image vector searchable (optional, needs
	// embed_image).
	P2IndexStep = "index"
	// P2SnapshotStep fuses the available evidence into a semantic
	// snapshot (required fan-in point).
	P2SnapshotStep = "snapshot"
)

// Attempt bounds of the p2 steps (ingestion and metadata keep their P1
// bounds).
const (
	P2VerifyStoredMaxAttempts = 6
	P2AttributesMaxAttempts   = 5
	P2VisionMaxAttempts       = 4
	P2EmbedImageMaxAttempts   = 4
	P2IndexMaxAttempts        = 5
	P2SnapshotMaxAttempts     = 5
)

// P2SemanticPlan returns p2-semantic-v1.
func P2SemanticPlan() Plan {
	return Plan{
		Version: P2SemanticPlanVersion,
		Steps: []StepSpec{
			{Name: P1IngestionStep, MaxAttempts: P1IngestionMaxAttempts},
			{Name: P1MetadataStep, DependsOn: []string{P1IngestionStep}, MaxAttempts: P1MetadataMaxAttempts, Optional: true},
			{Name: P2VerifyStoredStep, DependsOn: []string{P1IngestionStep}, MaxAttempts: P2VerifyStoredMaxAttempts},
			{Name: P2AttributesStep, DependsOn: []string{P2VerifyStoredStep}, MaxAttempts: P2AttributesMaxAttempts},
			{Name: P2VisionStep, DependsOn: []string{P2VerifyStoredStep}, MaxAttempts: P2VisionMaxAttempts, Optional: true},
			{Name: P2EmbedImageStep, DependsOn: []string{P2VerifyStoredStep}, MaxAttempts: P2EmbedImageMaxAttempts, Optional: true},
			{Name: P2IndexStep, DependsOn: []string{P2EmbedImageStep}, MaxAttempts: P2IndexMaxAttempts, Optional: true},
			{Name: P2SnapshotStep, DependsOn: []string{P2AttributesStep},
				OptionalDependsOn: []string{P1MetadataStep, P2VisionStep, P2EmbedImageStep},
				MaxAttempts:       P2SnapshotMaxAttempts},
		},
	}
}

// p2-semantic-v2 (integration C1): the same graph with the pinned provider
// profiles bound to the provider steps, which changes the plan identity
// (request hashes include profile bindings), so it is a new version.
// vision and embed_image depend on attributes, the step that writes the
// whole-jpeg-1536.v1 derivative they send; snapshot also waits for index.
//
//	ingestion ──► metadata (optional) ─────────────────────────────────┐
//	    └──► verify_stored ──► attributes ──► vision (optional) ───────┤
//	                                │                                  ├──► snapshot
//	                                └──► embed_image (optional) ──► index (optional)
const (
	// P2SemanticV2PlanVersion names the profile-bound plan.
	P2SemanticV2PlanVersion = "p2-semantic-v2"
	// P2VisionProfileID is the pinned vision profile (OpenRouter Qwen,
	// structured output, reasoning off).
	P2VisionProfileID = "or-qwen4-vision-v1"
	// P2EmbeddingProfileID is the pinned whole-image embedding profile
	// (OpenRouter Gemini Embedding 2, 1536 dimensions).
	P2EmbeddingProfileID = "or-gemini-embed2-1536-v1"
	// P2VisualSpaceID is the vector space of P2EmbeddingProfileID (cosine,
	// 1536): image documents and text queries of the same profile.
	P2VisualSpaceID = "p2-visual-gemini2-1536-v1"
)

// P2SemanticV2Plan returns p2-semantic-v2 with the pinned profiles
// (DefaultSemanticBindings); PlanWithBindings binds configured ones.
func P2SemanticV2Plan() Plan { return p2SemanticV2(DefaultSemanticBindings()) }

// p2SemanticV2 builds p2-semantic-v2 with the vision and embedding
// profiles of b (not validated here: see PlanWithBindings).
func p2SemanticV2(b SemanticBindings) Plan {
	return Plan{
		Version: P2SemanticV2PlanVersion,
		Steps: []StepSpec{
			{Name: P1IngestionStep, MaxAttempts: P1IngestionMaxAttempts},
			{Name: P1MetadataStep, DependsOn: []string{P1IngestionStep}, MaxAttempts: P1MetadataMaxAttempts, Optional: true},
			{Name: P2VerifyStoredStep, DependsOn: []string{P1IngestionStep}, MaxAttempts: P2VerifyStoredMaxAttempts},
			{Name: P2AttributesStep, DependsOn: []string{P2VerifyStoredStep}, MaxAttempts: P2AttributesMaxAttempts},
			{Name: P2VisionStep, DependsOn: []string{P2AttributesStep}, ProfileID: b.Vision,
				MaxAttempts: P2VisionMaxAttempts, Optional: true},
			{Name: P2EmbedImageStep, DependsOn: []string{P2AttributesStep}, ProfileID: b.Embedding,
				MaxAttempts: P2EmbedImageMaxAttempts, Optional: true},
			{Name: P2IndexStep, DependsOn: []string{P2EmbedImageStep}, MaxAttempts: P2IndexMaxAttempts, Optional: true},
			{Name: P2SnapshotStep, DependsOn: []string{P2AttributesStep},
				OptionalDependsOn: []string{P1MetadataStep, P2VisionStep, P2EmbedImageStep, P2IndexStep},
				MaxAttempts:       P2SnapshotMaxAttempts},
		},
	}
}

// IsSemanticPlan reports whether v is a p2 semantic plan (any version).
// The v3 refresh plan is not one: it neither stores, measures nor
// acquires metadata (see VerifiesStored, HasRegionBranches).
func IsSemanticPlan(v string) bool {
	return v == P2SemanticPlanVersion || v == P2SemanticV2PlanVersion || v == P2SemanticV3PlanVersion || v == P2RepresentationPlanVersion || v == P2FineGrainedPlanVersion || v == P2IndependentRatingPlanVersion
}

// MeasuresAttributes reports whether plan v has the attributes step
// (measured by worker-attributes, internal/modules/attributes).
func MeasuresAttributes(v string) bool {
	if target, ok := ReprocessTarget(v); ok {
		return target == ImageRelationshipsCapability || target == P2VisionStep || target == P2ContentRatingStep || target == P2EmbedImageStep
	}
	return IsSemanticPlan(v) || v == P2ContentRatingRefreshPlanVersion || v == P2IndependentRatingRefreshVersion
}

// BuildsSnapshot includes the explicit stored-image refresh, which is not
// an upload plan and must not inherit ingestion or automatic writeback.
func BuildsSnapshot(v string) bool {
	if target, ok := ReprocessTarget(v); ok {
		return target == P2VisionStep || target == P2ContentRatingStep || target == P2SnapshotStep
	}
	return IsSemanticPlan(v) || v == P2ContentRatingRefreshPlanVersion || v == P2IndependentRatingRefreshVersion
}

// UploadPlanVersions lists the plans a client may select on POST
// /v1/uploads (IsUploadPlan), for error messages.
func UploadPlanVersions() []string {
	return []string{P0PlanVersion, P1StoragePlanVersion, P1StorageMetadataPlanVersion, P2SemanticPlanVersion, P2SemanticV2PlanVersion, P2SemanticV3PlanVersion, P2RepresentationPlanVersion, P2FineGrainedPlanVersion, P2IndependentRatingPlanVersion}
}

// StoragePlanVersions lists the plans that store their staged_upload input
// permanently (StoresPermanently), for SQL filters.
func StoragePlanVersions() []string {
	return []string{P1StoragePlanVersion, P1StorageMetadataPlanVersion, P2SemanticPlanVersion, P2SemanticV2PlanVersion, P2SemanticV3PlanVersion, P2RepresentationPlanVersion, P2FineGrainedPlanVersion, P2IndependentRatingPlanVersion}
}

// MetadataPlanVersions lists the plans with a metadata step
// (AcquiresMetadata), for SQL filters.
func MetadataPlanVersions() []string {
	return []string{P1StorageMetadataPlanVersion, P1MetadataRefreshPlanVersion, P2SemanticPlanVersion, P2SemanticV2PlanVersion, P2SemanticV3PlanVersion, P2RepresentationPlanVersion, P2FineGrainedPlanVersion, P2IndependentRatingPlanVersion}
}
