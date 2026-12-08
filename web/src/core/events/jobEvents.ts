// Job event stream helper with resume (GET /v1/jobs/{id}/events).
// Contract: events have a per-job gapless `seq` (the SSE id); resume with
// Last-Event-ID; `reset` means "refetch the snapshot, then continue";
// `end` means the job is terminal and every event was sent.
import type { JobEvent, StreamEnd, StreamReset } from '../api/types'
import { SseParser } from './sse'

export interface JobEventHandlers {
  onEvent?: (ev: JobEvent) => void
  onReset?: (r: StreamReset) => void
  onEnd?: (e: StreamEnd) => void
  /** Connection state for UI: 'live', 'reconnecting', 'closed'. */
  onStatus?: (s: 'live' | 'reconnecting' | 'closed', detail?: { status?: number }) => void
}

export interface JobEventOptions extends JobEventHandlers {
  /** Resume after this seq (0 = from the start). */
  after?: number
  /** Max reconnect attempts after a failure before giving up (default 8). */
  maxRetries?: number
  fetchImpl?: typeof fetch
}

export interface JobEventSubscription {
  close(): void
  /** Last seq applied; persist it to resume after a reload. */
  readonly lastSeq: number
}

export function followJobEvents(jobId: string, opts: JobEventOptions = {}): JobEventSubscription {
  if (!/^[0-9a-fA-F-]{36}$/.test(jobId)) throw new Error('invalid job id')
  const doFetch = opts.fetchImpl ?? fetch
  const maxRetries = opts.maxRetries ?? 8
  let lastSeq = Math.max(0, opts.after ?? 0)
  let closed = false
  let ended = false
  let failures = 0
  let retryMs = 3000
  let ctrl: AbortController | null = null
  let timer: ReturnType<typeof setTimeout> | null = null

  const connect = async () => {
    if (closed) return
    ctrl = new AbortController()
    const headers: Record<string, string> = { Accept: 'text/event-stream' }
    if (lastSeq > 0) headers['Last-Event-ID'] = String(lastSeq)
    let res: Response
    try {
      res = await doFetch(`/v1/jobs/${jobId}/events`, { headers, credentials: 'same-origin', signal: ctrl.signal, cache: 'no-store' })
    } catch {
      return scheduleRetry()
    }
    if (!res.ok || !res.body) {
      // 401/404 will not heal by retrying; 503 (too_many_streams) may.
      if (res.status === 401 || res.status === 404 || res.status === 400) {
        closed = true
        opts.onStatus?.('closed', { status: res.status })
        return
      }
      return scheduleRetry(res.status)
    }
    failures = 0
    opts.onStatus?.('live')
    const parser = new SseParser()
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
    try {
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        for (const msg of parser.push(value)) {
          if (parser.retry) retryMs = Math.min(Math.max(parser.retry, 500), 30000)
          handle(msg.event, msg.data, msg.id)
          if (closed) return
        }
      }
    } catch {
      // aborted or connection dropped
    }
    if (closed) return
    if (ended) {
      closed = true
      opts.onStatus?.('closed')
      return
    }
    // The server closes streams after api.sse.max_duration: reconnect.
    scheduleRetry()
  }

  const handle = (event: string, data: string, id: string | null) => {
    let parsed: unknown
    try {
      parsed = JSON.parse(data)
    } catch {
      return
    }
    if (event === 'reset') {
      const r = parsed as StreamReset
      // The reset event's id is the cursor the stream continues from.
      const cursor = id && /^\d+$/.test(id) ? Number(id) : r.resume_from
      lastSeq = Math.max(0, cursor ?? 0)
      opts.onReset?.(r)
      return
    }
    if (event === 'end') {
      ended = true
      opts.onEnd?.(parsed as StreamEnd)
      return
    }
    const ev = parsed as JobEvent
    const seq = typeof ev.seq === 'number' ? ev.seq : id && /^\d+$/.test(id) ? Number(id) : NaN
    if (!Number.isFinite(seq) || seq <= lastSeq) return // never apply twice
    lastSeq = seq
    opts.onEvent?.(ev)
  }

  const scheduleRetry = (status?: number) => {
    if (closed) return
    failures++
    if (failures > maxRetries) {
      closed = true
      opts.onStatus?.('closed', status === undefined ? {} : { status })
      return
    }
    opts.onStatus?.('reconnecting', status === undefined ? {} : { status })
    const delay = Math.min(retryMs * 2 ** (failures - 1), 30000)
    timer = setTimeout(() => void connect(), delay)
  }

  void connect()

  return {
    close() {
      closed = true
      if (timer) clearTimeout(timer)
      ctrl?.abort()
    },
    get lastSeq() {
      return lastSeq
    },
  }
}
