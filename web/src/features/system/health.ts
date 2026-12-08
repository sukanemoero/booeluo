// Worker/instance health wording: a stale heartbeat (process gone, hung or
// cut off from PostgreSQL) is not the same as a fresh instance whose checks
// fail, and neither is a graceful stop.
import type { Instance } from '../../core/api/types'
import type { Tone } from '../../core/ui'

export interface InstanceHealth {
  kind: 'stale' | 'failing' | 'stopped' | 'ready'
  tone: Tone
  label: string
}

export function instanceHealth(i: Pick<Instance, 'stale' | 'status' | 'checks' | 'stale_after_ms'>): InstanceHealth {
  if (i.status === 'stopped') return { kind: 'stopped', tone: 'neutral', label: 'stopped (graceful shutdown)' }
  if (i.stale) return { kind: 'stale', tone: 'warn', label: `stale: no heartbeat within ${Math.round(i.stale_after_ms / 1000)} s` }
  const failing = (i.checks ?? []).filter((c) => c.status !== 'ok')
  if (i.status === 'not_ready' || failing.some((c) => c.required && c.status === 'failing')) {
    return { kind: 'failing', tone: 'error', label: `not ready: ${failing.map((c) => `${c.name} ${c.code}`).join(', ') || 'checks failing'}` }
  }
  if (failing.length) return { kind: 'ready', tone: 'warn', label: `ready, degraded: ${failing.map((c) => c.name).join(', ')}` }
  return { kind: 'ready', tone: 'ok', label: 'ready' }
}

export function roleTone(s: string): Tone {
  return s === 'ok' ? 'ok' : s === 'degraded' ? 'warn' : 'error'
}
