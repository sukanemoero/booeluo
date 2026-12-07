import { describe, expect, it } from 'vitest'
import type { Subgraph } from '../api/types'
import { graphBounds, hopDistances, layoutGraph, nodeLabel } from './layout'

const sg: Subgraph = {
  center: 'c',
  hops: 2,
  truncated: true,
  nodes: [
    { id: 'c', type: 'image', asset_id: 'aaaaaaaa-1', status: 'confirmed' },
    { id: 'e1', type: 'character', display_name: 'Aki', status: 'candidate' },
    { id: 'i2', type: 'image', asset_id: 'bbbbbbbb-2', status: 'confirmed' },
    { id: 'far', type: 'work', anonymous: true, status: 'confirmed' },
  ],
  edges: [
    { id: 'x', from: 'c', to: 'e1', relation: 'depicts', status: 'candidate' },
    { id: 'y', from: 'i2', to: 'c', relation: 'similar_visual', status: 'active' },
    { id: 'z', from: 'e1', to: 'far', relation: 'from_work', status: 'active' },
  ],
}

describe('graph layout', () => {
  it('computes hop distances over undirected adjacency', () => {
    const d = hopDistances(sg)
    expect(Object.fromEntries(d)).toEqual({ c: 0, e1: 1, i2: 1, far: 2 })
  })
  it('places nodes deterministically on rings by hop', () => {
    const a = layoutGraph(sg, 400)
    const b = layoutGraph(sg, 400)
    expect(a).toEqual(b)
    const center = a.find((p) => p.node.id === 'c')!
    expect([center.x, center.y]).toEqual([200, 200])
    const r = (id: string) => {
      const p = a.find((q) => q.node.id === id)!
      return Math.hypot(p.x - 200, p.y - 200)
    }
    expect(r('e1')).toBeCloseTo(r('i2'))
    expect(r('far')).toBeGreaterThan(r('e1'))
  })
  it('labels nodes and reports the bounds of the response', () => {
    expect(nodeLabel(sg.nodes![1]!)).toBe('character: Aki')
    expect(nodeLabel(sg.nodes![3]!)).toBe('work (anonymous)')
    expect(graphBounds(sg, { hops: 2, maxNodes: 50, maxEdges: 100 })).toEqual({ hops: 2, nodes: 4, edges: 3, maxNodes: 50, maxEdges: 100, truncated: true })
  })
})
