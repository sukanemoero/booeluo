// Upload queue state machine (pure; no I/O). The runner (runner.ts) performs
// the side effects and dispatches these actions.
//
// Client phases (browser side, about bytes):
//   hashing -> waiting -> transferring -> accepted
//                    \-> checking (receipt lookup by Idempotency-Key) -> accepted | waiting
//   any pre-accept phase -> canceled; transferring -> failed (retryable) | rejected (validation)
//   hashing -> duplicate (same content + plan already in the queue)
//   restored without its File -> interrupted (re-add the file)
//   rejected with plan_unavailable -> waiting (replan: same bytes, another plan)
// Server states (accepted, security, stored, AI) live in `server`, never
// folded into the byte percentage. A waiting item whose plan cannot run on
// the server (see core/ai/status.ts) is held: it is never started with it.

export type Phase =
  | 'hashing'
  | 'waiting'
  | 'checking'
  | 'transferring'
  | 'accepted'
  | 'rejected'
  | 'failed'
  | 'canceled'
  | 'duplicate'
  | 'interrupted'

export interface ItemError {
  code: string
  message: string
  requestId: string | null
  status: number
}

export interface ServerView {
  jobState: string
  security: string | null
  securityCode: string | null
  ingestion: string | null
  attributes: string | null
  ai: string | null
  aiNotSent: boolean
  /** Code of a budget / provider-configuration failure that blocked an AI step. */
  aiBlocked: string | null
  storageState: string | null
  postId: number | null
  previewAvailable: boolean
  lastSeq: number
  follow: 'idle' | 'live' | 'reconnecting' | 'closed'
}

export interface ItemMeta {
  /** Plan version as listed by GET /v1/system/ai (or a known storage plan). */
  plan: string
  batch: string
  externalTransfer: boolean
  writebackOptOut?: boolean
}

export interface QueueItem extends ItemMeta {
  id: string
  name: string
  relPath: string | null
  size: number
  type: string
  addedAt: number
  phase: Phase
  sha256: string | null
  key: string | null
  sent: number
  attempts: number
  error: ItemError | null
  jobId: string | null
  assetId: string | null
  replayed: boolean
  duplicateOf: string | null
  server: ServerView | null
}

export interface QueueState {
  items: QueueItem[]
  paused: boolean
  concurrency: number
}

export const MAX_BYTES = 16 * 1024 * 1024
export const ACCEPTED_TYPES = ['image/png', 'image/jpeg'] as const
export const DEFAULT_CONCURRENCY = 2
export const MAX_ITEMS = 500

export const initialState: QueueState = { items: [], paused: false, concurrency: DEFAULT_CONCURRENCY }

export type Action =
  | { type: 'add'; items: Array<Pick<QueueItem, 'id' | 'name' | 'relPath' | 'size' | 'type' | 'addedAt'> & ItemMeta> }
  | { type: 'hashed'; id: string; sha256: string }
  | { type: 'localReject'; id: string; code: string; message: string }
  | { type: 'setMeta'; id: string; meta: Partial<ItemMeta> }
  | { type: 'replan'; id: string; plan: string; hasFile: boolean }
  | { type: 'start'; id: string }
  | { type: 'progress'; id: string; sent: number }
  | { type: 'accepted'; id: string; jobId: string; assetId: string; replayed: boolean; jobState: string }
  | { type: 'rejected'; id: string; error: ItemError }
  | { type: 'failed'; id: string; error: ItemError }
  | { type: 'check'; id: string }
  | { type: 'checked'; id: string; receipt: { jobId: string; assetId: string; state: string } | null; hasFile: boolean }
  | { type: 'cancel'; id: string }
  | { type: 'retry'; id: string }
  | { type: 'remove'; id: string }
  | { type: 'server'; id: string; view: Partial<ServerView> }
  | { type: 'pause' }
  | { type: 'resume' }
  | { type: 'concurrency'; n: number }
  | { type: 'clearCompleted' }
  | { type: 'restore'; items: QueueItem[] }

export function idempotencyKey(plan: string, sha256: string, optOut = false): string {
  // Scoped per principal and endpoint by the server; content + plan make a
  // re-added identical file a replay instead of a second job.
  return `ui-${plan}-${sha256.slice(0, 48)}${optOut ? '-wb0' : ''}`
}

/** The server refused the upload because the plan cannot run there (400). */
export const PLAN_UNAVAILABLE = 'plan_unavailable'

const TERMINAL_JOB = new Set(['succeeded', 'failed', 'canceled', 'superseded'])

export function isServerDone(it: QueueItem): boolean {
  return it.phase === 'accepted' && !!it.server && TERMINAL_JOB.has(it.server.jobState)
}

/** Finished from the queue's point of view (nothing more will happen by itself). */
export function isSettled(it: QueueItem): boolean {
  return (
    isServerDone(it) ||
    it.phase === 'rejected' ||
    it.phase === 'canceled' ||
    it.phase === 'duplicate' ||
    it.phase === 'failed' ||
    it.phase === 'interrupted'
  )
}

/** Items whose bytes may still be sent (they hold a File in the runner). */
export function isPending(it: QueueItem): boolean {
  return it.phase === 'hashing' || it.phase === 'waiting' || it.phase === 'checking' || it.phase === 'transferring'
}

function upd(s: QueueState, id: string, f: (it: QueueItem) => QueueItem | null): QueueState {
  let changed = false
  const items: QueueItem[] = []
  for (const it of s.items) {
    if (it.id !== id) {
      items.push(it)
      continue
    }
    const n = f(it)
    if (n !== it) changed = true
    if (n) items.push(n)
  }
  return changed ? { ...s, items } : s
}

function findActiveTwin(s: QueueState, self: QueueItem, key: string): QueueItem | undefined {
  return s.items.find(
    (o) => o.id !== self.id && o.key === key && o.phase !== 'canceled' && o.phase !== 'rejected' && o.phase !== 'duplicate' && o.phase !== 'interrupted' && o.phase !== 'failed',
  )
}

export function reducer(s: QueueState, a: Action): QueueState {
  switch (a.type) {
    case 'add': {
      const room = Math.max(0, MAX_ITEMS - s.items.length)
      const fresh: QueueItem[] = a.items.slice(0, room).map((x) => ({
        ...x,
        phase: 'hashing',
        sha256: null,
        key: null,
        sent: 0,
        attempts: 0,
        error: null,
        jobId: null,
        assetId: null,
        replayed: false,
        duplicateOf: null,
        server: null,
      }))
      return fresh.length ? { ...s, items: [...s.items, ...fresh] } : s
    }
    case 'hashed':
      return upd(s, a.id, (it) => {
        if (it.phase !== 'hashing') return it
        const key = idempotencyKey(it.plan, a.sha256, it.writebackOptOut)
        const twin = findActiveTwin(s, it, key)
        if (twin) return { ...it, sha256: a.sha256, key, phase: 'duplicate', duplicateOf: twin.id }
        return { ...it, sha256: a.sha256, key, phase: 'waiting' }
      })
    case 'localReject':
      return upd(s, a.id, (it) =>
        isPending(it) ? { ...it, phase: 'rejected', error: { code: a.code, message: a.message, requestId: null, status: 0 } } : it,
      )
    case 'setMeta':
      return upd(s, a.id, (it) => {
        if ((it.phase !== 'waiting' && it.phase !== 'hashing') || it.attempts > 0) return it
        const n = { ...it, ...a.meta }
        if (n.sha256) {
          n.key = idempotencyKey(n.plan, n.sha256, n.writebackOptOut)
          const twin = findActiveTwin(s, n, n.key)
          if (twin) return { ...n, phase: 'duplicate', duplicateOf: twin.id }
        }
        return n
      })
    case 'replan':
      // Only for an upload the server refused because its plan cannot run:
      // the same bytes are queued again under another plan (a new key).
      return upd(s, a.id, (it) => {
        if (it.phase !== 'rejected' || it.error?.code !== PLAN_UNAVAILABLE || !it.sha256 || !a.hasFile || a.plan === it.plan) return it
        const key = idempotencyKey(a.plan, it.sha256, it.writebackOptOut)
        const n: QueueItem = { ...it, plan: a.plan, key, error: null, sent: 0 }
        const twin = findActiveTwin(s, n, key)
        return twin ? { ...n, phase: 'duplicate', duplicateOf: twin.id } : { ...n, phase: 'waiting' }
      })
    case 'start':
      return upd(s, a.id, (it) => (it.phase === 'waiting' ? { ...it, phase: 'transferring', sent: 0, attempts: it.attempts + 1, error: null } : it))
    case 'progress':
      return upd(s, a.id, (it) => (it.phase === 'transferring' ? { ...it, sent: Math.min(a.sent, it.size) } : it))
    case 'accepted':
      return upd(s, a.id, (it) =>
        it.phase === 'transferring' || it.phase === 'checking'
          ? {
              ...it,
              phase: 'accepted',
              sent: it.size,
              error: null,
              jobId: a.jobId,
              assetId: a.assetId,
              replayed: a.replayed,
              server: { ...emptyServer(), ...it.server, jobState: a.jobState },
            }
          : it,
      )
    case 'rejected':
      return upd(s, a.id, (it) => (it.phase === 'transferring' ? { ...it, phase: 'rejected', error: a.error } : it))
    case 'failed':
      return upd(s, a.id, (it) => (it.phase === 'transferring' || it.phase === 'checking' ? { ...it, phase: 'failed', error: a.error } : it))
    case 'check':
      return upd(s, a.id, (it) => (it.key && (it.phase === 'failed' || it.phase === 'interrupted' || it.phase === 'transferring') ? { ...it, phase: 'checking' } : it))
    case 'checked':
      return upd(s, a.id, (it) => {
        if (it.phase !== 'checking') return it
        if (a.receipt) {
          return {
            ...it,
            phase: 'accepted',
            sent: it.size,
            error: null,
            jobId: a.receipt.jobId,
            assetId: a.receipt.assetId,
            replayed: true,
            server: { ...emptyServer(), ...it.server, jobState: a.receipt.state },
          }
        }
        // Nothing was accepted under this key: safe to send again.
        return a.hasFile ? { ...it, phase: 'waiting', sent: 0 } : { ...it, phase: 'interrupted', sent: 0 }
      })
    case 'cancel':
      return upd(s, a.id, (it) => (isPending(it) ? { ...it, phase: 'canceled' } : it))
    case 'retry':
      // A failed transfer is first resolved against the receipts (lost
      // response) before any re-upload; see runner.ts.
      return upd(s, a.id, (it) => (it.phase === 'failed' && it.key ? { ...it, phase: 'checking', error: null } : it))
    case 'remove':
      return upd(s, a.id, (it) => (it.phase === 'transferring' || it.phase === 'checking' ? it : null))
    case 'server':
      return upd(s, a.id, (it) => (it.phase === 'accepted' ? { ...it, server: { ...emptyServer(), ...it.server, ...a.view } } : it))
    case 'pause':
      return s.paused ? s : { ...s, paused: true }
    case 'resume':
      return s.paused ? { ...s, paused: false } : s
    case 'concurrency':
      return { ...s, concurrency: Math.max(1, Math.min(4, Math.floor(a.n) || DEFAULT_CONCURRENCY)) }
    case 'clearCompleted': {
      // UI records only: never deletes an upload, job or image.
      const items = s.items.filter((it) => !(isServerDone(it) || it.phase === 'rejected' || it.phase === 'canceled' || it.phase === 'duplicate'))
      return items.length === s.items.length ? s : { ...s, items }
    }
    case 'restore':
      return { ...s, items: a.items.slice(0, MAX_ITEMS) }
  }
}

export function emptyServer(): ServerView {
  return {
    jobState: 'pending',
    security: null,
    securityCode: null,
    ingestion: null,
    attributes: null,
    ai: null,
    aiNotSent: false,
    aiBlocked: null,
    storageState: null,
    postId: null,
    previewAvailable: false,
    lastSeq: 0,
    follow: 'idle',
  }
}

/**
 * Waiting items to start now (FIFO), respecting pause and concurrency. Items
 * whose plan is `held` (cannot run on the server right now) are skipped: they
 * stay waiting and never take a slot.
 */
export function nextToStart(s: QueueState, held?: (plan: string) => boolean): string[] {
  if (s.paused) return []
  const busy = s.items.filter((it) => it.phase === 'transferring').length
  const free = Math.max(0, s.concurrency - busy)
  return s.items.filter((it) => it.phase === 'waiting' && !held?.(it.plan)).slice(0, free).map((it) => it.id)
}

export interface Counts {
  total: number
  hashing: number
  waiting: number
  transferring: number
  processing: number
  done: number
  problems: number
}

export function counts(s: QueueState): Counts {
  const c: Counts = { total: s.items.length, hashing: 0, waiting: 0, transferring: 0, processing: 0, done: 0, problems: 0 }
  for (const it of s.items) {
    if (it.phase === 'hashing') c.hashing++
    else if (it.phase === 'waiting' || it.phase === 'checking') c.waiting++
    else if (it.phase === 'transferring') c.transferring++
    else if (it.phase === 'accepted') {
      if (isServerDone(it)) {
        if (it.server?.jobState === 'succeeded') c.done++
        else c.problems++
      } else c.processing++
    } else if (it.phase === 'rejected' || it.phase === 'failed' || it.phase === 'interrupted') c.problems++
    else c.done++ // canceled, duplicate
  }
  return c
}

/** Restores persisted records: nothing without a File can still transfer. */
export function rehydrate(items: QueueItem[]): QueueItem[] {
  return items.map((it) => {
    if (it.phase === 'accepted') return { ...it, server: it.server ? { ...emptyServer(), ...it.server, follow: 'idle' } : emptyServer() }
    if (it.phase === 'transferring' || it.phase === 'checking') {
      // The response may have been lost: resolve by receipt before anything else.
      return it.key ? { ...it, phase: 'checking', sent: 0 } : { ...it, phase: 'interrupted', sent: 0 }
    }
    if (it.phase === 'hashing' || it.phase === 'waiting') return { ...it, phase: 'interrupted', sent: 0 }
    return it
  })
}

export function validateLocal(f: { size: number; type: string; name: string }): { code: string; message: string } | null {
  const type = f.type || guessType(f.name)
  if (!(ACCEPTED_TYPES as readonly string[]).includes(type)) {
    return { code: 'unsupported_type_local', message: 'Only PNG and JPEG files can be uploaded.' }
  }
  if (f.size === 0) return { code: 'empty_file_local', message: 'The file is empty.' }
  if (f.size > MAX_BYTES) return { code: 'too_large_local', message: 'The file is larger than 16 MiB.' }
  return null
}

export function guessType(name: string): string {
  const ext = name.toLowerCase().split('.').pop() ?? ''
  if (ext === 'png') return 'image/png'
  if (ext === 'jpg' || ext === 'jpeg' || ext === 'jfif') return 'image/jpeg'
  return ''
}

export function newBatchLabel(now = new Date()): string {
  const p = (n: number) => String(n).padStart(2, '0')
  const r = Math.random().toString(36).slice(2, 6)
  return `ui-${now.getFullYear()}${p(now.getMonth() + 1)}${p(now.getDate())}-${p(now.getHours())}${p(now.getMinutes())}-${r}`
}

export const BATCH_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/
