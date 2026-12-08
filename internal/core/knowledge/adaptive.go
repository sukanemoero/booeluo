package knowledge

// Adaptive search is an opt-in, image-level retrieval contract. The old
// single-space, multi-space and hybrid requests keep their own meanings.
// Role names identify configured representations, not arbitrary space IDs.
const (
	AdaptivePolicyVersion = "adaptive-retrieval.v1"
	MaxAdaptiveSpaces     = 6
	MaxAdaptiveWindow     = 128
	MaxAdaptiveUnion      = (MaxAdaptiveSpaces + 2) * MaxAdaptiveWindow
	MaxAdaptiveTerms      = 8
)

type FeatureRequirement struct {
	Dimension string `json:"dimension"`
	Tag       string `json:"tag"`
}

type SubjectPredicate struct {
	Kind     string               `json:"kind,omitempty"`
	Features []FeatureRequirement `json:"features,omitempty"`
}

type RelationRequirement struct {
	Kind string           `json:"kind"`
	To   SubjectPredicate `json:"to"`
}

type SubjectRequirement struct {
	SubjectPredicate
	ProfileID string               `json:"profile_id,omitempty"`
	Relation  *RelationRequirement `json:"relation,omitempty"`
}

// LogisticCalibration is an explicitly supplied monotone distance model.
// It is tied to the exact space fingerprint and query profile. SampleID
// identifies an offline fit/evaluation record; the API does not certify it.
// Score = sigmoid(Slope * (Midpoint - distance)).
type LogisticCalibration struct {
	SpaceFingerprint string  `json:"space_fingerprint"`
	QueryProfileID   string  `json:"query_profile_id"`
	SampleID         string  `json:"sample_id"`
	Slope            float64 `json:"slope"`
	Midpoint         float64 `json:"midpoint"`
}

type AdaptiveOptions struct {
	Intent          string                         `json:"intent,omitempty"`
	Strategy        string                         `json:"strategy,omitempty"`
	Roles           []string                       `json:"roles,omitempty"`
	Weights         map[string]float64             `json:"weights,omitempty"`
	Calibrations    map[string]LogisticCalibration `json:"calibrations,omitempty"`
	CandidateWindow int                            `json:"candidate_window,omitempty"`
	TagHints        []string                       `json:"tag_hints,omitempty"`
	RequiredTags    []string                       `json:"required_tags,omitempty"`
	Subject         *SubjectRequirement            `json:"subject,omitempty"`
	// MinScore is an optional lower-bound ranking threshold, not a
	// probability threshold; omitted means no relevance cutoff.
	MinScore *float64 `json:"min_score,omitempty"`
}

// AdaptiveTarget is published by the currently served query adapter.
// Scopes are explicit DOCUMENT scopes; the query member needs text scope.
type AdaptiveTarget struct {
	Role string
	TextTarget
}

// AdaptiveChannel and AdaptivePlan are persisted without raw query text,
// tag strings or subject predicates. The criteria digest commits to them.
type AdaptiveChannel struct {
	Role        string               `json:"role"`
	SpaceID     string               `json:"space_id,omitempty"`
	Weight      float64              `json:"weight"`
	Calibration *LogisticCalibration `json:"calibration,omitempty"`
}

type AdaptivePlan struct {
	UnavailableRoles []string          `json:"unavailable_roles,omitempty"`
	Version          string            `json:"version"`
	Intent           string            `json:"intent"`
	Strategy         string            `json:"strategy"`
	CandidateWindow  int               `json:"candidate_window"`
	CriteriaDigest   string            `json:"criteria_digest"`
	Channels         []AdaptiveChannel `json:"channels"`
	MinScore         *float64          `json:"min_score,omitempty"`
	// Recall counts are diagnostics, not a claim of collection-wide recall.
	UnionCount    int `json:"union_count"`
	EligibleCount int `json:"eligible_count"`
}

type AdaptiveSignal struct {
	Role      string   `json:"role"`
	State     string   `json:"state"` // measured | missing
	Score     *float64 `json:"normalized_score,omitempty"`
	Rank      *int     `json:"rank,omitempty"` // 1-based, within eligible candidate union
	Transform string   `json:"transform,omitempty"`
}

type ConstraintEvidence struct {
	TagState           string             `json:"tag_state"` // not_requested | matched | contradicted | unknown
	SubjectState       string             `json:"subject_state"`
	TagMatches         int                `json:"tag_matches"`
	TagTerms           int                `json:"tag_terms"`
	TagObservationIDs  []string           `json:"tag_observation_ids,omitempty"`
	MatchedSubjectRefs []string           `json:"matched_subject_refs,omitempty"`
	MatchedRelations   []RelationEvidence `json:"matched_relations,omitempty"`
}

type RelationEvidence struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
}

type CandidateAssessment struct {
	SnapshotID   string             `json:"snapshot_id,omitempty"`
	RankingScore float64            `json:"ranking_score"` // pessimistic bound, [0,1]
	UpperBound   float64            `json:"upper_bound"`
	Coverage     float64            `json:"coverage"` // weight of measured channels
	Signals      []AdaptiveSignal   `json:"signals"`
	Constraints  ConstraintEvidence `json:"constraints"`
}

// AdaptiveEvidence is local snapshot material of a visible stored revision.
// Content is never stored in a candidate set or sent by the scoring module.
type AdaptiveEvidence struct {
	Key        RevisionKey
	SnapshotID string
	Content    []byte
}

// AdaptiveInput constrains exact vector recomputation to the bounded union.
// SubjectRefs, when required, restrict a subject signal to the SAME matching
// local subject; empty means no allowed subject vector in that candidate.
type AdaptiveInput struct {
	Key         RevisionKey `json:"key"`
	SubjectRefs []string    `json:"subject_refs"`
}
