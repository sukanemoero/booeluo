// Package aiwire composes the provider adapters, the campaign budget gate
// and the pinned p2 profiles for the roles that call providers
// (worker-vision, worker-embedding embed_image, api search ports), so
// every role binds the same identities and every live call goes through
// the ledger.
//
// Rules enforced here:
//   - providers.config_file is loaded and validated by the providers
//     package (key file required for non-loopback endpoints).
//   - The ledger is mandatory: Open fails when its status cannot be read.
//     A test ledger directory (ledger.dir) is accepted only for loopback
//     endpoints, so a real provider is only ever reached through the
//     campaign ledger.
//   - Global paid concurrency 1: the ledger refuses a second open paid
//     reservation across processes; the gate serializes within one.
//   - Profiles are pinned: PinnedProfiles derives them from the reviewed
//     OpenRouter defaults (registered by migrate -seed-profiles); a role
//     whose configuration yields a different fingerprint refuses to serve.
package aiwire

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"strings"

	"github.com/sukanemoero/booeluo/internal/core/config"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/provider"
	"github.com/sukanemoero/booeluo/internal/core/vectors"
	"github.com/sukanemoero/booeluo/internal/infrastructure/budget"
	"github.com/sukanemoero/booeluo/internal/infrastructure/providers"
	"github.com/sukanemoero/booeluo/internal/modules/providerstep"
	"github.com/sukanemoero/booeluo/internal/modules/rerank"
)

// RerankProfileID is the pinned text reranker profile.
const RerankProfileID = "or-nemotron-rerank-text-v1"

// Provider is an opened provider configuration with its budget gate.
type Provider struct {
	Config   providers.Config
	Adapters providers.Adapters
	Gate     *budget.Gate
	Recorder budget.Recorder
	Ledger   *budget.CLI
	Phase    budget.Phase
	Loopback bool
}

// IsLoopbackURL reports whether raw is an http(s) URL on a loopback host.
func IsLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Open loads providers.config_file, builds the adapters (reading the key
// file), and checks the ledger.
func Open(ctx context.Context, pc config.ProvidersConfig, rec budget.Recorder, log *slog.Logger) (*Provider, error) {
	if pc.ConfigFile == "" {
		return nil, errors.New("aiwire: providers.config_file is not set")
	}
	cfg, err := providers.LoadConfig(pc.ConfigFile)
	if err != nil {
		return nil, err
	}
	loop := IsLoopbackURL(cfg.Connection.BaseURL)
	if pc.Ledger.Dir != "" && !loop {
		return nil, errors.New("aiwire: providers.ledger.dir (test ledger) is only allowed for a loopback provider endpoint")
	}
	ad, err := providers.Build(cfg)
	if err != nil {
		return nil, err
	}
	led := &budget.CLI{Python: pc.Ledger.Python, Script: pc.Ledger.Script, Dir: pc.Ledger.Dir, Timeout: pc.Ledger.Timeout}
	if _, err := led.Status(ctx); err != nil {
		return nil, fmt.Errorf("aiwire: campaign ledger unavailable: %w", err)
	}
	phase := budget.Phase(pc.Ledger.Phase)
	gate, err := budget.NewGate(led, phase, log)
	if err != nil {
		return nil, err
	}
	return &Provider{Config: cfg, Adapters: ad, Gate: gate, Recorder: rec, Ledger: led, Phase: phase, Loopback: loop}, nil
}

// Guard returns the step guard of p.
func (p *Provider) Guard() providerstep.Guard {
	return providerstep.Guard{Gate: p.Gate, Recorder: p.Recorder, Connection: p.Config.Connection.Name,
		Dialect: string(p.Config.Connection.Dialect)}
}

// VisionProfile is the profile p's vision adapter serves.
func VisionProfile(cfg providers.Config, ad providers.Adapters) (jobs.Profile, error) {
	if ad.Vision == nil {
		return jobs.Profile{}, errors.New("aiwire: no vision model configured")
	}
	params, err := jobs.CanonicalParams(ad.Vision.Params())
	if err != nil {
		return jobs.Profile{}, err
	}
	pr := jobs.Profile{ID: jobs.P2VisionProfileID, Capability: jobs.CapabilityVision, Provider: cfg.Connection.Target,
		Model: cfg.Vision.Model, ModelRevision: "unpinned", PreprocessingFingerprint: "remote-whole-1536",
		Connection: cfg.Connection.Name, ContractVersion: providers.VisionPromptID, Params: params}
	return pr, pr.Validate()
}

// EmbeddingProfile is the profile p's embedding adapter serves.
func EmbeddingProfile(cfg providers.Config, ad providers.Adapters) (jobs.Profile, error) {
	if ad.Embedding == nil {
		return jobs.Profile{}, errors.New("aiwire: no embedding model configured")
	}
	params, err := jobs.CanonicalParams(ad.Embedding.Params())
	if err != nil {
		return jobs.Profile{}, err
	}
	pr := jobs.Profile{ID: jobs.P2EmbeddingProfileID, Capability: jobs.CapabilityEmbedding, Provider: cfg.Connection.Target,
		Model: cfg.Embedding.Model, ModelRevision: "unpinned", Dimension: cfg.Embedding.Dimensions,
		PreprocessingFingerprint: "remote-whole-1536", Connection: cfg.Connection.Name,
		ContractVersion: "openrouter-embeddings.v1", Params: params}
	return pr, pr.Validate()
}

// RerankProfile is the profile p's text reranker serves.
func RerankProfile(cfg providers.Config, ad providers.Adapters) (jobs.Profile, error) {
	if ad.Rerank == nil {
		return jobs.Profile{}, errors.New("aiwire: no rerank model configured")
	}
	params, err := jobs.CanonicalParams(ad.Rerank.Params())
	if err != nil {
		return jobs.Profile{}, err
	}
	id := cfg.Rerank.ID
	if id == "" {
		id = RerankProfileID
	}
	pr := jobs.Profile{ID: id, Capability: jobs.CapabilityRerank, Provider: cfg.Connection.Target,
		Model: cfg.Rerank.Model, ModelRevision: "unpinned", PreprocessingFingerprint: "text-only",
		Connection: cfg.Connection.Name, ContractVersion: "rerank-text.v1", Params: params}
	return pr, pr.Validate()
}

// CheckPinned fails unless p equals the reviewed pinned profile with the
// same id: profiles are immutable, so a config that changes a model,
// routing or price-relevant param under an existing id is refused at
// startup instead of recording requests against the wrong definition.
func CheckPinned(p jobs.Profile) error {
	pinned, err := PinnedProfiles()
	if err != nil {
		return err
	}
	for _, q := range pinned {
		if q.ID == p.ID {
			if q.Fingerprint() != p.Fingerprint() {
				return fmt.Errorf("aiwire: profile %q differs from its reviewed definition (use a new id)", p.ID)
			}
			return nil
		}
	}
	return fmt.Errorf("aiwire: profile %q is not a reviewed profile", p.ID)
}

// DetectionProfile is the profile p's VLM region detector serves
// (p2-semantic-v3 region_detect).
func DetectionProfile(cfg providers.Config, ad providers.Adapters) (jobs.Profile, error) {
	if ad.Detector == nil {
		return jobs.Profile{}, errors.New("aiwire: no region detector model configured")
	}
	if cfg.Regions.ID != jobs.P2DetectProfileID {
		return jobs.Profile{}, fmt.Errorf("aiwire: regions.id must be %q", jobs.P2DetectProfileID)
	}
	params, err := jobs.CanonicalParams(ad.Detector.Params())
	if err != nil {
		return jobs.Profile{}, err
	}
	pr := jobs.Profile{ID: jobs.P2DetectProfileID, Capability: jobs.CapabilityDetection, Provider: cfg.Connection.Target,
		Model: cfg.Regions.Model, ModelRevision: "unpinned", PreprocessingFingerprint: "remote-whole-1536",
		Connection: cfg.Connection.Name, ContractVersion: providers.RegionDetectPromptID, Params: params}
	return pr, pr.Validate()
}

// ComparisonProfile is the profile p's ACG comparison adapter serves
// (p2-semantic-v3 compare_pair).
func ComparisonProfile(cfg providers.Config, ad providers.Adapters) (jobs.Profile, error) {
	if ad.Compare == nil {
		return jobs.Profile{}, errors.New("aiwire: no comparison model configured")
	}
	params, err := jobs.CanonicalParams(ad.Compare.Params())
	if err != nil {
		return jobs.Profile{}, err
	}
	pr := jobs.Profile{ID: jobs.P2CompareProfileID, Capability: jobs.CapabilityComparison, Provider: cfg.Connection.Target,
		Model: cfg.Compare.Model, ModelRevision: "unpinned", PreprocessingFingerprint: "remote-whole-1536",
		Connection: cfg.Connection.Name, ContractVersion: providers.ComparePromptID, Params: params}
	return pr, pr.Validate()
}

// PinnedProfiles are the reviewed p2 profiles (OpenRouter defaults), for
// migrate -seed-profiles. Building them never reads a key.
func PinnedProfiles() ([]jobs.Profile, error) {
	cfg := providers.OpenRouterDefaults("")
	ad, err := providers.BuildPlanOnly(cfg)
	if err != nil {
		return nil, err
	}
	v, err := VisionProfile(cfg, ad)
	if err != nil {
		return nil, err
	}
	e, err := EmbeddingProfile(cfg, ad)
	if err != nil {
		return nil, err
	}
	r, err := RerankProfile(cfg, ad)
	if err != nil {
		return nil, err
	}
	d, err := DetectionProfile(cfg, ad)
	if err != nil {
		return nil, err
	}
	c, err := ComparisonProfile(cfg, ad)
	if err != nil {
		return nil, err
	}
	cfg.Rerank = providers.QwenZDRRerank()
	qad, err := providers.BuildPlanOnly(cfg)
	if err != nil {
		return nil, err
	}
	q, err := RerankProfile(cfg, qad)
	if err != nil {
		return nil, err
	}
	return []jobs.Profile{v, e, r, d, c, q}, nil
}

// VisualSpace is the vector space of the pinned embedding profile.
func VisualSpace() vectors.Space {
	return vectors.Space{ID: jobs.P2VisualSpaceID, Dimension: 1536, Metric: vectors.Cosine, Normalization: vectors.NormNone,
		Description: "p2 whole-image visual space: Gemini Embedding 2 (1536) image documents and text queries"}
}

// VisualMember makes the embedding profile both the image document and
// the text query profile of VisualSpace.
func VisualMember() vectors.Member {
	return vectors.Member{SpaceID: jobs.P2VisualSpaceID, ProfileID: jobs.P2EmbeddingProfileID, Role: vectors.RoleBoth,
		Scopes: []vectors.InputScope{vectors.ScopeFull, vectors.ScopeText}}
}

// queryLogicalID is a fresh logical ID for an interactive call (the
// ledger caps attempts per logical ID; one query is one logical request).
func queryLogicalID(kind string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return kind + "-q-" + hex.EncodeToString(b[:]), nil
}

// QueryEmbedder embeds search text with the pinned embedding profile
// through the budget gate (retrieval.QueryEmbedder).
type QueryEmbedder struct {
	P       *Provider
	Profile jobs.Profile
}

// EmbedQuery implements retrieval.QueryEmbedder.
func (q *QueryEmbedder) EmbedQuery(ctx context.Context, profileID, text string) ([]float32, error) {
	if profileID != q.Profile.ID || q.P.Adapters.Embedding == nil {
		return nil, fmt.Errorf("%w: profile %q is not served here", jobs.ErrInvalidArgument, profileID)
	}
	lid, err := queryLogicalID("embedding")
	if err != nil {
		return nil, err
	}
	items := []provider.EmbedItem{{Text: text}}
	e := q.P.Adapters.Embedding
	var vec []float32
	routing, _ := json.Marshal(q.P.Config.Embedding.Routing)
	summary, _ := json.Marshal(map[string]any{"texts": 1, "chars": len(text)})
	_, err = q.P.Gate.Execute(ctx, q.P.Recorder, budget.Spec{Record: budget.RequestRecord{
		Capability: jobs.CapabilityEmbedding, RequestClass: "embedding.text_query", Connection: q.P.Config.Connection.Name,
		Dialect: string(q.P.Config.Connection.Dialect), ProfileID: q.Profile.ID, Model: q.Profile.Model, Routing: routing,
		LogicalID: lid, EstimatedUSD: e.Estimate(items), InputDigest: providerstep.InputDigest("text_query", lid),
		InputSummary: summary}, Upstream: q.P.Config.Embedding.Routing.Upstream(), Purpose: "search text query",
		PriceSnapshot: q.P.Config.Embedding.Prices.Snapshot}, func(ctx context.Context) (provider.CallInfo, json.RawMessage, error) {
		r, err := e.Embed(ctx, provider.EmbedRequest{Items: items})
		if err != nil {
			return provider.CallInfo{}, nil, err
		}
		if len(r.Vectors) == 1 {
			vec = r.Vectors[0]
		}
		s, _ := json.Marshal(map[string]any{"vectors": len(r.Vectors), "dimension": r.Dimension})
		return r.Info, s, nil
	})
	if err != nil {
		return nil, err
	}
	if vec == nil {
		return nil, errors.New("aiwire: provider returned no query vector")
	}
	return vec, nil
}

// TextReranker is the text-only reranker port (rerank.Reranker). Owner
// decision 2026-12-07: the upstream is not ZDR, so documents and queries
// are TEXT ONLY (captions and tags); an image reference is never resolved
// or sent, and only text->text is declared.
type TextReranker struct {
	P       *Provider
	Profile jobs.Profile
	// MaxDocuments bounds one request (default 20).
	MaxDocuments int
}

// Capabilities implements rerank.Reranker.
func (r *TextReranker) Capabilities(_ context.Context, profileID string) (rerank.Capabilities, error) {
	if profileID != r.Profile.ID || r.P.Adapters.Rerank == nil {
		return rerank.Capabilities{}, &rerank.Error{Code: "profile_unsupported", Class: jobs.ClassBlockedAuthPaymentConfig}
	}
	n := r.MaxDocuments
	if n <= 0 {
		n = 20
	}
	return rerank.Capabilities{TextToText: true, MaxDocuments: n}, nil
}

// Rerank implements rerank.Reranker.
func (r *TextReranker) Rerank(ctx context.Context, req rerank.Request) (rerank.Response, error) {
	if req.ProfileID != r.Profile.ID || r.P.Adapters.Rerank == nil {
		return rerank.Response{}, &rerank.Error{Code: "profile_unsupported", Class: jobs.ClassBlockedAuthPaymentConfig}
	}
	cands := make([]provider.RerankCandidate, len(req.Documents))
	for i, d := range req.Documents {
		if d.Image != nil || d.ArtifactID != "" {
			// Never send or resolve images to the reranker (owner decision).
			return rerank.Response{}, &rerank.Error{Code: "image_documents_refused", Class: jobs.ClassUnsupportedCapability}
		}
		text := strings.TrimSpace(d.Text)
		if text == "" {
			text = "(no caption)"
		}
		if len(text) > provider.MaxRerankDocumentText {
			text = strings.ToValidUTF8(text[:provider.MaxRerankDocumentText], "")
		}
		cands[i] = provider.RerankCandidate{ID: fmt.Sprintf("d%d", i), Text: text}
	}
	lid, err := queryLogicalID("rerank")
	if err != nil {
		return rerank.Response{}, err
	}
	topN := req.TopN
	if topN < 1 || topN > len(cands) {
		topN = len(cands)
	}
	// The query is always plain text here (caption_assisted callers pass
	// the adopted caption text; its provenance is recorded by the rerank
	// module's run, not sent upstream).
	preq := provider.RerankRequest{Query: provider.RerankQuery{Text: req.Query, Origin: provider.QueryText}, Candidates: cands, TopN: topN}
	var out rerank.Response
	routing, _ := json.Marshal(r.P.Config.Rerank.Routing)
	summary, _ := json.Marshal(map[string]any{"documents": len(cands), "top_n": topN})
	_, err = r.P.Gate.Execute(ctx, r.P.Recorder, budget.Spec{Record: budget.RequestRecord{
		Capability: jobs.CapabilityRerank, RequestClass: "rerank.text", Connection: r.P.Config.Connection.Name,
		Dialect: string(r.P.Config.Connection.Dialect), ProfileID: r.Profile.ID, Model: r.Profile.Model, Routing: routing,
		LogicalID: lid, EstimatedUSD: r.P.Adapters.Rerank.Estimate(preq), InputDigest: providerstep.InputDigest("rerank_text", lid), InputSummary: summary},
		Upstream: r.P.Config.Rerank.Routing.Upstream(), Purpose: "search rerank (text only)", PriceSnapshot: r.P.Config.Rerank.Prices.Snapshot},
		func(ctx context.Context) (provider.CallInfo, json.RawMessage, error) {
			res, err := r.P.Adapters.Rerank.Rerank(ctx, preq)
			if err != nil {
				return provider.CallInfo{}, nil, err
			}
			out = rerank.Response{Results: make([]rerank.Result, 0, len(res.Ranked))}
			for _, x := range res.Ranked {
				out.Results = append(out.Results, rerank.Result{Index: x.Index, Score: x.Score})
			}
			s, _ := json.Marshal(map[string]any{"results": len(res.Ranked)})
			return res.Info, s, nil
		})
	if err != nil {
		if pe, ok := provider.AsError(err); ok {
			return rerank.Response{}, &rerank.Error{Code: pe.Code, Class: pe.Class, Err: err}
		}
		return rerank.Response{}, err
	}
	return out, nil
}
