// GraphView: a bounded neighborhood drawn radially (center, hop 1, hop 2)
// with its limits always visible. Candidate nodes and edges are dashed;
// confirmed ones solid; status is also written in text (never colour or
// line style alone). Every node is keyboard focusable; the edge table is
// the accessible equivalent of the drawing and carries the evidence.
import type { GraphEdge, GraphNode, Subgraph } from '../api/types'
import { edgeStatusLabel, graphBounds, isCandidate, layoutGraph, nodeLabel } from '../graph/layout'
import { StatusBadge } from './Status'

const SIZE = 560

export function GraphBounds({ sg, req }: { sg: Subgraph; req: { hops: number; maxNodes: number; maxEdges: number } }) {
  const b = graphBounds(sg, req)
  return (
    <dl className="kv graph-bounds" aria-label="Graph limits">
      <dt>Depth</dt>
      <dd className="num">
        {b.hops} hop{b.hops === 1 ? '' : 's'} (max 2)
      </dd>
      <dt>Nodes</dt>
      <dd className="num">
        {b.nodes} shown · limit {b.maxNodes}
      </dd>
      <dt>Edges</dt>
      <dd className="num">
        {b.edges} shown · limit {b.maxEdges}
      </dd>
      <dt>Cut by a limit</dt>
      <dd>{b.truncated ? <StatusBadge tone="warn" label="truncated: more exists beyond the limits" /> : <StatusBadge tone="ok" label="no, complete within depth" />}</dd>
    </dl>
  )
}

export function GraphView({
  sg,
  selected,
  onSelect,
}: {
  sg: Subgraph
  selected?: string | null
  onSelect: (n: GraphNode) => void
}) {
  const placed = layoutGraph(sg, SIZE)
  const pos = new Map(placed.map((p) => [p.node.id, p]))
  const edges = (sg.edges ?? []).filter((e) => pos.has(e.from) && pos.has(e.to))
  return (
    <figure className="graph">
      <svg viewBox={`0 0 ${SIZE} ${SIZE}`} className="graph-svg" role="group" aria-label={`Neighborhood: ${placed.length} nodes, ${edges.length} edges`}>
        <defs>
          <marker id="gv-arrow" viewBox="0 0 10 10" refX="16" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M0 0L10 5L0 10z" className="gv-arrowhead" />
          </marker>
        </defs>
        {edges.map((e) => {
          const a = pos.get(e.from)
          const b = pos.get(e.to)
          if (!a || !b) return null
          return (
            <line
              key={e.id}
              x1={a.x}
              y1={a.y}
              x2={b.x}
              y2={b.y}
              className={`gv-edge gv-edge-${e.origin ?? 'unknown'}${isCandidate(e) ? ' gv-candidate' : ''}`}
              markerEnd={e.directed ? 'url(#gv-arrow)' : undefined}
            >
              <title>{`${e.relation} · ${edgeStatusLabel(e)} · ${e.origin}`}</title>
            </line>
          )
        })}
        {placed.map((p) => {
          const n = p.node
          const label = nodeLabel(n)
          const center = p.hop === 0
          return (
            <g
              key={n.id}
              transform={`translate(${p.x} ${p.y})`}
              className={`gv-node gv-${n.type}${isCandidate(n) ? ' gv-candidate' : ''}${selected === n.id ? ' gv-selected' : ''}${center ? ' gv-center' : ''}`}
              tabIndex={0}
              role="button"
              aria-label={`${label}, ${n.status}${center ? ', center' : ''}`}
              aria-pressed={selected === n.id}
              onClick={() => onSelect(n)}
              onKeyDown={(ev) => {
                if (ev.key === 'Enter' || ev.key === ' ') {
                  ev.preventDefault()
                  onSelect(n)
                }
              }}
            >
              {n.type === 'image' ? <rect x={-10} y={-10} width={20} height={20} /> : <circle r={11} />}
              <text y={24} textAnchor="middle" className="gv-label">
                {label.length > 22 ? `${label.slice(0, 21)}…` : label}
              </text>
              {isCandidate(n) && (
                <text y={-16} textAnchor="middle" className="gv-label gv-tag">
                  candidate
                </text>
              )}
            </g>
          )
        })}
      </svg>
      <figcaption className="graph-legend small">
        <span>
          <svg width="28" height="8" aria-hidden="true">
            <line x1="0" y1="4" x2="28" y2="4" className="gv-edge" />
          </svg>{' '}
          confirmed / active
        </span>
        <span>
          <svg width="28" height="8" aria-hidden="true">
            <line x1="0" y1="4" x2="28" y2="4" className="gv-edge gv-candidate" />
          </svg>{' '}
          candidate (unconfirmed)
        </span>
        <span>■ image · ● entity</span>
        <span>Position shows hop distance only.</span>
      </figcaption>
    </figure>
  )
}

export function EdgeTable({ edges, nodes }: { edges: GraphEdge[]; nodes: GraphNode[] }) {
  const byId = new Map(nodes.map((n) => [n.id, n]))
  const name = (id?: string) => {
    const n = id ? byId.get(id) : undefined
    return n ? nodeLabel(n) : (id ?? '—').slice(0, 8)
  }
  return (
    <div className="table-wrap">
    <table className="table compact edge-table">
      <caption className="sr-only">Edges with evidence</caption>
      <thead>
        <tr>
          <th scope="col">From</th>
          <th scope="col">Relation</th>
          <th scope="col">To</th>
          <th scope="col">Status</th>
          <th scope="col">Origin</th>
          <th scope="col">Score</th>
          <th scope="col">Evidence</th>
        </tr>
      </thead>
      <tbody>
        {edges.map((e) => (
          <tr key={e.id} data-edge-status={isCandidate(e) ? 'candidate' : 'confirmed'}>
            <td>{name(e.from)}</td>
            <td className="mono">
              {e.relation}
              {e.directed ? ' →' : ' ↔'}
            </td>
            <td>{name(e.to)}</td>
            <td>
              <StatusBadge tone={isCandidate(e) ? 'pending' : 'ok'} label={edgeStatusLabel(e)} />
            </td>
            <td>{e.origin}</td>
            <td className="num small">
              {e.raw_score == null ? '—' : e.raw_score.toFixed(3)} <span className="muted">{e.score_kind ?? ''}</span>
              {e.rank != null && <span className="muted"> · rank {e.rank}</span>}
            </td>
            <td className="small">
              {(e.evidence ?? []).length === 0 ? (
                <span className="muted">none recorded</span>
              ) : (
                <ul className="rows">
                  {(e.evidence ?? []).map((x, i) => (
                    <li key={i}>
                      {x.relation} · {x.ref_kind} <span className="mono">{(x.ref_id ?? '').slice(0, 8)}</span>
                    </li>
                  ))}
                </ul>
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
    </div>
  )
}
