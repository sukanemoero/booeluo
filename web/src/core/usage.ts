// Usage display rules: actual, estimated and unknown cost are separate
// figures and never summed; unknown cost is never shown as free (a zero
// actual figure with unknown requests is "unknown", not "$0").
import type { UsageTotals } from './api/types'

export function usd(s: string | undefined | null): string {
  if (s == null || s === '') return '—'
  const n = Number(s)
  if (!Number.isFinite(n)) return '—'
  return `$${n.toFixed(n !== 0 && Math.abs(n) < 0.01 ? 6 : 2)}`
}

export interface UsageView {
  actual: string
  estimated: string
  unknownRequests: number
  /** Short label for the cost of this row; never "free" when anything is unknown. */
  costLabel: string
  complete: boolean
}

export function usageView(u: UsageTotals): UsageView {
  const unknown = u.unknown_cost_requests ?? 0
  const actual = usd(u.actual_usd)
  const estimated = usd(u.estimated_usd)
  const sent = u.requests - (u.not_sent ?? 0)
  let costLabel: string
  if (sent <= 0) costLabel = 'no requests sent'
  else if (unknown > 0) costLabel = `${actual} reported + ${unknown} request${unknown === 1 ? '' : 's'} with unknown cost`
  else if (Number(u.estimated_usd) > 0) costLabel = `${actual} reported + ${estimated} estimated`
  else costLabel = `${actual} reported`
  return { actual, estimated, unknownRequests: unknown, costLabel, complete: unknown === 0 && !(Number(u.estimated_usd) > 0) }
}
