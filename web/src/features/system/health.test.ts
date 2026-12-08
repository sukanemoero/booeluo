import { describe, expect, it } from 'vitest'
import { instanceHealth } from './health'

const ok = { name: 'postgres', required: true, status: 'ok' as const, code: 'ok', duration_ms: 1 }

describe('instanceHealth', () => {
  it('keeps stale distinct from failing checks and from stopped', () => {
    expect(instanceHealth({ stale: true, status: 'ready', checks: [ok], stale_after_ms: 30000 })).toMatchObject({ kind: 'stale', label: 'stale: no heartbeat within 30 s' })
    const failing = instanceHealth({ stale: false, status: 'not_ready', checks: [ok, { ...ok, name: 'nats', status: 'failing', code: 'nats_disconnected' }], stale_after_ms: 30000 })
    expect(failing).toMatchObject({ kind: 'failing', tone: 'error', label: 'not ready: nats nats_disconnected' })
    expect(instanceHealth({ stale: true, status: 'stopped', checks: [], stale_after_ms: 1 }).kind).toBe('stopped')
    expect(instanceHealth({ stale: false, status: 'ready', checks: [ok], stale_after_ms: 1 })).toMatchObject({ kind: 'ready', tone: 'ok' })
    expect(instanceHealth({ stale: false, status: 'ready', checks: [{ ...ok, required: false, status: 'degraded' }], stale_after_ms: 1 }).tone).toBe('warn')
  })
})
