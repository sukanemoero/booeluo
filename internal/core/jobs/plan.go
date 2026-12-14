package jobs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
)

// Fixed P0 execution plan. A plan is versioned and immutable: changing a
// step, its dependencies, profile binding or attempt bound requires a new
// plan version, and accepted jobs keep the plan (and its steps) they were
// created with. There is no workflow language: plans are Go values built
// here and materialized as job_steps rows when a job is accepted.
const (
	// P0PlanVersion names the P0 plan: one embedding step.
	P0PlanVersion = "p0-embedding-v1"
	// P0EmbeddingStep is the name of the P0 embedding step.
	P0EmbeddingStep = "embedding"
	// P0EmbeddingProfileID is the pinned provider profile of the P0
	// embedding step (the deterministic mock embedder).
	P0EmbeddingProfileID = "mock-embedding-v1"
	// P0EmbeddingMaxAttempts bounds worker attempts of the embedding step,
	// including attempts lost to lease expiry.
	P0EmbeddingMaxAttempts = 3
)

// P1 storage plan: permanent storage of an uploaded image in the Booru,
// without any AI step. A later plan version adds the metadata step (B4);
// jobs accepted under p1-storage-v1 keep this one-step plan.
const (
	// P1StoragePlanVersion names the P1 storage plan.
	P1StoragePlanVersion = "p1-storage-v1"
	// P1IngestionStep uploads the staged input to the Booru, verifies the
	// stored original and binds the asset revision to the post.
	P1IngestionStep = "ingestion"
	// P1IngestionMaxAttempts bounds worker attempts of the ingestion step
	// (including attempts lost to lease expiry). External sends are bounded
	// separately (ingestion.max_sends); an attempt that only reconciles
	// does not send.
	P1IngestionMaxAttempts = 8
)

// PlanAcceptsSource reports whether a job of plan version planVersion may
// be bound to an input of source type t: p1-storage-v1 only to a
// staged_upload input (the only input stored permanently), every other
// plan (p0-embedding-v1) only to fixture and staged_mock inputs.
func PlanAcceptsSource(planVersion string, t SourceType) bool {
	if _, ok := ReprocessTarget(planVersion); ok {
		return t == SourceStagedUpload
	}
	switch planVersion {
	case P1StoragePlanVersion, P1StorageMetadataPlanVersion, P1MetadataRefreshPlanVersion, P2SemanticPlanVersion, P2SemanticV2PlanVersion,
		P2SemanticV3PlanVersion, P2SemanticV3RefreshPlanVersion, P2RepresentationPlanVersion, P2RepresentationRefreshPlanVersion, P2FineGrainedPlanVersion, P2FineGrainedRefreshPlanVersion,
		P2ContentRatingRefreshPlanVersion, P2IndependentRatingPlanVersion, P2IndependentRatingRefreshVersion:
		return t == SourceStagedUpload
	}
	return t == SourceFixture || t == SourceStagedMock
}

// P1StoragePlan returns the fixed P1 storage plan (one ingestion step, no
// provider profile).
func P1StoragePlan() Plan {
	return Plan{
		Version: P1StoragePlanVersion,
		Steps:   []StepSpec{{Name: P1IngestionStep, MaxAttempts: P1IngestionMaxAttempts}},
	}
}

// P1 B4: storage followed by source metadata, and an explicit metadata
// refresh of an asset revision that is already stored. p1-storage-v1 keeps
// its one-step meaning; jobs accepted under it never gain a metadata step.
const (
	// P1StorageMetadataPlanVersion names ingestion → metadata.
	P1StorageMetadataPlanVersion = "p1-storage-v2"
	// P1MetadataRefreshPlanVersion names the explicit, authorized refresh:
	// one metadata step bound to a stored staged_upload revision (never an
	// upload; created by the refresh endpoint, not by POST /v1/uploads).
	P1MetadataRefreshPlanVersion = "p1-metadata-refresh-v1"
	// P1MetadataStep reads the bound post's source metadata through the
	// Booru API and records a versioned snapshot.
	P1MetadataStep = "metadata"
	// P1MetadataMaxAttempts bounds worker attempts of the metadata step.
	P1MetadataMaxAttempts = 6
)

// P1StorageMetadataPlan returns p1-storage-v2: ingestion, then metadata
// (which runs only after the ingestion step succeeded, i.e. after verified
// permanent storage).
func P1StorageMetadataPlan() Plan {
	return Plan{
		Version: P1StorageMetadataPlanVersion,
		Steps: []StepSpec{
			{Name: P1IngestionStep, MaxAttempts: P1IngestionMaxAttempts},
			{Name: P1MetadataStep, DependsOn: []string{P1IngestionStep}, MaxAttempts: P1MetadataMaxAttempts},
		},
	}
}

// P1MetadataRefreshPlan returns p1-metadata-refresh-v1 (one metadata step).
func P1MetadataRefreshPlan() Plan {
	return Plan{
		Version: P1MetadataRefreshPlanVersion,
		Steps:   []StepSpec{{Name: P1MetadataStep, MaxAttempts: P1MetadataMaxAttempts}},
	}
}

// StoresPermanently reports whether plan v has the ingestion step (its
// input is a staged_upload that the job stores in the Booru).
func StoresPermanently(v string) bool {
	return v == P1StoragePlanVersion || v == P1StorageMetadataPlanVersion || IsSemanticPlan(v)
}

// AcquiresMetadata reports whether plan v has the metadata step.
func AcquiresMetadata(v string) bool {
	return v == P1StorageMetadataPlanVersion || v == P1MetadataRefreshPlanVersion || IsSemanticPlan(v)
}

// IsUploadPlan reports whether a client may select plan v for POST
// /v1/uploads (the refresh plan is created only by the refresh endpoint).
func IsUploadPlan(v string) bool {
	switch v {
	case P0PlanVersion, P1StoragePlanVersion, P1StorageMetadataPlanVersion, P2SemanticPlanVersion, P2SemanticV2PlanVersion,
		P2SemanticV3PlanVersion, P2RepresentationPlanVersion, P2FineGrainedPlanVersion, P2IndependentRatingPlanVersion:
		return true
	}
	return false
}

// PlanByVersion returns the known plan with the given version (every plan
// a job may be bound to; see IsUploadPlan for the ones a client may select
// on upload) with the default provider profile bindings
// (PlanWithBindings with DefaultSemanticBindings). It returns ErrNotFound
// for any other version.
func PlanByVersion(v string) (Plan, error) {
	return PlanWithBindings(v, DefaultSemanticBindings())
}

// Plan is a versioned execution plan: an ordered list of steps whose
// dependencies name earlier steps (so the graph is acyclic).
type Plan struct {
	// ConfigurationRevision records a managed release. Zero preserves legacy plans.
	ConfigurationRevision int64
	Version string
	Steps   []StepSpec
}

// P0EmbeddingPlan returns the fixed P0 plan.
func P0EmbeddingPlan() Plan {
	return Plan{
		Version: P0PlanVersion,
		Steps: []StepSpec{{
			Name:        P0EmbeddingStep,
			ProfileID:   P0EmbeddingProfileID,
			MaxAttempts: P0EmbeddingMaxAttempts,
		}},
	}
}

// Validate checks the plan version and steps (ValidateSteps, which also
// enforces StepRequiresProfile, the rule the dispatch envelope applies).
func (p Plan) Validate() error {
	if p.ConfigurationRevision<0{return ErrInvalidArgument}
	if !planVersionRe.MatchString(p.Version) {
		return fmt.Errorf("%w: plan version %q must match %s", ErrInvalidArgument, p.Version, planVersionRe)
	}
	return ValidateSteps(p.Steps)
}

// planDocument is the canonical JSON form persisted in jobs.plan.
type planDocument struct {
	ConfigurationRevision int64 `json:"configuration_revision,omitempty"`
	Version string         `json:"version"`
	Steps   []stepDocument `json:"steps"`
}

type stepDocument struct {
	Name        string   `json:"name"`
	DependsOn   []string `json:"depends_on"`
	ProfileID   string   `json:"profile_id,omitempty"`
	MaxAttempts int      `json:"max_attempts"`
	// Extension fields (plan_branches.go); omitted when zero so documents
	// of existing plans are byte-identical.
	OptionalDependsOn []string   `json:"optional_depends_on,omitempty"`
	Optional          bool       `json:"optional,omitempty"`
	FanOut            *fanOutDoc `json:"fan_out,omitempty"`
	FanIn             string     `json:"fan_in,omitempty"`
}

type fanOutDoc struct {
	Kind             BranchKind `json:"kind"`
	ChildName        string     `json:"child_name"`
	ChildProfileID   string     `json:"child_profile_id,omitempty"`
	ChildMaxAttempts int        `json:"child_max_attempts"`
	MaxChildren      int        `json:"max_children"`
	ChildrenOptional bool       `json:"children_optional,omitempty"`
}

// Document returns the canonical JSON document of a valid plan, persisted
// with the job as the record of its bound plan and profile bindings.
func (p Plan) Document() (json.RawMessage, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	doc := planDocument{ConfigurationRevision:p.ConfigurationRevision,Version: p.Version, Steps: make([]stepDocument, len(p.Steps))}
	for i, s := range p.Steps {
		deps := append([]string{}, s.DependsOn...)
		sd := stepDocument{Name: s.Name, DependsOn: deps, ProfileID: s.ProfileID, MaxAttempts: s.MaxAttempts,
			OptionalDependsOn: slices.Clone(s.OptionalDependsOn), Optional: s.Optional, FanIn: s.FanIn}
		if f := s.FanOut; f != nil {
			sd.FanOut = &fanOutDoc{Kind: f.Kind, ChildName: f.Child.Name, ChildProfileID: f.Child.ProfileID,
				ChildMaxAttempts: f.Child.MaxAttempts, MaxChildren: f.MaxChildren, ChildrenOptional: f.ChildrenOptional}
		}
		doc.Steps[i] = sd
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%w: plan document: %v", ErrInvalidArgument, err)
	}
	if len(b) > MaxPlanBytes {
		return nil, fmt.Errorf("%w: plan document exceeds %d bytes", ErrInvalidArgument, MaxPlanBytes)
	}
	return b, nil
}

// Submission is the caller-supplied part of a job request.
type Submission struct {
	Principal      string
	Scope          string
	IdempotencyKey string
	AssetID        string
	AssetRevision  int
	// TraceID is optional (see NewJob.TraceID).
	TraceID string
}

// NewJob binds a submission to the plan: it fills the plan version,
// document, steps (copied) and the canonical request hash
// (JobRequest.Hash over asset, revision, plan version and profile
// bindings), and validates the result.
func (p Plan) NewJob(s Submission) (NewJob, error) {
	doc, err := p.Document()
	if err != nil {
		return NewJob{}, err
	}
	steps := make([]StepSpec, len(p.Steps))
	for i, st := range p.Steps {
		steps[i] = cloneStep(st)
	}
	hash, err := JobRequest{AssetID: s.AssetID, AssetRevision: s.AssetRevision, PlanVersion: p.Version,
		ProfileBindings: ProfileBindings(steps)}.Hash()
	if err != nil {
		return NewJob{}, err
	}
	nj := NewJob{
		Principal: s.Principal, Scope: s.Scope, IdempotencyKey: s.IdempotencyKey, RequestHash: hash,
		AssetID: s.AssetID, AssetRevision: s.AssetRevision,
		PlanVersion: p.Version, Plan: doc, Steps: steps, TraceID: s.TraceID,
	}
	if err := nj.Validate(); err != nil {
		return NewJob{}, err
	}
	return nj, nil
}

// UploadHash returns the request hash of a staged upload of content
// (digest, size, format) under this plan (UploadRequest.Hash with the
// plan version and profile bindings filled in).
func (p Plan) UploadHash(sum [32]byte, size int64, format string) ([32]byte, error) {
	return UploadRequest{SHA256: sum, Size: size, Format: format, PlanVersion: p.Version,
		ProfileBindings: ProfileBindings(p.Steps)}.Hash()
}

// NewStagedJob binds a staged upload to the plan like NewJob, but with the
// given upload request hash (Plan.UploadHash) instead of the asset-based
// JobRequest hash: the asset of an upload is created in the same
// transaction as the job, so the content identity is what the idempotency
// key is bound to.
func (p Plan) NewStagedJob(s Submission, uploadHash [32]byte) (NewJob, error) {
	nj, err := p.NewJob(s)
	if err != nil {
		return NewJob{}, err
	}
	if uploadHash == ([32]byte{}) {
		return NewJob{}, fmt.Errorf("%w: upload request hash is missing", ErrInvalidArgument)
	}
	nj.RequestHash = uploadHash
	return nj, nil
}

// ParseDocument decodes a persisted plan document (jobs.plan) back into a
// Plan and validates it. Documents written before the plan extension have
// none of the extension fields and decode to the same plan. Unknown fields
// are rejected: a document is only ever written by Document.
func ParseDocument(raw json.RawMessage) (Plan, error) {
	if len(raw) == 0 || len(raw) > MaxPlanBytes {
		return Plan{}, fmt.Errorf("%w: plan document must be 1..%d bytes", ErrInvalidArgument, MaxPlanBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var doc planDocument
	if err := dec.Decode(&doc); err != nil {
		return Plan{}, fmt.Errorf("%w: plan document: %v", ErrInvalidArgument, err)
	}
	p := Plan{ConfigurationRevision:doc.ConfigurationRevision,Version: doc.Version, Steps: make([]StepSpec, len(doc.Steps))}
	for i, sd := range doc.Steps {
		st := StepSpec{Name: sd.Name, ProfileID: sd.ProfileID, MaxAttempts: sd.MaxAttempts,
			Optional: sd.Optional, FanIn: sd.FanIn}
		if len(sd.DependsOn) > 0 {
			st.DependsOn = sd.DependsOn
		}
		if len(sd.OptionalDependsOn) > 0 {
			st.OptionalDependsOn = sd.OptionalDependsOn
		}
		if f := sd.FanOut; f != nil {
			st.FanOut = &FanOutSpec{Kind: f.Kind, MaxChildren: f.MaxChildren, ChildrenOptional: f.ChildrenOptional,
				Child: ChildTemplate{Name: f.ChildName, ProfileID: f.ChildProfileID, MaxAttempts: f.ChildMaxAttempts}}
		}
		p.Steps[i] = st
	}
	if err := p.Validate(); err != nil {
		return Plan{}, err
	}
	return p, nil
}

// StepByName returns the static step spec with the given name.
func (p Plan) StepByName(name string) (StepSpec, bool) {
	for _, s := range p.Steps {
		if s.Name == name {
			return cloneStep(s), true
		}
	}
	return StepSpec{}, false
}
