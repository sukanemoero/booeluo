// AtlasScatter: a labelled 2-D projection (space, algorithm, scopes,
// coverage). Insufficient data is an explicit state with no plot; a small
// N is drawn but flagged; clusters are never drawn or implied.
import type { Projection, ProjectionPoint } from '../api/types'
import { atlasState, coverageText, READABLE_POINTS, scalePoints, scopesOf } from '../atlas/scale'
import { formatTime } from '../format'
import { EmptyState } from './States'
import { StatusBadge } from './Status'

const SIZE = 520

export function AtlasLabels({ pr }: { pr: Projection }) {
  return (
    <dl className="kv atlas-labels" aria-label="Projection labels">
      <dt>Space</dt>
      <dd className="mono break">{pr.space_id}</dd>
      <dt>Algorithm</dt>
      <dd className="mono">{pr.algorithm}</dd>
      <dt>Scopes</dt>
      <dd>{scopesOf(pr)}</dd>
      <dt>Computed</dt>
      <dd className="num">{formatTime(pr.created_at)}</dd>
      {pr.input_digest && (
        <>
          <dt>Input revision</dt>
          <dd className="mono" title={pr.input_digest}>
            {pr.input_digest.slice(0, 12)}
          </dd>
        </>
      )}
      <dt>Coverage</dt>
      <dd>{coverageText(pr)}</dd>
      <dt>Minimum</dt>
      <dd className="num">{pr.min_points ?? '—'} vectors</dd>
    </dl>
  )
}

export function AtlasScatter({ pr, onSelect }: { pr: Projection; onSelect?: (p: ProjectionPoint) => void }) {
  const st = atlasState(pr)
  if (st.kind === 'insufficient') {
    return (
      <div className="atlas-insufficient" data-atlas-state="insufficient_data">
        <EmptyState title="Insufficient data: no projection drawn" icon="info">
          <p>
            {st.have != null && st.need != null
              ? `The space holds ${st.have} vector${st.have === 1 ? '' : 's'} in scope; a projection needs at least ${st.need}.`
              : `A projection needs at least ${st.need ?? 'more'} vectors.`}{' '}
            No points, layout or clusters are produced.
          </p>
          {st.note && <p className="small muted">{st.note}</p>}
        </EmptyState>
      </div>
    )
  }
  if (st.kind === 'empty') {
    return (
      <EmptyState title="No visible points" icon="ban">
        {st.hidden ? `${st.hidden} point(s) are hidden because you cannot see their images.` : 'The projection has no points.'}
      </EmptyState>
    )
  }
  const pts = scalePoints(pr.points ?? [], SIZE)
  return (
    <figure className="atlas" data-atlas-state={st.kind}>
      {st.kind === 'few' && (
        <p className="notice" role="note">
          <StatusBadge tone="warn" label={`only ${st.shown} points`} /> With fewer than {READABLE_POINTS} points, distances and gaps are not evidence of groups. No clusters are computed.
        </p>
      )}
      <svg viewBox={`0 0 ${SIZE} ${SIZE}`} className="atlas-svg" role="group" aria-label={`Projection with ${pts.length} points`}>
        <rect x={0.5} y={0.5} width={SIZE - 1} height={SIZE - 1} className="atlas-frame" />
        <text x={SIZE / 2} y={SIZE - 6} textAnchor="middle" className="atlas-axis">
          component 1 (no units)
        </text>
        <text x={10} y={SIZE / 2} textAnchor="middle" className="atlas-axis" transform={`rotate(-90 10 ${SIZE / 2})`}>
          component 2 (no units)
        </text>
        {pts.map(({ p, x, y }) => (
          <circle
            key={p.embedding_id}
            cx={x}
            cy={y}
            r={5}
            className="atlas-pt"
            tabIndex={onSelect ? 0 : undefined}
            role={onSelect ? 'button' : undefined}
            aria-label={`image ${(p.asset_id ?? '').slice(0, 8)} revision ${p.revision ?? '?'}`}
            onClick={() => onSelect?.(p)}
            onKeyDown={(ev) => {
              if (onSelect && (ev.key === 'Enter' || ev.key === ' ')) {
                ev.preventDefault()
                onSelect(p)
              }
            }}
          >
            <title>{`asset ${(p.asset_id ?? '').slice(0, 8)} rev ${p.revision ?? '?'}`}</title>
          </circle>
        ))}
      </svg>
      <figcaption className="small muted">PCA projection; positions approximate relative similarity only. No clusters are computed or drawn.</figcaption>
    </figure>
  )
}
