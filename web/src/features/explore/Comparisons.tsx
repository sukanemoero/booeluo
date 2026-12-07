// Image comparison: each planned pair side by side with per-dimension
// judgments (policy verdict, model verdict, policy adjustment, confidence
// labelled uncalibrated), untrusted evidence notes, and refused / failed /
// canceled / pending pairs stated as such (never as a result).
import { Link } from 'react-router'
import type { ComparisonList, ComparisonPair } from '../../core/api/types'
import { safeMediaPath } from '../../core/api/client'
import { shortId } from '../../core/format'
import { JudgmentTable, StatusBadge, Thumbnail, type Tone } from '../../core/ui'
import { previewPath } from './api'

const PAIR_STATE: Record<ComparisonPair['state'], { tone: Tone; label: (p: ComparisonPair) => string }> = {
  judged: { tone: 'ok', label: () => 'judged' },
  refused: { tone: 'warn', label: (p) => `not sent: ${(p.reason ?? 'refused').replace(/_/g, ' ')}` },
  failed: { tone: 'error', label: (p) => `failed: ${p.reason ?? 'error'}` },
  canceled: { tone: 'neutral', label: (p) => `canceled: ${p.reason ?? 'canceled'}` },
  pending: { tone: 'pending', label: () => 'pending' },
}

function Side({ r, tag }: { r: ComparisonPair['a']; tag: string }) {
  const src = r.region_id ? safeMediaPath(`/v1/regions/${r.region_id}/crop`) : previewPath(r.asset_id)
  return (
    <figure>
      <Link to={`/explore/assets/${r.asset_id}`} aria-label={`${tag}: image ${shortId(r.asset_id)}`}>
        <Thumbnail src={src} alt={`${tag}: image ${shortId(r.asset_id)}${r.region_id ? ' (region crop)' : ''}`} />
      </Link>
      <figcaption>
        {tag} · <span className="mono">{shortId(r.asset_id)}</span>
        {r.region_id ? ' region' : ''}
      </figcaption>
    </figure>
  )
}

export function PairView({ p }: { p: ComparisonPair }) {
  const st = PAIR_STATE[p.state]
  return (
    <li className="pair-cmp" data-pair-state={p.state}>
      <Side r={p.a} tag="A" />
      <Side r={p.b} tag="B" />
      <div className="stack">
        <div className="row">
          <span className="mono">{p.key}</span>
          <StatusBadge tone={st.tone} label={st.label(p)} />
          {p.real_person_excluded && <StatusBadge tone="neutral" icon="ban" label="real person: no identity judgment" />}
          {p.profile_id && <span className="small muted mono">{p.profile_id}</span>}
          {p.policy_version && <span className="small muted mono">{p.policy_version}</span>}
        </div>
        {p.state === 'judged' && p.judgments.length > 0 && <JudgmentTable judgments={p.judgments} />}
        {p.state === 'refused' && <p className="small">Nothing was sent to the provider for this pair. An approval and a new analysis refresh plan a new comparison.</p>}
        {p.evidence.length > 0 && (
          <details>
            <summary className="small">
              Evidence ({p.evidence.length}){p.untrusted_notes ? ' · notes are untrusted model text' : ''}
            </summary>
            <ul className="rows small">
              {p.evidence.map((e, i) => (
                <li key={i}>
                  <span className="mono">{e.dimension}</span> {e.relation} · cue <span className="mono">{e.cue}</span> · image {e.image}
                  {e.note && <q className="muted"> {e.note}</q>}
                </li>
              ))}
            </ul>
            {p.evidence_dropped && (p.evidence_dropped.duplicates > 0 || p.evidence_dropped.over_cap > 0) && (
              <p className="small muted">
                Dropped by normalization: {p.evidence_dropped.duplicates} duplicate, {p.evidence_dropped.over_cap} over the cap.
              </p>
            )}
          </details>
        )}
      </div>
    </li>
  )
}

export function ComparisonRuns({ data }: { data: ComparisonList }) {
  if (data.comparison_runs.length === 0) return <p className="muted">No comparison run for this image.</p>
  return (
    <div className="stack">
      <p className="small muted">
        Character and work are judged separately. Confidence is the model&apos;s uncalibrated self-report, never a probability. Nothing is merged from these judgments.
        {data.hidden_pairs > 0 && ` ${data.hidden_pairs} pair(s) hidden: the other image is not visible to you.`}
      </p>
      {data.comparison_runs.map((r) => (
        <section key={r.id} className="stack" aria-label={`Comparison run ${shortId(r.id)}`}>
          <div className="row small">
            <StatusBadge tone={r.outcome === 'expanded' ? 'info' : 'neutral'} label={`run ${r.outcome.replace(/_/g, ' ')}`} />
            <span className="num">
              {r.pairs.length} of at most {r.max_pairs} pairs
            </span>
            {r.skipped_candidates > 0 && <span className="num muted">{r.skipped_candidates} candidate(s) skipped</span>}
            <span className="mono muted">{r.contract_version}</span>
          </div>
          {r.pairs.length > 0 && (
            <ul className="pairs-list">
              {r.pairs.map((p) => (
                <PairView key={p.id} p={p} />
              ))}
            </ul>
          )}
        </section>
      ))}
    </div>
  )
}
