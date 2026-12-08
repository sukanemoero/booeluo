// Atlas projection helpers: scaling to a plot box and the honesty rules
// (an explicit insufficient-data state, a small-N caution, and coverage
// that keeps hidden and not-shown points visible). No clustering anywhere.
import type { Projection, ProjectionPoint } from '../api/types'

/** Below this many drawn points no visual structure should be read. */
export const READABLE_POINTS = 30

export interface Scaled {
  p: ProjectionPoint
  x: number
  y: number
}

export function scalePoints(points: readonly ProjectionPoint[], size: number, pad = 24): Scaled[] {
  const xs = points.map((p) => p.x ?? 0)
  const ys = points.map((p) => p.y ?? 0)
  const minX = Math.min(...xs)
  const maxX = Math.max(...xs)
  const minY = Math.min(...ys)
  const maxY = Math.max(...ys)
  const span = Math.max(maxX - minX, maxY - minY) || 1 // one scale for both axes: no stretching
  const inner = size - pad * 2
  return points.map((p) => ({
    p,
    x: pad + (((p.x ?? 0) - minX) / span) * inner,
    y: size - pad - (((p.y ?? 0) - minY) / span) * inner,
  }))
}

export type AtlasState =
  | { kind: 'insufficient'; have: number | null; need: number | null; note: string }
  | { kind: 'empty'; hidden: number }
  | { kind: 'few'; shown: number }
  | { kind: 'ready'; shown: number }

export function atlasState(pr: Projection): AtlasState {
  const shown = pr.points?.length ?? 0
  if (pr.status === 'insufficient_data') {
    return { kind: 'insufficient', have: pr.input_count ?? null, need: pr.min_points ?? null, note: pr.note ?? '' }
  }
  if (shown === 0) return { kind: 'empty', hidden: pr.hidden_points ?? 0 }
  if (shown < READABLE_POINTS) return { kind: 'few', shown }
  return { kind: 'ready', shown }
}

export function coverageText(pr: Projection): string {
  const shown = pr.points?.length ?? 0
  const hidden = pr.hidden_points ?? 0
  const parts = [`${shown} point${shown === 1 ? '' : 's'} shown`]
  if (pr.input_count != null) parts.push(`${pr.input_count} vectors in the projection input`)
  if (hidden) parts.push(`${hidden} hidden (not visible to you)`)
  return parts.join(' · ')
}

export function scopesOf(pr: Projection): string {
  const s = (pr.params as { scopes?: unknown } | undefined)?.scopes
  return Array.isArray(s) && s.length ? s.join(', ') : 'full'
}
