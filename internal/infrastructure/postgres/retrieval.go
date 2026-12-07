package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	corecontent "github.com/sukanemoero/booeluo/internal/core/content"
	"github.com/sukanemoero/booeluo/internal/core/jobs"
	"github.com/sukanemoero/booeluo/internal/core/knowledge"
	"github.com/sukanemoero/booeluo/internal/core/vectors"
)

// RetrievalStore persists immutable candidate sets and rerank runs
// (migration 0019) and serves the material a rerank needs.
type RetrievalStore struct {
	pool *pgxpool.Pool
}

// NewRetrievalStore returns a RetrievalStore using pool.
func NewRetrievalStore(pool *pgxpool.Pool) *RetrievalStore { return &RetrievalStore{pool: pool} }

type spaceJSON struct {
	Origin         string `json:"origin"`
	SpaceID        string `json:"space_id"`
	Fingerprint    string `json:"space_fingerprint"`
	QueryProfileID string `json:"query_profile_id"`
	Metric         string `json:"metric"`
}

type paramsJSON struct {
	TopK   int      `json:"top_k"`
	Scopes []string `json:"scopes"`
	Fusion string   `json:"fusion,omitempty"`
}

type componentJSON struct {
	Origin      string  `json:"origin"`
	SpaceID     string  `json:"space_id"`
	EmbeddingID string  `json:"embedding_id"`
	Scope       string  `json:"input_scope"`
	Rank        int     `json:"rank"`
	Distance    float64 `json:"distance"`
	Metric      string  `json:"metric"`
}

// SaveCandidateSet inserts the set and its candidates in one transaction
// and returns it with the generated IDs.
func (s *RetrievalStore) SaveCandidateSet(ctx context.Context, n knowledge.NewCandidateSet) (knowledge.CandidateSet, error) {
	if len(n.Candidates) > vectors.MaxTopK {
		return knowledge.CandidateSet{}, fmt.Errorf("%w: too many candidates", jobs.ErrInvalidArgument)
	}
	sp := make([]spaceJSON, len(n.Spaces))
	for i, u := range n.Spaces {
		sp[i] = spaceJSON{u.Origin, u.SpaceID, u.Fingerprint, u.QueryProfileID, string(u.Metric)}
	}
	pj := paramsJSON{TopK: n.TopK, Scopes: []string{}, Fusion: n.Fusion}
	for _, sc := range n.Scopes {
		pj.Scopes = append(pj.Scopes, string(sc))
	}
	spaces, _ := json.Marshal(sp)
	params, _ := json.Marshal(pj)
	var digest []byte
	if n.QueryDigest != nil {
		digest = n.QueryDigest[:]
	}
	var origin *string
	var originRev *int
	if n.OriginAssetID != "" {
		origin, originRev = &n.OriginAssetID, &n.OriginRevision
	}
	set := knowledge.CandidateSet{Principal: n.Principal, QueryKind: n.QueryKind, OriginAssetID: n.OriginAssetID,
		OriginRevision: n.OriginRevision, Spaces: n.Spaces, TopK: n.TopK, Fusion: n.Fusion}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO retrieval_candidate_sets (principal, query_kind, query_digest, origin_asset_id, origin_revision,
			    spaces, params, candidate_count)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id::text, created_at`,
			n.Principal, n.QueryKind, digest, origin, originRev, spaces, params, len(n.Candidates)).
			Scan(&set.ID, &set.CreatedAt); err != nil {
			return err
		}
		for i, c := range n.Candidates {
			comps := make([]componentJSON, len(c.Components))
			for j, k := range c.Components {
				comps[j] = componentJSON{k.Origin, k.SpaceID, k.EmbeddingID, string(k.Scope), k.Rank, k.Distance, string(k.Metric)}
			}
			cj, _ := json.Marshal(comps)
			if err := tx.QueryRow(ctx, `
				INSERT INTO retrieval_candidates (set_id, ordinal, asset_id, asset_revision, artifact_id, components, fusion_score)
				VALUES ($1, $2, $3, $4, NULLIF($5, '')::uuid, $6, $7) RETURNING id::text`,
				set.ID, i, c.AssetID, c.Revision, c.ArtifactID, cj, c.FusionScore).Scan(&c.ID); err != nil {
				return err
			}
			c.Ordinal = i
			set.Candidates = append(set.Candidates, c)
		}
		return nil
	})
	if err != nil {
		return knowledge.CandidateSet{}, mapErr(err)
	}
	return set, nil
}

// CandidateSet reads a set visible to the viewer (its creator or an
// administrator; otherwise jobs.ErrNotFound) with its rerank runs.
// Candidates whose asset is no longer active, stored and current, or no
// longer visible to the viewer, are withheld at read time and counted in
// hidden.
func (s *RetrievalStore) CandidateSet(ctx context.Context, v knowledge.Viewer, id string) (set knowledge.CandidateSet, hidden int, err error) {
	if !corecontent.ValidUUID(id) {
		return set, 0, fmt.Errorf("%w: candidate set", jobs.ErrNotFound)
	}
	var spaces, params []byte
	var origin *string
	var originRev *int
	err = s.pool.QueryRow(ctx, `
		SELECT id::text, principal, query_kind, origin_asset_id::text, origin_revision, spaces, params, created_at
		FROM retrieval_candidate_sets WHERE id = $1`, id).
		Scan(&set.ID, &set.Principal, &set.QueryKind, &origin, &originRev, &spaces, &params, &set.CreatedAt)
	if err != nil {
		return set, 0, wrapNotFound(err, "candidate set")
	}
	if !v.Admin && v.Principal != set.Principal {
		return knowledge.CandidateSet{}, 0, fmt.Errorf("%w: candidate set", jobs.ErrNotFound)
	}
	if origin != nil {
		set.OriginAssetID, set.OriginRevision = *origin, *originRev
	}
	var sp []spaceJSON
	var pj paramsJSON
	if err := json.Unmarshal(spaces, &sp); err != nil {
		return set, 0, err
	}
	if err := json.Unmarshal(params, &pj); err != nil {
		return set, 0, err
	}
	for _, u := range sp {
		set.Spaces = append(set.Spaces, knowledge.SpaceUse{Origin: u.Origin, SpaceID: u.SpaceID, Fingerprint: u.Fingerprint,
			QueryProfileID: u.QueryProfileID, Metric: vectors.Metric(u.Metric)})
	}
	set.TopK, set.Fusion = pj.TopK, pj.Fusion
	var owner *string
	if !v.Admin {
		owner = &v.Principal
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.ordinal, c.asset_id::text, c.asset_revision, coalesce(c.artifact_id::text, ''), c.components,
		       c.fusion_score,
		       a.lifecycle = 'active' AND a.current_revision = c.asset_revision AND r.lifecycle = 'active'
		       AND st.state = 'stored' AND ($2::text IS NULL OR a.owner_principal = $2::text)
		       AND (c.artifact_id IS NULL OR ar.lifecycle = 'active')
		       AND NOT EXISTS (SELECT 1 FROM asset_integrity qi WHERE qi.asset_id = a.id AND qi.quarantined) AS visible
		FROM retrieval_candidates c
		JOIN assets a ON a.id = c.asset_id
		JOIN asset_revisions r ON r.asset_id = c.asset_id AND r.revision = c.asset_revision
		LEFT JOIN asset_storage st ON st.asset_id = c.asset_id AND st.asset_revision = c.asset_revision
		LEFT JOIN artifacts ar ON ar.id = c.artifact_id
		WHERE c.set_id = $1 ORDER BY c.ordinal`, id, owner)
	if err != nil {
		return set, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var c knowledge.Candidate
		var cj []byte
		var visible *bool
		if err := rows.Scan(&c.ID, &c.Ordinal, &c.AssetID, &c.Revision, &c.ArtifactID, &cj, &c.FusionScore, &visible); err != nil {
			return set, 0, err
		}
		if visible == nil || !*visible {
			hidden++
			continue
		}
		var comps []componentJSON
		if err := json.Unmarshal(cj, &comps); err != nil {
			return set, 0, err
		}
		for _, k := range comps {
			c.Components = append(c.Components, knowledge.Component{Origin: k.Origin, SpaceID: k.SpaceID, EmbeddingID: k.EmbeddingID,
				Scope: vectors.InputScope(k.Scope), Rank: k.Rank, Distance: k.Distance, Metric: vectors.Metric(k.Metric)})
		}
		set.Candidates = append(set.Candidates, c)
	}
	if err := rows.Err(); err != nil {
		return set, 0, err
	}
	set.Reranks, err = s.rerankRuns(ctx, id)
	return set, hidden, err
}

func (s *RetrievalStore) rerankRuns(ctx context.Context, setID string) ([]knowledge.RerankRun, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, set_id::text, strategy, capability, reranker_profile_id, coalesce(caption_observation_id::text, ''),
		       coalesce(caption_snapshot_id::text, ''), status, coalesce(error_code, ''), coalesce(error_class, ''),
		       required, score_direction, top_n, created_at
		FROM rerank_runs WHERE set_id = $1 ORDER BY created_at, id`, setID)
	if err != nil {
		return nil, err
	}
	runs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (knowledge.RerankRun, error) {
		var k knowledge.RerankRun
		err := r.Scan(&k.ID, &k.SetID, &k.Strategy, &k.Capability, &k.ProfileID, &k.CaptionObservationID,
			&k.CaptionSnapshotID, &k.Status, &k.ErrorCode, &k.ErrorClass, &k.Required, &k.ScoreDirection, &k.TopN, &k.CreatedAt)
		return k, err
	})
	if err != nil {
		return nil, err
	}
	for i := range runs {
		rows, err := s.pool.Query(ctx, `SELECT candidate_id::text, rank, score FROM rerank_scores WHERE run_id = $1 ORDER BY rank`, runs[i].ID)
		if err != nil {
			return nil, err
		}
		runs[i].Scores, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (knowledge.RerankScore, error) {
			var sc knowledge.RerankScore
			err := r.Scan(&sc.CandidateID, &sc.Rank, &sc.Score)
			return sc, err
		})
		if err != nil {
			return nil, err
		}
	}
	return runs, nil
}

// SaveRerankRun persists a run and its scores (candidate IDs must belong
// to the set).
func (s *RetrievalStore) SaveRerankRun(ctx context.Context, principal string, queryDigest [32]byte, run knowledge.RerankRun,
	candidateCount int) (knowledge.RerankRun, error) {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO rerank_runs (set_id, principal, strategy, capability, reranker_profile_id, query_digest,
			    caption_observation_id, caption_snapshot_id, status, error_code, error_class, required, candidate_count, top_n)
			VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, '')::uuid, NULLIF($8, '')::uuid, $9, NULLIF($10, ''), NULLIF($11, ''),
			    $12, $13, $14)
			RETURNING id::text, score_direction, created_at`,
			run.SetID, principal, run.Strategy, run.Capability, run.ProfileID, queryDigest[:], run.CaptionObservationID,
			run.CaptionSnapshotID, run.Status, run.ErrorCode, run.ErrorClass, run.Required, candidateCount, run.TopN).
			Scan(&run.ID, &run.ScoreDirection, &run.CreatedAt); err != nil {
			return err
		}
		for _, sc := range run.Scores {
			tag, err := tx.Exec(ctx, `
				INSERT INTO rerank_scores (run_id, candidate_id, rank, score)
				SELECT $1, c.id, $3, $4 FROM retrieval_candidates c WHERE c.id = $2 AND c.set_id = $5`,
				run.ID, sc.CandidateID, sc.Rank, sc.Score, run.SetID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return fmt.Errorf("%w: candidate %s is not in the set", jobs.ErrInvalidArgument, sc.CandidateID)
			}
		}
		return nil
	})
	if err != nil {
		return knowledge.RerankRun{}, mapErr(err)
	}
	return run, nil
}

// RerankMaterial returns the candidates of a set (original order) with
// their verified stored references and their text document: the adopted
// caption, the adopted tags and the model_unscored tag candidates
// (semantic.StateModelUnscored, labeled as unverified):
// "<caption> Tags: a, b Unverified model tags: c, d" (text only, the
// reranker never receives images). Candidates that
// are no longer visible/active are omitted.
func (s *RetrievalStore) RerankMaterial(ctx context.Context, v knowledge.Viewer, setID string) ([]knowledge.RerankMaterial, error) {
	var owner *string
	if !v.Admin {
		owner = &v.Principal
	}
	rows, err := s.pool.Query(ctx, `
		SELECT c.id::text, c.asset_id::text, c.asset_revision, a.generation, st.stored_sha256,
		       coalesce(c.artifact_id::text, ''),
		       coalesce((SELECT concat_ws(' ', NULLIF(ss.content #>> '{caption,text}', ''),
		                        'Tags: ' || (SELECT string_agg(t ->> 'tag', ', ' ORDER BY t ->> 'tag')
		                         FROM jsonb_array_elements(coalesce(ss.content -> 'tags', '[]'::jsonb)) t),
		                        'Unverified model tags: ' || (SELECT string_agg(t ->> 'tag', ', ' ORDER BY t ->> 'tag')
		                         FROM jsonb_array_elements(coalesce(ss.content -> 'tag_candidates', '[]'::jsonb)) t
		                         WHERE t ->> 'state' = 'model_unscored'))
		                 FROM semantic_snapshots ss
		                 WHERE ss.asset_id = c.asset_id AND ss.asset_revision = c.asset_revision
		                 ORDER BY ss.snapshot_version DESC LIMIT 1), '')
		FROM retrieval_candidates c
		JOIN assets a ON a.id = c.asset_id
		JOIN asset_revisions r ON r.asset_id = c.asset_id AND r.revision = c.asset_revision
		JOIN asset_storage st ON st.asset_id = c.asset_id AND st.asset_revision = c.asset_revision
		LEFT JOIN artifacts ar ON ar.id = c.artifact_id
		WHERE c.set_id = $1 AND a.lifecycle = 'active' AND a.current_revision = c.asset_revision AND r.lifecycle = 'active'
		  AND st.state = 'stored' AND (c.artifact_id IS NULL OR ar.lifecycle = 'active')
		  AND ($2::text IS NULL OR a.owner_principal = $2::text)
		  AND NOT EXISTS (SELECT 1 FROM asset_integrity qi WHERE qi.asset_id = a.id AND qi.quarantined)
		ORDER BY c.ordinal`, setID, owner)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (knowledge.RerankMaterial, error) {
		var m knowledge.RerankMaterial
		var sum []byte
		err := r.Scan(&m.CandidateID, &m.Ref.AssetID, &m.Ref.Revision, &m.Ref.Generation, &sum, &m.ArtifactID, &m.Caption)
		copy(m.Ref.StoredSHA256[:], sum)
		return m, err
	})
}

// AdoptedCaption returns the adopted caption of the latest snapshot of a
// visible revision with its provenance (observation and snapshot IDs);
// knowledge.ErrNoCaption when there is none.
func (s *RetrievalStore) AdoptedCaption(ctx context.Context, v knowledge.Viewer, assetID string, revision int) (text, observationID, snapshotID string, err error) {
	var owner *string
	if !v.Admin {
		owner = &v.Principal
	}
	var t, o *string
	err = s.pool.QueryRow(ctx, `
		SELECT ss.id::text, ss.content #>> '{caption,text}', ss.content #>> '{caption,observation_id}'
		FROM semantic_snapshots ss JOIN assets a ON a.id = ss.asset_id
		WHERE ss.asset_id = $1 AND ss.asset_revision = $2 AND a.lifecycle = 'active' AND NOT EXISTS (SELECT 1 FROM asset_integrity qi WHERE qi.asset_id = a.id AND qi.quarantined)
		  AND ($3::text IS NULL OR a.owner_principal = $3::text)
		ORDER BY ss.snapshot_version DESC LIMIT 1`, assetID, revision, owner).Scan(&snapshotID, &t, &o)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", "", knowledge.ErrNoCaption
		}
		return "", "", "", err
	}
	if t == nil || o == nil || *t == "" || !corecontent.ValidUUID(*o) {
		return "", "", "", knowledge.ErrNoCaption
	}
	return *t, *o, snapshotID, nil
}

// VisibleRevision returns the current revision of an asset visible to the
// viewer (jobs.ErrNotFound otherwise).
func (s *RetrievalStore) VisibleRevision(ctx context.Context, v knowledge.Viewer, assetID string) (int, error) {
	if !corecontent.ValidUUID(assetID) {
		return 0, fmt.Errorf("%w: asset", jobs.ErrNotFound)
	}
	var owner *string
	if !v.Admin {
		owner = &v.Principal
	}
	var rev int
	err := s.pool.QueryRow(ctx, `SELECT current_revision FROM assets WHERE id = $1 AND lifecycle = 'active'
		AND ($2::text IS NULL OR owner_principal = $2::text) AND NOT EXISTS (SELECT 1 FROM asset_integrity qi WHERE qi.asset_id = assets.id AND qi.quarantined)`, assetID, owner).Scan(&rev)
	return rev, wrapNotFound(err, "asset")
}

// RerankProfile checks that id is a registered rerank profile
// (jobs.ErrInvalidArgument otherwise), so no port call is made for an
// unknown or wrong-capability profile.
func (s *RetrievalStore) RerankProfile(ctx context.Context, id string) error {
	var capability string
	err := s.pool.QueryRow(ctx, `SELECT capability FROM provider_profiles WHERE id = $1`, id).Scan(&capability)
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: rerank profile %q is not registered", jobs.ErrInvalidArgument, id)
	}
	if err != nil {
		return err
	}
	if capability != string(jobs.CapabilityRerank) {
		return fmt.Errorf("%w: profile %q is not a rerank profile", jobs.ErrInvalidArgument, id)
	}
	return nil
}
