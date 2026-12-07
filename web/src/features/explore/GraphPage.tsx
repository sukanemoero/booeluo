// Bounded graph neighborhood and entity detail. Depth, node and edge limits
// are controls and are always shown with what the response says (shown,
// limit, truncated). The drawer is the node's detail: identity, status
// (candidate vs confirmed, merged), and the evidence on each of its edges.
import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import type { GraphNode } from '../../core/api/types'
import { isAdmin, useCurrentSession } from '../../core/auth/session'
import { shortId } from '../../core/format'
import { nodeLabel } from '../../core/graph/layout'
import { Button, Drawer, EdgeTable, ErrorState, GraphBounds, GraphView, Select, Spinner, StatusBadge, Thumbnail } from '../../core/ui'
import { previewPath, useNeighborhood } from './api'
import { ExplorePage } from './Nav'

function clampInt(v: string | null, def: number, min: number, max: number): number {
  const n = Number(v)
  return Number.isInteger(n) && n >= min && n <= max ? n : def
}

export function GraphPage() {
  const { id = '' } = useParams()
  const [sp, setSp] = useSearchParams()
  const nav = useNavigate()
  const s = useCurrentSession()
  const req = {
    hops: clampInt(sp.get('hops'), 1, 1, 2),
    maxNodes: clampInt(sp.get('max_nodes'), 50, 1, 200),
    maxEdges: clampInt(sp.get('max_edges'), 100, 1, 500),
    relations: sp.get('relations') ?? '',
  }
  const q = useNeighborhood(id, req)
  const [sel, setSel] = useState<GraphNode | null>(null)
  const set = (k: string, v: string) => {
    const n = new URLSearchParams(sp)
    n.set(k, v)
    setSp(n, { replace: true })
  }
  const center = q.data?.nodes?.find((n) => n.id === q.data?.center)
  const selEdges = sel ? (q.data?.edges ?? []).filter((e) => e.from === sel.id || e.to === sel.id) : []
  return (
    <ExplorePage title={center ? `Graph: ${nodeLabel(center)}` : 'Graph'}>
      <div className="toolbar">
        <Select label="Depth (hops)" value={String(req.hops)} onChange={(e) => set('hops', e.target.value)} options={[{ value: '1', label: '1 hop' }, { value: '2', label: '2 hops' }]} />
        <Select label="Node limit" value={String(req.maxNodes)} onChange={(e) => set('max_nodes', e.target.value)} options={[10, 25, 50, 100, 200].map((n) => ({ value: String(n), label: String(n) }))} />
        <Select label="Edge limit" value={String(req.maxEdges)} onChange={(e) => set('max_edges', e.target.value)} options={[10, 50, 100, 250, 500].map((n) => ({ value: String(n), label: String(n) }))} />
        <Select
          label="Relations"
          value={req.relations}
          onChange={(e) => set('relations', e.target.value)}
          options={[
            { value: '', label: 'All' },
            { value: 'similar_visual', label: 'Visual similarity' },
            { value: 'depicts', label: 'Depicts (entities)' },
          ]}
        />
      </div>
      {q.isPending ? (
        <Spinner label="Loading neighborhood" />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <div className="stack">
          <div className="cols-2">
            <GraphView sg={q.data} selected={sel?.id ?? null} onSelect={setSel} />
            <div className="panel">
              <h2>Limits</h2>
              <GraphBounds sg={q.data} req={req} />
              <p className="small muted">Only live edges between nodes you can see. Similarity edges are directed top-K membership and not symmetric.</p>
            </div>
          </div>
          <div className="panel">
            <h2>Edges and evidence</h2>
            <EdgeTable edges={q.data.edges ?? []} nodes={q.data.nodes ?? []} />
          </div>
        </div>
      )}
      <Drawer open={!!sel} onClose={() => setSel(null)} title={sel ? nodeLabel(sel) : 'Node'}>
        {sel && (
          <>
            {sel.type === 'image' && sel.asset_id && (
              <div className="pick">
                <Thumbnail src={previewPath(sel.asset_id)} alt={`image ${shortId(sel.asset_id)}`} />
              </div>
            )}
            <dl className="kv">
              <dt>Type</dt>
              <dd>{sel.type}</dd>
              <dt>Status</dt>
              <dd>
                <StatusBadge tone={sel.status === 'candidate' ? 'pending' : sel.status === 'confirmed' ? 'ok' : 'neutral'} label={sel.status === 'candidate' ? 'candidate (unconfirmed)' : (sel.status ?? 'unknown')} />
              </dd>
              {sel.display_name && (
                <>
                  <dt>Name</dt>
                  <dd>{sel.display_name}</dd>
                </>
              )}
              {sel.anonymous && (
                <>
                  <dt>Identity</dt>
                  <dd>anonymous (no name observed)</dd>
                </>
              )}
              {sel.merged_into && (
                <>
                  <dt>Merged into</dt>
                  <dd>
                    <Link to={`/explore/nodes/${sel.merged_into}`} className="mono">
                      {shortId(sel.merged_into)}
                    </Link>
                  </dd>
                </>
              )}
              <dt>Node</dt>
              <dd className="mono break">{sel.id}</dd>
            </dl>
            <div className="row-actions">
              {sel.id !== q.data?.center && (
                <Button
                  onClick={() => {
                    setSel(null)
                    nav(`/explore/nodes/${sel.id}?${sp.toString()}`)
                  }}
                >
                  Center here
                </Button>
              )}
              {sel.type === 'image' && sel.asset_id && <Link to={`/explore/assets/${sel.asset_id}`}>Open image</Link>}
              {sel.type !== 'image' && isAdmin(s) && <Link to={`/processing/review`}>Merge or split in Review</Link>}
            </div>
            <h3 className="h-sub">Source evidence on its edges ({selEdges.length})</h3>
            {selEdges.length === 0 ? <p className="muted">No edges within the current limits.</p> : <EdgeTable edges={selEdges} nodes={q.data?.nodes ?? []} />}
          </>
        )}
      </Drawer>
    </ExplorePage>
  )
}
