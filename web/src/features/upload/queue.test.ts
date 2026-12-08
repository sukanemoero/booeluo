import { describe, expect, it } from 'vitest'
import {
  counts,
  idempotencyKey,
  initialState,
  isSettled,
  nextToStart,
  reducer,
  rehydrate,
  validateLocal,
  type Action,
  type ItemMeta,
  type QueueState,
} from './queue'

const meta: ItemMeta = { plan: 'p2-semantic-v3', batch: 'b1', externalTransfer: false }
const SHA = (c: string) => c.repeat(64)

function run(s: QueueState, ...as: Action[]): QueueState {
  return as.reduce(reducer, s)
}
function add(s: QueueState, ...ids: string[]): QueueState {
  return reducer(s, { type: 'add', items: ids.map((id) => ({ id, name: `${id}.png`, relPath: null, size: 1000, type: 'image/png', addedAt: 1, ...meta })) })
}
const phase = (s: QueueState, id: string) => s.items.find((i) => i.id === id)?.phase

describe('upload queue', () => {
  it('hashes, then waits; key is plan + content', () => {
    let s = add(initialState, 'a')
    expect(phase(s, 'a')).toBe('hashing')
    s = reducer(s, { type: 'hashed', id: 'a', sha256: SHA('a') })
    expect(phase(s, 'a')).toBe('waiting')
    expect(s.items[0]!.key).toBe(idempotencyKey('p2-semantic-v3', SHA('a')))
  })

  it('preserves legacy identity but distinguishes an explicit writeback opt-out', () => {
    let s = add(initialState, 'a', 'b')
    s = run(s, { type: 'setMeta', id: 'b', meta: { writebackOptOut: true } }, { type: 'hashed', id: 'a', sha256: SHA('a') }, { type: 'hashed', id: 'b', sha256: SHA('a') })
    expect(phase(s, 'b')).toBe('waiting')
    expect(s.items[0]!.key).toBe(idempotencyKey(meta.plan, SHA('a')))
    expect(s.items[1]!.key).toBe(idempotencyKey(meta.plan, SHA('a'), true))
    expect(s.items[1]!.key).not.toBe(s.items[0]!.key)
    const key = s.items[1]!.key
    s = run(s, { type: 'start', id: 'b' }, { type: 'setMeta', id: 'b', meta: { writebackOptOut: false } })
    expect(s.items[1]!.key).toBe(key)
    expect(s.items[1]!.writebackOptOut).toBe(true)
  })

  it('starts at most `concurrency` transfers and keeps the rest waiting (FIFO)', () => {
    let s = add(initialState, 'a', 'b', 'c', 'd')
    for (const [id, c] of [['a', 'a'], ['b', 'b'], ['c', 'c'], ['d', 'd']] as const) s = reducer(s, { type: 'hashed', id, sha256: SHA(c) })
    expect(s.concurrency).toBe(2)
    expect(nextToStart(s)).toEqual(['a', 'b'])
    s = run(s, { type: 'start', id: 'a' }, { type: 'start', id: 'b' })
    expect(nextToStart(s)).toEqual([])
    // adding while transferring queues behind the others
    s = add(s, 'e')
    s = reducer(s, { type: 'hashed', id: 'e', sha256: SHA('e') })
    s = reducer(s, { type: 'accepted', id: 'a', jobId: 'j-a', assetId: 'as-a', replayed: false, jobState: 'pending' })
    expect(nextToStart(s)).toEqual(['c'])
  })

  it('pause stops new transfers but not running ones; resume restarts', () => {
    let s = add(initialState, 'a', 'b')
    s = run(s, { type: 'hashed', id: 'a', sha256: SHA('a') }, { type: 'hashed', id: 'b', sha256: SHA('b') }, { type: 'start', id: 'a' }, { type: 'pause' })
    expect(nextToStart(s)).toEqual([])
    expect(phase(s, 'a')).toBe('transferring')
    s = reducer(s, { type: 'resume' })
    expect(nextToStart(s)).toEqual(['b'])
  })

  it('byte progress is bounded and independent of server states', () => {
    let s = add(initialState, 'a')
    s = run(s, { type: 'hashed', id: 'a', sha256: SHA('a') }, { type: 'start', id: 'a' }, { type: 'progress', id: 'a', sent: 5000 })
    expect(s.items[0]!.sent).toBe(1000)
    s = reducer(s, { type: 'accepted', id: 'a', jobId: 'j', assetId: 'x', replayed: false, jobState: 'queued' })
    expect(s.items[0]!.server?.jobState).toBe('queued')
    s = reducer(s, { type: 'server', id: 'a', view: { security: 'passed', ingestion: 'stored', ai: 'pending' } })
    expect(s.items[0]!.server).toMatchObject({ security: 'passed', ingestion: 'stored', ai: 'pending', jobState: 'queued' })
    expect(isSettled(s.items[0]!)).toBe(false)
    s = reducer(s, { type: 'server', id: 'a', view: { jobState: 'succeeded' } })
    expect(isSettled(s.items[0]!)).toBe(true)
  })

  it('marks a same-content same-plan file as a duplicate in the queue', () => {
    let s = add(initialState, 'a', 'b')
    s = run(s, { type: 'hashed', id: 'a', sha256: SHA('a') }, { type: 'hashed', id: 'b', sha256: SHA('a') })
    expect(phase(s, 'b')).toBe('duplicate')
    expect(s.items[1]!.duplicateOf).toBe('a')
    // another plan is a different request
    s = add(s, 'c')
    s = reducer(s, { type: 'setMeta', id: 'c', meta: { plan: 'p1-storage-v1' } })
    s = reducer(s, { type: 'hashed', id: 'c', sha256: SHA('a') })
    expect(phase(s, 'c')).toBe('waiting')
  })

  it('a failed transfer is resolved by receipt before any re-upload', () => {
    let s = add(initialState, 'a')
    s = run(s, { type: 'hashed', id: 'a', sha256: SHA('a') }, { type: 'start', id: 'a' })
    s = reducer(s, { type: 'failed', id: 'a', error: { code: 'network_error', message: 'x', requestId: null, status: 0 } })
    expect(phase(s, 'a')).toBe('failed')
    s = reducer(s, { type: 'retry', id: 'a' })
    expect(phase(s, 'a')).toBe('checking')
    expect(nextToStart(s)).toEqual([])
    // receipt found: accepted without sending again
    const found = reducer(s, { type: 'checked', id: 'a', receipt: { jobId: 'j', assetId: 'as', state: 'running' }, hasFile: true })
    expect(phase(found, 'a')).toBe('accepted')
    expect(found.items[0]!.replayed).toBe(true)
    // no receipt: waiting again (file kept) or interrupted (file lost)
    expect(phase(reducer(s, { type: 'checked', id: 'a', receipt: null, hasFile: true }), 'a')).toBe('waiting')
    expect(phase(reducer(s, { type: 'checked', id: 'a', receipt: null, hasFile: false }), 'a')).toBe('interrupted')
  })

  it('cancel applies only before acceptance; rejected is final', () => {
    let s = add(initialState, 'a', 'b')
    s = run(s, { type: 'hashed', id: 'a', sha256: SHA('a') }, { type: 'start', id: 'a' }, { type: 'cancel', id: 'a' })
    expect(phase(s, 'a')).toBe('canceled')
    s = run(s, { type: 'hashed', id: 'b', sha256: SHA('b') }, { type: 'start', id: 'b' })
    s = reducer(s, { type: 'rejected', id: 'b', error: { code: 'content_type_mismatch', message: 'x', requestId: 'r', status: 415 } })
    expect(phase(s, 'b')).toBe('rejected')
    expect(phase(reducer(s, { type: 'retry', id: 'b' }), 'b')).toBe('rejected')
    expect(phase(reducer(s, { type: 'cancel', id: 'b' }), 'b')).toBe('rejected')
  })

  it('clear completed removes UI records of finished items only', () => {
    let s = add(initialState, 'done', 'run', 'rej', 'fail')
    s = run(
      s,
      { type: 'hashed', id: 'done', sha256: SHA('1') },
      { type: 'hashed', id: 'run', sha256: SHA('2') },
      { type: 'hashed', id: 'rej', sha256: SHA('3') },
      { type: 'hashed', id: 'fail', sha256: SHA('4') },
      { type: 'concurrency', n: 4 },
      { type: 'start', id: 'done' },
      { type: 'start', id: 'run' },
      { type: 'start', id: 'rej' },
      { type: 'start', id: 'fail' },
      { type: 'accepted', id: 'done', jobId: 'j1', assetId: 'a1', replayed: false, jobState: 'succeeded' },
      { type: 'rejected', id: 'rej', error: { code: 'x', message: 'x', requestId: null, status: 422 } },
      { type: 'failed', id: 'fail', error: { code: 'unavailable', message: 'x', requestId: null, status: 503 } },
      { type: 'clearCompleted' },
    )
    expect(s.items.map((i) => i.id)).toEqual(['run', 'fail'])
  })

  it('rehydrate never assumes a File survived a reload', () => {
    let s = add(initialState, 'w', 't', 'acc')
    s = run(
      s,
      { type: 'hashed', id: 'w', sha256: SHA('1') },
      { type: 'hashed', id: 't', sha256: SHA('2') },
      { type: 'hashed', id: 'acc', sha256: SHA('3') },
      { type: 'start', id: 't' },
      { type: 'start', id: 'acc' },
      { type: 'accepted', id: 'acc', jobId: 'j', assetId: 'a', replayed: false, jobState: 'running' },
    )
    const r = rehydrate(s.items)
    expect(r.map((i) => i.phase)).toEqual(['interrupted', 'checking', 'accepted'])
  })

  it('counts separate transfer, processing and problems', () => {
    let s = add(initialState, 'a', 'b')
    s = run(s, { type: 'hashed', id: 'a', sha256: SHA('1') }, { type: 'start', id: 'a' }, { type: 'localReject', id: 'b', code: 'x', message: 'y' })
    expect(counts(s)).toMatchObject({ transferring: 1, problems: 1, total: 2 })
  })

  it('validates type and size locally without decoding', () => {
    expect(validateLocal({ name: 'a.png', type: 'image/png', size: 10 })).toBeNull()
    expect(validateLocal({ name: 'a.jpg', type: '', size: 10 })).toBeNull()
    expect(validateLocal({ name: 'a.gif', type: 'image/gif', size: 10 })?.code).toBe('unsupported_type_local')
    expect(validateLocal({ name: 'a.png', type: 'image/png', size: 17 * 1024 * 1024 })?.code).toBe('too_large_local')
    expect(validateLocal({ name: 'a.png', type: 'image/png', size: 0 })?.code).toBe('empty_file_local')
  })

  it('limits concurrency to 1..4', () => {
    expect(reducer(initialState, { type: 'concurrency', n: 9 }).concurrency).toBe(4)
    expect(reducer(initialState, { type: 'concurrency', n: 0 }).concurrency).toBe(2)
  })

  it('holds waiting items whose plan cannot run: never started, never taking a slot', () => {
    let s = add(initialState, 'a', 'b')
    s = run(s, { type: 'hashed', id: 'a', sha256: SHA('a') }, { type: 'hashed', id: 'b', sha256: SHA('b') })
    s = reducer(s, { type: 'setMeta', id: 'b', meta: { plan: 'p1-storage-v2' } })
    s = reducer(s, { type: 'concurrency', n: 1 })
    const held = (plan: string) => plan.startsWith('p2')
    expect(nextToStart(s, held)).toEqual(['b'])
    expect(phase(s, 'a')).toBe('waiting')
    expect(nextToStart(s)).toEqual(['a'])
    // changing the held item's plan releases it (new key: plan + content)
    s = reducer(s, { type: 'setMeta', id: 'a', meta: { plan: 'p1-storage-v1' } })
    expect(nextToStart(s, held)).toEqual(['a'])
    expect(s.items[0]!.key).toBe(idempotencyKey('p1-storage-v1', SHA('a')))
  })

  it('an upload refused with plan_unavailable can be queued again under another plan only', () => {
    const refused = { code: 'plan_unavailable', message: 'AI is disabled on this server', requestId: null, status: 400 }
    let s = add(initialState, 'a', 'b')
    s = run(s, { type: 'hashed', id: 'a', sha256: SHA('a') }, { type: 'start', id: 'a' }, { type: 'rejected', id: 'a', error: refused })
    expect(phase(s, 'a')).toBe('rejected')
    expect(s.items[0]!.error?.message).toBe('AI is disabled on this server')
    expect(reducer(s, { type: 'replan', id: 'a', plan: 'p2-semantic-v3', hasFile: true })).toBe(s) // same plan
    expect(reducer(s, { type: 'replan', id: 'a', plan: 'p1-storage-v2', hasFile: false })).toBe(s) // no bytes left
    const t = reducer(s, { type: 'replan', id: 'a', plan: 'p1-storage-v2', hasFile: true })
    expect(t.items[0]).toMatchObject({ phase: 'waiting', plan: 'p1-storage-v2', error: null, key: idempotencyKey('p1-storage-v2', SHA('a')) })
    // any other rejection stays rejected
    s = run(s, { type: 'hashed', id: 'b', sha256: SHA('b') }, { type: 'start', id: 'b' }, { type: 'rejected', id: 'b', error: { ...refused, code: 'invalid_image' } })
    expect(reducer(s, { type: 'replan', id: 'b', plan: 'p1-storage-v2', hasFile: true })).toBe(s)
  })
})
