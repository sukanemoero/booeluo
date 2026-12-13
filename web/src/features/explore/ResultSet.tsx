// One candidate set: the space/profile it searched, the rerank state
// (applied, skipped, unavailable), hidden candidates, and every candidate
// with its raw distances (not probabilities), fusion and rerank scores.
import { Link } from 'react-router'
import type { CandidateSet } from '../../core/api/types'
import { formatTime, shortId } from '../../core/format'
import { StatusBadge, Thumbnail, type Tone } from '../../core/ui'
import { previewPath } from './api'
import { orderedCandidates, rerankScore, rerankState, spaceSummary } from './searchModel'

const RERANK_TONE: Record<'applied' | 'skipped' | 'unavailable', Tone> = { applied: 'ok', skipped: 'neutral', unavailable: 'warn' }

export function ResultSet({ set }: { set: CandidateSet }) {
  const rs = rerankState(set)
  const cands = orderedCandidates(set)
  return (
    <section className="panel" aria-labelledby="rs-h" data-set={set.id}>
      <div className="panel-head">
        <h2 id="rs-h">
          {cands.length} result{cands.length === 1 ? '' : 's'} <span className="muted small">({set.query_kind} search)</span>
        </h2>
        <span className="small muted num">{formatTime(set.created_at)}</span>
      </div>
      <dl className="kv" aria-label="How this result set was produced">
        <dt>Space / profile</dt>
        <dd className="mono break" data-testid="set-space">
          {spaceSummary(set)}
        </dd>
        {set.fusion && (
          <>
            <dt>Fusion</dt>
            <dd>{set.fusion.toUpperCase()} (raw distances stay per component; ranking evidence, not probability)</dd>
          </>
        )}
        <dt>Rerank</dt>
        <dd data-rerank-state={rs.kind}>
          <StatusBadge tone={RERANK_TONE[rs.kind]} label={rs.label} />
        </dd>
        <dt>Order</dt>
        <dd className="mono">{set.ranking_source ?? 'retrieval'}</dd>
        {set.origin_asset_id && (
          <>
            <dt>Origin</dt>
            <dd>
              <Link to={`/explore/assets/${set.origin_asset_id}`} className="mono">
                {shortId(set.origin_asset_id)}
              </Link>{' '}
              <span className="muted">(excluded from results)</span>
            </dd>
          </>
        )}
        {(set.hidden_candidates ?? 0) > 0 && (
          <>
            <dt>Hidden</dt>
            <dd>{set.hidden_candidates} candidate(s) withheld: no longer active, stored or visible to you</dd>
          </>
        )}
      </dl>
      {cands.length === 0 ? (
        <p className="muted">No candidates in this space for this query.</p>
      ) : (
        <ol className="results" aria-label="Results in ranking order">
          {cands.map((c, i) => {
            const rr = rerankScore(set, c.candidate_id)
            return (
              <li key={c.candidate_id} className="result">
                <Link to={`/explore/assets/${c.asset_id}`} className="result-media" aria-label={`Result ${i + 1}: image ${shortId(c.asset_id)}`}>
                  <Thumbnail src={previewPath(c.asset_id)} alt={`image ${shortId(c.asset_id)}`} />
                </Link>
                <div className="result-body">
                  <span className="num">
                    #{i + 1} <span className="muted">retrieval #{(c.ordinal ?? 0) + 1}</span>
                  </span>
                  {(c.components ?? []).map((k, j) => (
                    <span key={j} className="small num">
                      {k.origin} {k.input_scope}: distance {k.distance?.toFixed(4)} <span className="muted">({k.metric}, raw; smaller is closer)</span>
                    </span>
                  ))}
                  {c.fusion_score != null && <span className="small num">{c.fusion_score_kind ?? set.fusion ?? 'fusion'} {c.fusion_score.toFixed(4)}</span>}
                  {rr != null && <span className="small num">rerank relevance {rr.toFixed(3)} <span className="muted">(higher is better)</span></span>}
                </div>
              </li>
            )
          })}
        </ol>
      )}
    </section>
  )
}
