// @vitest-environment node
import { describe, expect, it, vi } from 'vitest'
import { followJobEvents } from './jobEvents'
import { SseParser } from './sse'

describe('SSE parser', () => {
  it('parses named events, ids, comments and retry across chunks', () => {
    const p = new SseParser()
    const out = [
      ...p.push('retry: 3000\n\nid: 1\nevent: job.accepted\ndata: {"seq":1}\n'),
      ...p.push('\n: keepalive\n\nid: 2\r\nevent: step.queued\r\ndata: {"seq":'),
      ...p.push('2}\r\n\r\n'),
    ]
    expect(p.retry).toBe(3000)
    expect(out).toEqual([
      { id: '1', event: 'job.accepted', data: '{"seq":1}' },
      { id: '2', event: 'step.queued', data: '{"seq":2}' },
    ])
  })
})

function stream(text: string): Response {
  return new Response(new Blob([text]).stream(), { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}
const JOB = '9b2e4c1a-7d3f-4e8a-b5c6-0f1e2d3c4b5a'

describe('followJobEvents', () => {
  it('resumes with Last-Event-ID, skips already applied events and stops at end', async () => {
    const calls: Array<Record<string, string>> = []
    const bodies = [
      'id: 1\nevent: job.accepted\ndata: {"job_id":"x","seq":1,"type":"job.accepted","created_at":"t","data":{}}\n\n' +
        'id: 2\nevent: step.queued\ndata: {"job_id":"x","seq":2,"type":"step.queued","created_at":"t","data":{}}\n\n',
      // the server replays 2 after a reconnect; it must not be applied twice
      'id: 2\nevent: step.queued\ndata: {"job_id":"x","seq":2,"type":"step.queued","created_at":"t","data":{}}\n\n' +
        'id: 3\nevent: job.state_changed\ndata: {"job_id":"x","seq":3,"type":"job.state_changed","created_at":"t","data":{}}\n\n' +
        'id: 3\nevent: end\ndata: {"state":"succeeded","last_seq":3}\n\n',
    ]
    const fetchImpl = vi.fn(async (_url: string | URL | Request, init?: RequestInit) => {
      calls.push({ ...(init?.headers as Record<string, string>) })
      return stream(bodies.shift() ?? '')
    }) as unknown as typeof fetch
    const seen: number[] = []
    const done = new Promise<void>((resolve) => {
      const sub = followJobEvents(JOB, {
        fetchImpl,
        onEvent: (e) => seen.push(e.seq),
        onStatus: (s) => {
          if (s === 'closed') resolve()
        },
      })
      void sub
    })
    vi.useFakeTimers({ toFake: ['setTimeout'] })
    await vi.waitFor(() => expect(calls.length).toBe(1))
    await vi.advanceTimersByTimeAsync(5000)
    vi.useRealTimers()
    await done
    expect(seen).toEqual([1, 2, 3])
    expect(calls[0]!['Last-Event-ID']).toBeUndefined()
    expect(calls[1]!['Last-Event-ID']).toBe('2')
  })

  it('continues from the reset cursor', async () => {
    const fetchImpl = vi.fn(async () =>
      stream(
        'id: 5\nevent: reset\ndata: {"reason":"cursor_ahead","latest_seq":5,"resume_from":5,"snapshot":"/v1/jobs/x"}\n\n' +
          'id: 6\nevent: x\ndata: {"seq":6}\n\nevent: end\ndata: {"state":"failed","last_seq":6}\n\n',
      ),
    ) as unknown as typeof fetch
    const resets: string[] = []
    const seen: number[] = []
    await new Promise<void>((resolve) => {
      followJobEvents(JOB, { after: 40, fetchImpl, onReset: (r) => resets.push(r.reason), onEvent: (e) => seen.push(e.seq), onStatus: (s) => s === 'closed' && resolve() })
    })
    expect(resets).toEqual(['cursor_ahead'])
    expect(seen).toEqual([6])
  })

  it('gives up on 404 without retrying', async () => {
    const fetchImpl = vi.fn(async () => new Response('{}', { status: 404 })) as unknown as typeof fetch
    const st = await new Promise<{ status?: number }>((resolve) => {
      followJobEvents(JOB, { fetchImpl, onStatus: (s, d) => s === 'closed' && resolve(d ?? {}) })
    })
    expect(st.status).toBe(404)
    expect(fetchImpl).toHaveBeenCalledTimes(1)
  })
})
