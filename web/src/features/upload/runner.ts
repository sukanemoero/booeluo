// Upload runner: the queue's side effects. One instance per page load
// (module singleton), owned by the Upload feature; it keeps the File
// objects (never persisted), runs bounded concurrent transfers with XHR
// (byte progress), resolves lost responses through receipts, and follows
// accepted jobs with the shared job event helper.
import { planBlockReason, planOptions } from '../../core/ai/status'
import { api, getCsrfToken } from '../../core/api/client'
import { errorFromResponse, networkError, type ApiError } from '../../core/api/errors'
import type { JobSnapshot, UploadReceiptList, UploadResponse } from '../../core/api/types'
import { followJobEvents, type JobEventSubscription } from '../../core/events/jobEvents'
import { failureHelp } from '../../core/jobs/failureHelp'
import {
  PLAN_UNAVAILABLE,
  guessType,
  initialState,
  isServerDone,
  nextToStart,
  reducer,
  rehydrate,
  validateLocal,
  type Action,
  type ItemError,
  type ItemMeta,
  type QueueItem,
  type QueueState,
  type ServerView,
} from './queue'

const STORE_PREFIX = 'booeluo.uploads.v1.'
const MAX_FOLLOWERS = 3

type Listener = () => void

export class UploadRunner {
  private state: QueueState = initialState
  private listeners = new Set<Listener>()
  private files = new Map<string, File>()
  private xhrs = new Map<string, XMLHttpRequest>()
  private followers = new Map<string, JobEventSubscription>()
  private refreshTimers = new Map<string, ReturnType<typeof setTimeout>>()
  private hashQueue: string[] = []
  private hashing = false
  private principal: string | null = null
  private saveTimer: ReturnType<typeof setTimeout> | null = null
  private seq = 0
  /** Why a plan cannot be sent now (null: it can). Set from the AI status. */
  private planGate: (plan: string) => string | null = (plan) => planBlockReason(planOptions(null), plan)
  private planRefusedListeners = new Set<() => void>()

  getState = (): QueueState => this.state
  subscribe = (l: Listener): (() => void) => {
    this.listeners.add(l)
    return () => this.listeners.delete(l)
  }

  dispatch = (a: Action): void => {
    const next = reducer(this.state, a)
    if (next === this.state) return
    this.state = next
    this.listeners.forEach((l) => l())
    this.scheduleSave()
    queueMicrotask(() => this.pump())
  }

  /** Bind to the signed-in principal: restores that principal's records. */
  private flushOnHide = (): void => this.save()

  attach(principal: string): void {
    if (this.principal === principal) return
    this.detach()
    this.principal = principal
    // Persist the latest records even when the page goes away within the
    // save debounce (reload, tab close).
    window.addEventListener('pagehide', this.flushOnHide)
    let items: QueueItem[] = []
    try {
      const raw = localStorage.getItem(STORE_PREFIX + principal)
      if (raw) {
        const parsed = JSON.parse(raw) as { items?: QueueItem[]; concurrency?: number }
        if (Array.isArray(parsed.items)) items = rehydrate(parsed.items)
        if (typeof parsed.concurrency === 'number') this.state = { ...this.state, concurrency: parsed.concurrency }
      }
    } catch {
      items = []
    }
    this.dispatch({ type: 'restore', items })
  }

  /** Sign-out: stop transfers and streams; records stay for this principal. */
  detach(): void {
    for (const [id, x] of this.xhrs) {
      x.abort()
      this.xhrs.delete(id)
    }
    for (const f of this.followers.values()) f.close()
    this.followers.clear()
    for (const t of this.refreshTimers.values()) clearTimeout(t)
    this.refreshTimers.clear()
    this.files.clear()
    this.hashQueue = []
    this.save()
    window.removeEventListener('pagehide', this.flushOnHide)
    this.principal = null
    this.planGate = (plan) => planBlockReason(planOptions(null), plan)
    this.state = initialState
    this.listeners.forEach((l) => l())
  }

  addFiles(list: Iterable<File>, meta: ItemMeta): number {
    const add: Extract<Action, { type: 'add' }>['items'] = []
    const rejects: Array<{ id: string; code: string; message: string }> = []
    for (const f of list) {
      if (f.name.startsWith('.')) continue // folder junk (.DS_Store etc.)
      const id = `u${Date.now().toString(36)}${(++this.seq).toString(36)}`
      const rel = (f as File & { webkitRelativePath?: string }).webkitRelativePath || null
      add.push({ id, name: f.name, relPath: rel, size: f.size, type: f.type || guessType(f.name), addedAt: Date.now(), ...meta })
      const bad = validateLocal(f)
      if (bad) rejects.push({ id, ...bad })
      else {
        this.files.set(id, f)
        this.hashQueue.push(id)
      }
    }
    if (!add.length) return 0
    this.dispatch({ type: 'add', items: add })
    for (const r of rejects) this.dispatch({ type: 'localReject', ...r })
    const kept = new Set(this.state.items.map((i) => i.id))
    for (const id of [...this.files.keys()]) if (!kept.has(id)) this.files.delete(id)
    void this.runHashing()
    return add.length
  }

  hasFile(id: string): boolean {
    return this.files.has(id)
  }

  /**
   * Plan availability from GET /v1/system/ai. A waiting item whose plan is
   * unavailable is held (never sent with that plan) until the plan becomes
   * available or the user picks another one.
   */
  setPlanGate(gate: (plan: string) => string | null): void {
    this.planGate = gate
    queueMicrotask(() => this.pump())
  }

  /** Called when the server refuses an upload with plan_unavailable (the status is stale). */
  onPlanRefused(fn: () => void): () => void {
    this.planRefusedListeners.add(fn)
    return () => this.planRefusedListeners.delete(fn)
  }

  /** Queue a refused (plan_unavailable) file again under another plan. */
  replan(id: string, plan: string): void {
    if (this.planGate(plan) !== null) return
    this.dispatch({ type: 'replan', id, plan, hasFile: this.files.has(id) })
  }

  cancel(id: string): void {
    const x = this.xhrs.get(id)
    if (x) {
      this.xhrs.delete(id)
      x.abort()
    }
    this.dispatch({ type: 'cancel', id })
    this.files.delete(id)
  }

  retry(id: string): void {
    const it = this.find(id)
    if (!it) return
    if (it.phase === 'failed') {
      this.dispatch({ type: 'retry', id })
      void this.checkReceipt(id)
    } else if (it.phase === 'interrupted' && it.key) {
      this.dispatch({ type: 'check', id })
      void this.checkReceipt(id)
    }
  }

  remove(id: string): void {
    this.files.delete(id)
    this.followers.get(id)?.close()
    this.followers.delete(id)
    this.dispatch({ type: 'remove', id })
  }

  clearCompleted(): void {
    const before = new Set(this.state.items.map((i) => i.id))
    this.dispatch({ type: 'clearCompleted' })
    const after = new Set(this.state.items.map((i) => i.id))
    for (const id of before) {
      if (!after.has(id)) {
        this.files.delete(id)
        this.followers.get(id)?.close()
        this.followers.delete(id)
      }
    }
  }

  /** Server-side retry of a failed job (never a re-upload). */
  async retryJob(id: string): Promise<ApiError | null> {
    const it = this.find(id)
    if (!it?.jobId) return null
    try {
      await api.post(`/v1/jobs/${it.jobId}/retry`)
      this.dispatch({ type: 'server', id, view: { jobState: 'queued', follow: 'idle' } })
      this.followers.get(id)?.close()
      this.followers.delete(id)
      this.pumpFollowers()
      return null
    } catch (e) {
      return e as ApiError
    }
  }

  async cancelJob(id: string): Promise<ApiError | null> {
    const it = this.find(id)
    if (!it?.jobId) return null
    try {
      await api.post(`/v1/jobs/${it.jobId}/cancel`)
      void this.refresh(id)
      return null
    } catch (e) {
      return e as ApiError
    }
  }

  private find(id: string): QueueItem | undefined {
    return this.state.items.find((i) => i.id === id)
  }

  private async runHashing(): Promise<void> {
    if (this.hashing) return
    this.hashing = true
    try {
      while (this.hashQueue.length) {
        const id = this.hashQueue.shift()!
        const f = this.files.get(id)
        if (!f || this.find(id)?.phase !== 'hashing') continue
        try {
          // Hashing reads bytes; it never decodes the image.
          const buf = await f.arrayBuffer()
          const d = await crypto.subtle.digest('SHA-256', buf)
          const hex = [...new Uint8Array(d)].map((b) => b.toString(16).padStart(2, '0')).join('')
          this.dispatch({ type: 'hashed', id, sha256: hex })
          if (this.find(id)?.phase === 'duplicate') this.files.delete(id)
        } catch {
          this.dispatch({ type: 'localReject', id, code: 'unreadable_local', message: 'The file could not be read.' })
          this.files.delete(id)
        }
      }
    } finally {
      this.hashing = false
    }
  }

  private pump(): void {
    if (!this.principal) return
    for (const id of nextToStart(this.state, (plan) => this.planGate(plan) !== null)) {
      const f = this.files.get(id)
      if (!f) {
        // Lost its File (should not happen while the page lives).
        this.dispatch({ type: 'check', id })
        continue
      }
      this.dispatch({ type: 'start', id })
      this.send(id, f)
    }
    for (const it of this.state.items) {
      if (it.phase === 'checking' && !this.checking.has(it.id)) void this.checkReceipt(it.id)
    }
    this.pumpFollowers()
  }

  private checking = new Set<string>()

  private async checkReceipt(id: string): Promise<void> {
    const it = this.find(id)
    if (!it?.key || this.checking.has(id)) return
    this.checking.add(id)
    try {
      const r = await api.get<UploadReceiptList>('/v1/uploads', { query: { idempotency_key: it.key, limit: 1 } })
      const rc = r.receipts[0]
      this.dispatch({
        type: 'checked',
        id,
        receipt: rc ? { jobId: rc.job_id, assetId: rc.asset_id, state: rc.state } : null,
        hasFile: this.files.has(id),
      })
      if (rc) void this.refresh(id)
    } catch (e) {
      this.dispatch({ type: 'failed', id, error: toItemError(e as ApiError) })
    } finally {
      this.checking.delete(id)
    }
  }

  private send(id: string, f: File): void {
    const it = this.find(id)
    if (!it?.key) return
    const qs = new URLSearchParams({ plan: it.plan })
    if (it.batch) qs.set('batch', it.batch)
    if (it.externalTransfer) qs.set('external_transfer', 'approve')
    if (it.writebackOptOut) qs.set('writeback', 'false')
    const x = new XMLHttpRequest()
    this.xhrs.set(id, x)
    x.open('POST', `/v1/uploads?${qs}`)
    x.withCredentials = true
    x.setRequestHeader('Idempotency-Key', it.key)
    x.setRequestHeader('Content-Type', it.type)
    x.setRequestHeader('Accept', 'application/json')
    const csrf = getCsrfToken()
    if (csrf) x.setRequestHeader('X-CSRF-Token', csrf)
    let lastTick = 0
    x.upload.onprogress = (e) => {
      const now = performance.now()
      if (now - lastTick < 100 && e.loaded < e.total) return
      lastTick = now
      this.dispatch({ type: 'progress', id, sent: e.loaded })
    }
    x.onload = () => {
      this.xhrs.delete(id)
      let body: unknown
      try {
        body = JSON.parse(x.responseText)
      } catch {
        body = undefined
      }
      const headers = new Headers()
      const rid = x.getResponseHeader('X-Request-Id')
      if (rid) headers.set('X-Request-Id', rid)
      const ra = x.getResponseHeader('Retry-After')
      if (ra) headers.set('Retry-After', ra)
      if ((x.status === 200 || x.status === 202) && body && typeof body === 'object' && 'id' in body) {
        const r = body as UploadResponse
        this.files.delete(id)
        this.dispatch({
          type: 'accepted',
          id,
          jobId: r.id,
          assetId: r.asset.id,
          replayed: x.status === 200 || x.getResponseHeader('Idempotent-Replayed') === 'true',
          jobState: r.state,
        })
        void this.refresh(id)
        return
      }
      const err = errorFromResponse(x.status, body, headers)
      if (x.status === 401) {
        this.dispatch({ type: 'failed', id, error: toItemError(err) })
        return
      }
      if (err.retryable) this.dispatch({ type: 'failed', id, error: toItemError(err) })
      else this.dispatch({ type: 'rejected', id, error: toItemError(err) })
      if (err.code === PLAN_UNAVAILABLE) this.planRefusedListeners.forEach((l) => l())
    }
    x.onerror = () => {
      this.xhrs.delete(id)
      // The request may have reached the server: the retry checks receipts first.
      this.dispatch({ type: 'failed', id, error: toItemError(networkError()) })
    }
    x.onabort = () => {
      this.xhrs.delete(id)
    }
    x.send(f)
  }

  // ---- following accepted jobs (bounded number of event streams)

  private pumpFollowers(): void {
    for (const [id, sub] of this.followers) {
      const it = this.find(id)
      if (!it || isServerDone(it)) {
        sub.close()
        this.followers.delete(id)
      }
    }
    for (const it of this.state.items) {
      if (this.followers.size >= MAX_FOLLOWERS) break
      if (it.phase !== 'accepted' || !it.jobId || isServerDone(it) || this.followers.has(it.id)) continue
      if (it.server?.follow === 'closed') continue
      const id = it.id
      const sub = followJobEvents(it.jobId, {
        after: it.server?.lastSeq ?? 0,
        onEvent: (ev) => {
          this.dispatch({ type: 'server', id, view: { lastSeq: ev.seq } })
          this.scheduleRefresh(id)
        },
        onReset: () => this.scheduleRefresh(id),
        onEnd: () => {
          void this.refresh(id)
        },
        onStatus: (st) => {
          this.dispatch({ type: 'server', id, view: { follow: st } })
          if (st === 'closed') {
            this.followers.delete(id)
            void this.refresh(id)
          }
        },
      })
      this.followers.set(id, sub)
    }
  }

  private scheduleRefresh(id: string): void {
    if (this.refreshTimers.has(id)) return
    this.refreshTimers.set(
      id,
      setTimeout(() => {
        this.refreshTimers.delete(id)
        void this.refresh(id)
      }, 400),
    )
  }

  private async refresh(id: string): Promise<void> {
    const it = this.find(id)
    if (!it?.jobId) return
    try {
      const j = await api.get<JobSnapshot>(`/v1/jobs/${it.jobId}`)
      this.dispatch({ type: 'server', id, view: viewFromSnapshot(j) })
    } catch {
      /* the stream or the next event retries */
    }
  }

  // ---- persistence (UI records only; no File, token or image bytes)

  private scheduleSave(): void {
    if (this.saveTimer) return
    this.saveTimer = setTimeout(() => {
      this.saveTimer = null
      this.save()
    }, 300)
  }

  private save(): void {
    if (!this.principal) return
    try {
      localStorage.setItem(STORE_PREFIX + this.principal, JSON.stringify({ items: this.state.items, concurrency: this.state.concurrency }))
    } catch {
      /* quota: records are a convenience */
    }
  }
}

function toItemError(e: ApiError): ItemError {
  return { code: e.code, message: e.message, requestId: e.requestId, status: e.status }
}

export function viewFromSnapshot(j: JobSnapshot): Partial<ServerView> {
  const d = j.dimensions
  const notSent = j.steps.some((s) => s.error?.code === 'transfer_not_approved')
  // A budget or provider-configuration refusal is not an ordinary AI failure.
  const blocked = j.steps.find((s) => {
    const h = failureHelp(s.error)
    return h !== null && h.kind !== 'transfer'
  })
  return {
    jobState: j.state,
    security: d?.security?.state ?? null,
    securityCode: d?.security?.code ?? null,
    ingestion: d?.ingestion ?? null,
    attributes: d?.attributes ?? null,
    ai: d?.ai ?? null,
    aiNotSent: notSent,
    aiBlocked: blocked?.error?.code ?? null,
    storageState: j.storage?.state ?? null,
    postId: j.storage?.post_id ?? null,
    previewAvailable: !!d?.security?.preview_available && j.storage?.state === 'stored',
    lastSeq: Math.max(j.last_event_seq ?? 0, 0),
  }
}

export const uploadRunner = new UploadRunner()
