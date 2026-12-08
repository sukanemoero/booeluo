// Deterministic radial layout for a bounded neighborhood: the center in the
// middle, hop-1 nodes on the inner ring, hop-2 nodes on the outer ring,
// ordered by type then id so a reload draws the same picture. No physics,
// no clustering: positions carry no meaning beyond hop distance.
import type { GraphEdge, GraphNode, Subgraph } from '../api/types'

export interface PlacedNode {
  node: GraphNode
  x: number
  y: number
  hop: number
}

export function hopDistances(sg: Subgraph): Map<string, number> {
  const dist = new Map<string, number>()
  const center = sg.center
  if (!center) return dist
  dist.set(center, 0)
  const adj = new Map<string, string[]>()
  for (const e of sg.edges ?? []) {
    if (!e.from || !e.to) continue
    adj.set(e.from, [...(adj.get(e.from) ?? []), e.to])
    adj.set(e.to, [...(adj.get(e.to) ?? []), e.from])
  }
  // Merged nodes expanded with the center count as hop 0.
  for (const n of sg.nodes ?? []) if (n.id && n.merged_into === center) dist.set(n.id, 0)
  let frontier = [...dist.keys()]
  while (frontier.length) {
    const next: string[] = []
    for (const id of frontier) {
      for (const nb of adj.get(id) ?? []) {
        if (!dist.has(nb)) {
          dist.set(nb, (dist.get(id) ?? 0) + 1)
          next.push(nb)
        }
      }
    }
    frontier = next
  }
  return dist
}

export function layoutGraph(sg: Subgraph, size = 560): PlacedNode[] {
  const c = size / 2
  const dist = hopDistances(sg)
  const nodes = (sg.nodes ?? []).filter((n) => n.id)
  const rings = new Map<number, GraphNode[]>()
  for (const n of nodes) {
    const h = dist.get(n.id as string) ?? 3 // unreachable within the drawn edges
    rings.set(h, [...(rings.get(h) ?? []), n])
  }
  const out: PlacedNode[] = []
  const maxHop = Math.max(1, ...rings.keys())
  for (const [hop, list] of rings) {
    list.sort((a, b) => (a.type ?? '').localeCompare(b.type ?? '') || (a.id ?? '').localeCompare(b.id ?? ''))
    if (hop === 0) {
      list.forEach((n, i) => out.push({ node: n, x: c + i * 24, y: c, hop }))
      continue
    }
    const r = (c - 48) * (hop / maxHop)
    list.forEach((n, i) => {
      const a = -Math.PI / 2 + (2 * Math.PI * i) / list.length + (hop % 2 ? 0 : Math.PI / list.length)
      out.push({ node: n, x: c + r * Math.cos(a), y: c + r * Math.sin(a), hop })
    })
  }
  return out
}

export function isCandidate(x: { status?: string | undefined }): boolean {
  return x.status === 'candidate'
}

export function nodeLabel(n: GraphNode): string {
  if (n.type === 'image') return `image ${(n.asset_id ?? n.id ?? '').slice(0, 8)}`
  if (n.anonymous) return `${n.type} (anonymous)`
  return n.display_name ? `${n.type}: ${n.display_name}` : `${n.type} ${(n.id ?? '').slice(0, 8)}`
}

export function edgeStatusLabel(e: GraphEdge): string {
  return isCandidate(e) ? 'candidate' : e.status === 'active' ? 'confirmed (active)' : (e.status ?? 'unknown')
}

/** What the response says about its own bounds. */
export function graphBounds(sg: Subgraph, req: { hops: number; maxNodes: number; maxEdges: number }) {
  return {
    hops: sg.hops ?? req.hops,
    nodes: sg.nodes?.length ?? 0,
    edges: sg.edges?.length ?? 0,
    maxNodes: req.maxNodes,
    maxEdges: req.maxEdges,
    truncated: !!sg.truncated,
  }
}
