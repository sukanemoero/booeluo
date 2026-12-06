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

// MeasuresAttributes reports whether plan v has the attributes step
// (measured by worker-attributes, internal/modules/attributes).
func MeasuresAttributes(v string) bool { return v == P2SemanticPlanVersion }

// UploadPlanVersions lists the plans a client may select on POST
// /v1/uploads (IsUploadPlan), for error messages.
func UploadPlanVersions() []string {
	return []string{P0PlanVersion, P1StoragePlanVersion, P1StorageMetadataPlanVersion, P2SemanticPlanVersion}
}

// StoragePlanVersions lists the plans that store their staged_upload input
// permanently (StoresPermanently), for SQL filters.
func StoragePlanVersions() []string {
	return []string{P1StoragePlanVersion, P1StorageMetadataPlanVersion, P2SemanticPlanVersion}
}

// MetadataPlanVersions lists the plans with a metadata step
// (AcquiresMetadata), for SQL filters.
func MetadataPlanVersions() []string {
	return []string{P1StorageMetadataPlanVersion, P1MetadataRefreshPlanVersion, P2SemanticPlanVersion}
}
