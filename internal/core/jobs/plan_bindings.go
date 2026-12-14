package jobs

import "fmt"

// Capability names of the provider steps of the p2 plans, as used by
// SemanticBindings.Requires and by the operator configuration
// (profiles.vision, profiles.embedding, profiles.regions, profiles.compare).
const (
	BindingVision          = "vision"
	BindingContentRating   = "content_rating"
	BindingEmbedding       = "embedding"
	BindingRegions         = "regions"
	BindingCompare         = "compare"
	BindingSemantic        = "semantic"
	BindingAffective       = "affective"
	BindingSubject         = "subject"
	BindingRegionEmbedding = "region_embedding"
	BindingEnriched        = "enriched"
)

// SemanticBindings are the provider profile ids bound to the provider
// steps of the p2 plans: Vision to the vision step, Embedding to
// embed_image, Detect to region_detect and Compare to the compare_pair
// children of compare_select.
//
// Bindings only choose what a NEWLY built plan carries. They are part of
// the plan document and of the request hash, and an accepted job keeps the
// document persisted with it (BindingsOf, BoundPlan), whatever is
// configured later.
type SemanticBindings struct{ Vision, Embedding, Detect, Compare, Semantic, Affective, Subject, RegionEmbedding, Enriched, ContentRating string; ConfigurationRevision int64 }

// DefaultSemanticBindings returns the pinned profile ids. Plans built with
// them have the documents and request hashes the fixed plans always had.
func DefaultSemanticBindings() SemanticBindings {
	return SemanticBindings{Vision: P2VisionProfileID, Embedding: P2EmbeddingProfileID,
		Detect: P2DetectProfileID, Compare: P2CompareProfileID}
}

// IsZero reports whether no binding is set.
func (b SemanticBindings) IsZero() bool { return b == SemanticBindings{} }

// OrDefault returns b, or DefaultSemanticBindings when b is the zero value
// (the meaning of an unset option). Partly set bindings are returned as
// they are: a capability left empty stays unbound, and a plan that needs it
// cannot be built.
func (b SemanticBindings) OrDefault() SemanticBindings {
	if b.IsZero() {
		return DefaultSemanticBindings()
	}
	return b
}

// Requires returns the capability names ("vision", "embedding", "regions",
// "compare") plan version binds to a provider profile, in step order; nil
// for a plan without provider steps of the p2 family (and for an unknown
// version). It depends only on the version, not on the receiver's values.
func (SemanticBindings) Requires(version string) []string {
	if target, ok := ReprocessTarget(version); ok {
		return reprocessBindings(target)
	}
	switch version {
	case P2ContentRatingRefreshPlanVersion:
		return []string{BindingVision}
	case P2IndependentRatingRefreshVersion:
		return []string{BindingContentRating}
	case P2IndependentRatingPlanVersion:
		return append((SemanticBindings{}).Requires(P2FineGrainedPlanVersion), BindingContentRating)
	case P2SemanticV2PlanVersion:
		return []string{BindingVision, BindingEmbedding}
	case P2SemanticV3PlanVersion:
		return []string{BindingVision, BindingEmbedding, BindingRegions, BindingCompare}
	case P2RepresentationPlanVersion:
		return []string{BindingVision, BindingEmbedding, BindingRegions, BindingCompare, BindingSemantic, BindingAffective}
	case P2RepresentationRefreshPlanVersion:
		return []string{BindingSemantic, BindingAffective}
	case P2FineGrainedPlanVersion:
		return []string{BindingVision, BindingEmbedding, BindingRegions, BindingCompare, BindingSemantic, BindingAffective, BindingSubject, BindingRegionEmbedding, BindingEnriched}
	case P2FineGrainedRefreshPlanVersion:
		return []string{BindingRegions, BindingSemantic, BindingAffective, BindingSubject, BindingRegionEmbedding, BindingEnriched}
	case P2SemanticV3RefreshPlanVersion:
		return []string{BindingRegions, BindingCompare}
	}
	return nil
}

// get returns the profile id bound to a capability name.
func (b SemanticBindings) get(capability string) string {
	switch capability {
	case BindingVision:
		return b.Vision
	case BindingContentRating:
		return b.ContentRating
	case BindingEmbedding:
		return b.Embedding
	case BindingRegions:
		return b.Detect
	case BindingCompare:
		return b.Compare
	case BindingSemantic:
		return b.Semantic
	case BindingAffective:
		return b.Affective
	case BindingSubject:
		return b.Subject
	case BindingRegionEmbedding:
		return b.RegionEmbedding
	case BindingEnriched:
		return b.Enriched
	}
	return ""
}

// Missing returns the capabilities plan version requires that b leaves
// empty (nil when the plan can be bound).
func (b SemanticBindings) Missing(version string) []string {
	var out []string
	for _, c := range b.Requires(version) {
		if b.get(c) == "" {
			out = append(out, c)
		}
	}
	return out
}

// PlanWithBindings returns the known plan with the given version, its
// provider steps bound to the profile ids of b. Plans without such steps
// (p0, p1-*, p2-semantic-v1) ignore b. PlanByVersion(v) equals
// PlanWithBindings(v, DefaultSemanticBindings()).
//
// Errors: ErrNotFound for an unknown version; ErrInvalidArgument, naming
// the capability, when a profile id the plan binds is empty or not a valid
// profile id (a plan cannot be built for a capability with no configured
// profile).
func PlanWithBindings(version string,b SemanticBindings)(Plan,error){
    p,err:=planWithBindings(version,b)
    if err==nil{p.ConfigurationRevision=b.ConfigurationRevision}
    return p,err
}

func planWithBindings(version string, b SemanticBindings) (Plan, error) {
	for _, c := range b.Requires(version) {
		switch id := b.get(c); {
		case id == "":
			return Plan{}, fmt.Errorf("%w: plan %s: no provider profile is bound for capability %q", ErrInvalidArgument, version, c)
		case !ValidProfileID(id):
			return Plan{}, fmt.Errorf("%w: plan %s: capability %q: invalid profile id %q", ErrInvalidArgument, version, c, id)
		}
	}
	if target, ok := ReprocessTarget(version); ok {
		return reprocessPlan(target, b)
	}
	switch version {
	case P2ContentRatingRefreshPlanVersion:
		return p2ContentRatingRefresh(b)
	case P2IndependentRatingPlanVersion:
		return independentRatingUpload(b)
	case P2IndependentRatingRefreshVersion:
		return independentRatingRefresh(b)
	case P0PlanVersion:
		return P0EmbeddingPlan(), nil
	case P1StoragePlanVersion:
		return P1StoragePlan(), nil
	case P1StorageMetadataPlanVersion:
		return P1StorageMetadataPlan(), nil
	case P1MetadataRefreshPlanVersion:
		return P1MetadataRefreshPlan(), nil
	case P2SemanticPlanVersion:
		return P2SemanticPlan(), nil
	case P2SemanticV2PlanVersion:
		return p2SemanticV2(b), nil
	case P2SemanticV3PlanVersion:
		return p2SemanticV3(b), nil
	case P2RepresentationPlanVersion:
		if b.Semantic == b.Affective || b.Semantic == b.Embedding || b.Affective == b.Embedding {
			return Plan{}, fmt.Errorf("%w: representation profiles must be distinct", ErrInvalidArgument)
		}
		return p2RepresentationPlan(b), nil
	case P2RepresentationRefreshPlanVersion:
		if b.Semantic == b.Affective {
			return Plan{}, fmt.Errorf("%w: representation profiles must be distinct", ErrInvalidArgument)
		}
		return p2RepresentationRefresh(b), nil
	case P2FineGrainedPlanVersion, P2FineGrainedRefreshPlanVersion:
		seen := map[string]bool{}
		for _, id := range []string{b.Semantic, b.Affective, b.Subject, b.RegionEmbedding, b.Enriched, b.Embedding} {
			if id == "" {
				continue
			}
			if seen[id] {
				return Plan{}, fmt.Errorf("%w: representation profiles must be distinct", ErrInvalidArgument)
			}
			seen[id] = true
		}
		if version == P2FineGrainedPlanVersion {
			return p2FineGrainedPlan(b), nil
		}
		return p2FineGrainedRefresh(b), nil
	case P2SemanticV3RefreshPlanVersion:
		return p2SemanticV3Refresh(b), nil
	}
	return Plan{}, fmt.Errorf("%w: unknown plan %q", ErrNotFound, version)
}

// BindingsOf recovers the semantic bindings of a plan (typically one parsed
// from a persisted document, ParseDocument) by step name: the profile of
// vision, embed_image and region_detect, and of the compare_select child
// template. A field is empty when the plan has no such bound step.
func BindingsOf(p Plan) SemanticBindings {
	b := SemanticBindings{ConfigurationRevision:p.ConfigurationRevision}
	for _, s := range p.Steps {
		switch s.Name {
		case P2VisionStep:
			b.Vision = s.ProfileID
		case P2ContentRatingStep:
			b.ContentRating = s.ProfileID
		case P2EmbedImageStep:
			b.Embedding = s.ProfileID
		case P2EmbedSemanticStep:
			b.Semantic = s.ProfileID
		case P2EmbedAffectiveStep:
			b.Affective = s.ProfileID
		case P2EmbedSubjectStep:
			b.Subject = s.ProfileID
		case P2EmbedRegionStep:
			b.RegionEmbedding = s.ProfileID
		case P2EmbedEnrichedStep:
			b.Enriched = s.ProfileID
		case P2RegionDetectStep:
			b.Detect = s.ProfileID
		case P2CompareSelectStep:
			if s.FanOut != nil {
				b.Compare = s.FanOut.Child.ProfileID
			}
		}
	}
	return b
}

// BoundPlan returns the plan job j was accepted under: its persisted plan
// document, which carries the profile bindings of the time (never the
// currently configured ones). A job without a usable document, or whose
// document names another version, falls back to PlanByVersion of its plan
// version (ErrNotFound when that is unknown). Replay comparison uses it so
// that a request is compared with what the job really is.
func BoundPlan(j Job) (Plan, error) {
	if p, err := ParseDocument(j.Plan); err == nil && p.Version == j.PlanVersion {
		return p, nil
	}
	return PlanByVersion(j.PlanVersion)
}
