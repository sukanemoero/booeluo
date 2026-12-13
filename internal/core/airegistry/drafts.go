package airegistry

import (
	"context"
	"errors"
	"math"
	"regexp"
	"slices"
	"time"
)

// Drafts are credential-free, offline control-plane definitions. A saved
// draft is neither a registered physical execution identity nor a release.
type Kind string

const (
	Connections Kind = "connections"
	Models Kind = "models"
	Profiles Kind = "profiles"
	Strategies Kind = "strategies"
)

var (
	ErrInvalidDraft = errors.New("invalid_draft")
	ErrInUse = errors.New("resource_in_use")
	ErrDraftNotFound = errors.New("draft_not_found")
	connectionID = regexp.MustCompile("^[a-z][a-z0-9_-]{0,62}$")
	modelText = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$")
)

func (k Kind) Valid() bool {
	switch k {
	case Connections, Models, Profiles, Strategies:
		return true
	}
	return false
}

func ValidID(k Kind, id string) bool {
	if k == Connections {
		return connectionID.MatchString(id)
	}
	return k.Valid() && idPattern.MatchString(id)
}

func ValidBinding(b string) bool {
	switch b {
	case "vision", "content_rating", "embedding", "regions", "compare",
		"semantic", "affective", "subject", "region_embedding", "enriched", "rerank":
		return true
	}
	return false
}

func embeddingBinding(b string) bool {
	switch b {
	case "embedding", "semantic", "affective", "subject", "region_embedding", "enriched":
		return true
	}
	return false
}

type ConnectionDraft struct {
	Dialect string `json:"dialect"`
	Target string `json:"target"`
	BaseURL string `json:"base_url"`
	Auth string `json:"auth"`
	Billing string `json:"billing"`
	BudgetAccount string `json:"budget_account_id"`
	ConnectTimeoutMS int64 `json:"connect_timeout_ms,omitempty"`
	RequestTimeoutMS int64 `json:"request_timeout_ms,omitempty"`
	MaxRequestBytes int64 `json:"max_request_bytes,omitempty"`
	MaxResponseBytes int64 `json:"max_response_bytes,omitempty"`
}

type ModelDraft struct {
	Connection Ref `json:"connection"`
	Name string `json:"model_name"`
	UpstreamRevision string `json:"model_revision"`
	Bindings []string `json:"bindings"`
}

// Profile parameters are deliberately typed and limited. They are not
// arbitrary request JSON, and must still be validated by the actual
// capability adapter before materialization or a live test.
type PriceDraft struct {
	PromptPerM string `json:"prompt_per_m,omitempty"`
	CompletionPerM string `json:"completion_per_m,omitempty"`
	ImagePerM string `json:"image_per_m,omitempty"`
	RequestUSD string `json:"request_usd,omitempty"`
	Snapshot string `json:"snapshot"`
}

var draftDecimal=regexp.MustCompile("^[0-9]{1,5}(\\.[0-9]{1,9})?$")
var draftUpstream=regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,63}(/[a-z0-9][a-z0-9._-]{0,63}){0,3}$")

func ValidUpstreams(values []string)bool{
	if len(values)>4{return false}
	seen:=map[string]bool{}
	for _,v:=range values{if !draftUpstream.MatchString(v)||seen[v]{return false};seen[v]=true}
	return true
}

func(p PriceDraft) Valid()bool{
	if len(p.Snapshot)==0||len(p.Snapshot)>128{return false}
	n:=0
	for _,v:=range []string{p.PromptPerM,p.CompletionPerM,p.ImagePerM,p.RequestUSD}{
		if v==""{continue}
		if !draftDecimal.MatchString(v){return false}
		n++
	}
	return n>0
}

// AdapterOptions preserves bounded, typed adapter settings from a reviewed
// legacy registry. It cannot supply arbitrary HTTP headers, paths or bodies.
// Omitting it preserves the original managed-profile.v1 identity.
type AdapterOptions struct {
	ZDR bool `json:"zdr,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	MaxLongSide int `json:"max_long_side,omitempty"`
	MaxImageBytes int `json:"max_image_bytes,omitempty"`
	InputType string `json:"input_type,omitempty"`
	VisionValidationPolicy string `json:"vision_validation_policy,omitempty"`
	VisionOutputPolicy string `json:"vision_output_policy,omitempty"`
	VisionContentRating bool `json:"vision_content_rating,omitempty"`
	VisionCompletionCap int `json:"vision_completion_cap,omitempty"`
	VisionProviderMaxTokens int `json:"vision_provider_max_tokens,omitempty"`
	VisionProviderContextTokens int `json:"vision_provider_context_tokens,omitempty"`
	RatingDetailContract string `json:"rating_detail_contract,omitempty"`
	MaxRegions int `json:"max_regions,omitempty"`
}

func (o AdapterOptions) valid(binding string) bool {
	if o.MaxLongSide < 0 || o.MaxLongSide > 8192 || o.MaxImageBytes < 0 || o.MaxImageBytes > 32<<20 ||
		(o.ReasoningEffort != "" && o.ReasoningEffort != "none" && o.ReasoningEffort != "low") ||
		len(o.InputType) > 64 || o.VisionCompletionCap < 0 || o.VisionCompletionCap > 65536 ||
		o.VisionProviderMaxTokens < 0 || o.VisionProviderMaxTokens > 10000000 ||
		o.VisionProviderContextTokens < 0 || o.VisionProviderContextTokens > 10000000 ||
		(o.VisionValidationPolicy != "" && o.VisionValidationPolicy != "repair-understanding-v1" && o.VisionValidationPolicy != "repair-vision-v1") ||
		(o.VisionOutputPolicy != "" && o.VisionOutputPolicy != "compact-v1") ||
		(o.RatingDetailContract != "" && o.RatingDetailContract != "v1" && o.RatingDetailContract != "v2") ||
		o.MaxRegions < 0 || o.MaxRegions > 8 {
		return false
	}
	if binding != "vision" && (o.VisionContentRating || o.VisionValidationPolicy != "" || o.VisionOutputPolicy != "" ||
		o.VisionCompletionCap != 0 || o.VisionProviderMaxTokens != 0 || o.VisionProviderContextTokens != 0) {
		return false
	}
	if binding != "content_rating" && o.RatingDetailContract != "" || binding != "regions" && o.MaxRegions != 0 {
		return false
	}
	if !embeddingBinding(binding) && o.InputType != "" || (embeddingBinding(binding) || binding == "rerank") && o.ReasoningEffort != "" {
		return false
	}
	return binding != "rerank" || o.MaxLongSide == 0 && o.MaxImageBytes == 0
}

type ProfileDraft struct {
	RoutingOnly []string `json:"routing_only,omitempty"`
	Prices *PriceDraft `json:"prices,omitempty"`
	Model Ref `json:"model"`
	Binding string `json:"binding"`
	Space string `json:"vector_space_id,omitempty"`
	Dimensions int `json:"dimensions,omitempty"`
	Temperature *float64 `json:"temperature,omitempty"`
	MaxOutputTokens int `json:"max_output_tokens,omitempty"`
	TopN int `json:"top_n,omitempty"`
	Adapter *AdapterOptions `json:"adapter,omitempty"`
}

type StrategyDraft struct {
	Binding string `json:"binding"`
	Primary Ref `json:"primary_profile"`
}

type Definition struct {
	Connection *ConnectionDraft `json:"connection,omitempty"`
	Model *ModelDraft `json:"model,omitempty"`
	Profile *ProfileDraft `json:"profile,omitempty"`
	Strategy *StrategyDraft `json:"strategy,omitempty"`
}

type Dependency struct {
	Kind Kind `json:"kind"`
	Ref Ref `json:"ref"`
}

// Validate checks the offline structural shape only. Connection endpoints
// additionally require deployment policy. No method here performs I/O.
func (d Definition) Validate(kind Kind) error {
	n := 0
	for _, present := range []bool{d.Connection != nil, d.Model != nil, d.Profile != nil, d.Strategy != nil} {
		if present {
			n++
		}
	}
	if n != 1 {
		return ErrInvalidDraft
	}
	switch kind {
	case Connections:
		c := d.Connection
		if c == nil || len(c.BaseURL) == 0 || len(c.BaseURL) > 1024 ||
			!connectionID.MatchString(c.BudgetAccount) ||
			!slices.Contains([]string{"openrouter","groq","litellm","ollama","vllm","openai","custom"}, c.Target) ||
			!slices.Contains([]string{"openrouter","openai_compatible"}, c.Dialect) ||
			(c.Target == "openrouter") != (c.Dialect == "openrouter") ||
			(c.Auth != "api_key" && c.Auth != "none") ||
			!slices.Contains([]string{"reported","estimated","free"}, c.Billing) ||
			(c.Billing == "reported" && c.Dialect != "openrouter") ||
			c.ConnectTimeoutMS < 0 || c.ConnectTimeoutMS > 600000 || c.RequestTimeoutMS < 0 || c.RequestTimeoutMS > 600000 ||
			c.MaxRequestBytes < 0 || c.MaxRequestBytes > 32<<20 || c.MaxResponseBytes < 0 || c.MaxResponseBytes > 64<<20 {
			return ErrInvalidDraft
		}
	case Models:
		m := d.Model
		if m == nil || !m.Connection.Valid() || !ValidID(Connections,m.Connection.ID) ||
			!modelText.MatchString(m.Name) || !modelText.MatchString(m.UpstreamRevision) ||
			len(m.Bindings) == 0 || len(m.Bindings) > 11 {
			return ErrInvalidDraft
		}
		seen := map[string]bool{}
		for _, b := range m.Bindings {
			if !ValidBinding(b) || seen[b] {
				return ErrInvalidDraft
			}
			seen[b] = true
		}
	case Profiles:
		p := d.Profile
		if p == nil || !p.Model.Valid() || !ValidBinding(p.Binding) || !ValidUpstreams(p.RoutingOnly) || (p.Prices!=nil&&!p.Prices.Valid()) || (p.Adapter != nil && !p.Adapter.valid(p.Binding)) {
			return ErrInvalidDraft
		}
		if embeddingBinding(p.Binding) {
			if !idPattern.MatchString(p.Space) || p.Dimensions < 1 || p.Dimensions > 16000 ||
				p.Temperature != nil || p.MaxOutputTokens != 0 || p.TopN != 0 {
				return ErrInvalidDraft
			}
		} else if p.Space != "" || p.Dimensions != 0 {
			return ErrInvalidDraft
		} else if p.Binding == "rerank" {
			if p.TopN < 1 || p.TopN > 100 || p.Temperature != nil || p.MaxOutputTokens != 0 {
				return ErrInvalidDraft
			}
		} else {
			limit := 32768
			if p.Binding == "vision" { limit = 65536 }
			if p.MaxOutputTokens < 0 || p.MaxOutputTokens > limit || p.TopN != 0 {
				return ErrInvalidDraft
			}
			if p.Temperature != nil && (math.IsNaN(*p.Temperature) || math.IsInf(*p.Temperature,0) || *p.Temperature < 0 || *p.Temperature > 2) {
				return ErrInvalidDraft
			}
		}
	case Strategies:
		s := d.Strategy
		if s == nil || !s.Primary.Valid() || !ValidBinding(s.Binding) {
			return ErrInvalidDraft
		}
	default:
		return ErrInvalidDraft
	}
	return nil
}

func (d Definition) Dependency(kind Kind) (Dependency, bool) {
	switch {
	case kind == Models && d.Model != nil:
		return Dependency{Connections,d.Model.Connection}, true
	case kind == Profiles && d.Profile != nil:
		return Dependency{Models,d.Profile.Model}, true
	case kind == Strategies && d.Strategy != nil:
		return Dependency{Profiles,d.Strategy.Primary}, true
	}
	return Dependency{}, false
}

// CheckDependency enforces exact declared binding compatibility, not remote
// model availability. The repository checks the referenced revision exists.
func (d Definition) CheckDependency(kind Kind, parent Definition) error {
	switch kind {
	case Models:
		if d.Model == nil || parent.Connection == nil {
			return ErrInvalidDraft
		}
	case Profiles:
		if d.Profile == nil || parent.Model == nil || !slices.Contains(parent.Model.Bindings,d.Profile.Binding) {
			return ErrIncompatible
		}
	case Strategies:
		if d.Strategy == nil || parent.Profile == nil || parent.Profile.Binding != d.Strategy.Binding {
			return ErrIncompatible
		}
	default:
		return ErrInvalidDraft
	}
	return nil
}

type Draft struct {
	Kind Kind `json:"kind"`
	ID string `json:"id"`
	Revision int64 `json:"revision"`
	Definition Definition `json:"definition"`
	UpdatedAt time.Time `json:"updated_at"`
}

type DraftPage struct {
	Items []Draft `json:"items"`
	NextAfter string `json:"next_after,omitempty"`
}

type Mutation struct {
	Actor string
	RequestID string
}

type DraftStore interface {
	SaveDraft(context.Context, Kind, string, int64, Definition, Mutation) (Draft,error)
	GetDraft(context.Context, Kind, string, int64) (Draft,error)
	ListDrafts(context.Context, Kind, string, int) (DraftPage,error)
	DeleteDraft(context.Context, Kind, string, int64, Mutation) error
}
