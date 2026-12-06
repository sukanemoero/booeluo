package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"

	"github.com/sukanemoero/booeluo/internal/core/provider"
)

// RerankConfig configures the rerank adapter. Documents are text only
// (owner decision): the adapter has no way to send an image.
type RerankConfig struct {
	Model   string  `yaml:"model"`
	Routing Routing `yaml:"routing"`
}

// Rerank is the text rerank adapter.
type Rerank struct {
	c   *Client
	cfg RerankConfig
}

// NewRerank validates cfg against the client's connection.
func NewRerank(c *Client, cfg RerankConfig) (*Rerank, error) {
	if !c.conn.Supports(CapRerankText) {
		return nil, fmt.Errorf("provider connection %q does not declare capability %s", c.conn.Name, CapRerankText)
	}
	if !safeIDRe.MatchString(cfg.Model) {
		return nil, errors.New("rerank: model is required")
	}
	if err := cfg.Routing.validate(c.conn.Dialect); err != nil {
		return nil, fmt.Errorf("rerank: %w", err)
	}
	return &Rerank{c: c, cfg: cfg}, nil
}

// Config returns the configuration.
func (r *Rerank) Config() RerankConfig { return r.cfg }

// Params are the result-affecting request parameters (for the profile).
func (r *Rerank) Params() map[string]any {
	return map[string]any{"documents": "text_only", "routing_only": r.cfg.Routing.Only}
}

func (r *Rerank) body(req provider.RerankRequest) map[string]any {
	docs := make([]string, len(req.Candidates))
	for i, c := range req.Candidates {
		docs[i] = c.Text
	}
	b := map[string]any{"model": r.cfg.Model, "query": req.Query.Text, "documents": docs, "top_n": req.TopN}
	if r.c.conn.Dialect == DialectOpenRouter {
		b["provider"] = r.cfg.Routing.body()
	}
	return b
}

// Plan describes the request without query or document text.
func (r *Rerank) Plan(req provider.RerankRequest) map[string]any {
	ep, _ := r.c.conn.endpoint(r.c.conn.Paths.Rerank)
	p := map[string]any{"capability": "rerank", "endpoint": ep, "dialect": r.c.conn.Dialect, "model": r.cfg.Model,
		"query_origin": req.Query.Origin, "documents": len(req.Candidates), "document_kind": "text", "top_n": req.TopN,
		"estimate_usd": "0"}
	if r.c.conn.Dialect == DialectOpenRouter {
		p["provider"] = r.cfg.Routing.body()
	}
	return p
}

type rerankResponse struct {
	ID       string `json:"id"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Results  []struct {
		Index          *int        `json:"index"`
		RelevanceScore json.Number `json:"relevance_score"`
	} `json:"results"`
	Usage *usageJSON `json:"usage"`
}

// Rerank implements provider.Reranker.
func (r *Rerank) Rerank(ctx context.Context, req provider.RerankRequest) (provider.RerankResult, error) {
	if err := req.Validate(); err != nil {
		return provider.RerankResult{}, invalidInput("rerank_request_invalid", "rerank request is invalid", err)
	}
	resp, err := r.c.postJSON(ctx, r.c.conn.Paths.Rerank, r.body(req))
	if err != nil {
		return provider.RerankResult{}, err
	}
	info := provider.CallInfo{HTTPStatus: resp.Status, Duration: resp.Duration}
	var rr rerankResponse
	dec := json.NewDecoder(bytes.NewReader(resp.Body))
	dec.UseNumber()
	if err := dec.Decode(&rr); err != nil {
		return provider.RerankResult{}, invalidOutput("invalid_response", "provider response is not valid JSON", info, nil)
	}
	info.RequestID, info.Model, info.Upstream = safeField(rr.ID), safeField(rr.Model), safeField(rr.Provider)
	if usage, err := rr.Usage.toUsage(); err == nil {
		info.Usage = usage
	}
	n := len(req.Candidates)
	if want := min(req.TopN, n); len(rr.Results) != want {
		return provider.RerankResult{}, invalidOutput("rerank_count_mismatch",
			fmt.Sprintf("provider returned %d results, expected %d", len(rr.Results), want), info, nil)
	}
	seen := make([]bool, n)
	ranked := make([]provider.Ranked, 0, len(rr.Results))
	for _, res := range rr.Results {
		if res.Index == nil || *res.Index < 0 || *res.Index >= n || seen[*res.Index] {
			return provider.RerankResult{}, invalidOutput("rerank_index_invalid", "provider returned an invalid or duplicated index", info, nil)
		}
		seen[*res.Index] = true
		s, err := strconv.ParseFloat(string(res.RelevanceScore), 64)
		if err != nil || math.IsNaN(s) || math.IsInf(s, 0) {
			return provider.RerankResult{}, invalidOutput("rerank_score_invalid", "provider returned a non-finite score", info, nil)
		}
		ranked = append(ranked, provider.Ranked{CandidateID: req.Candidates[*res.Index].ID, Index: *res.Index, Score: s})
	}
	// Higher is more relevant; ties keep the original candidate order.
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].Score != ranked[j].Score {
			return ranked[i].Score > ranked[j].Score
		}
		return ranked[i].Index < ranked[j].Index
	})
	for i := range ranked {
		ranked[i].Rank = i + 1
	}
	return provider.RerankResult{Origin: req.Query.Origin, CaptionRef: req.Query.CaptionRef,
		ScoreDirection: provider.ScoreHigherIsMoreRelevant, Ranked: ranked, Info: info}, nil
}

var _ provider.Reranker = (*Rerank)(nil)
