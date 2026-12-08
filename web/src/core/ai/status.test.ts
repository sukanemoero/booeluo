import { describe, expect, it } from 'vitest'
import type { AIStatus } from '../api/types'
import { AI_STATUS_UNKNOWN, blockedCodeInfo, budgetTone, effectiveDefaultPlan, isAiPlan, planBlockReason, planLabel, planOptions, resolvePlan, selectablePlans } from './status'

const DISABLED_REASON = 'AI is disabled on this server'

function status(over: Partial<AIStatus> = {}): AIStatus {
  return {
    enabled: true,
    generated_at: '2026-12-08T10:00:00Z',
    capabilities: [],
    plans: [
      { version: 'p1-storage-v1', ai: false, available: true, reason: '' },
      { version: 'p1-storage-v2', ai: false, available: true, reason: '' },
      { version: 'p2-semantic-v2', ai: true, available: true, reason: '' },
      { version: 'p2-semantic-v3', ai: true, available: true, reason: '' },
    ],
    default_plan: 'p2-semantic-v3',
    search: { text_query: false, space_id: '', query_profile_id: '', rerank_profile_id: '' },
    budget: [],
    ...over,
  }
}

const disabled = () =>
  status({
    enabled: false,
    default_plan: 'p1-storage-v2',
    plans: [
      { version: 'p1-storage-v2', ai: false, available: true, reason: '' },
      { version: 'p1-storage-v1', ai: false, available: true, reason: '' },
      { version: 'p2-semantic-v3', ai: true, available: false, reason: DISABLED_REASON },
    ],
  })

describe('plan options', () => {
  it('uses the server plans, known versions first in the UI order, unknown versions by version string', () => {
    const o = planOptions(status({ plans: [{ version: 'p9-future-v1', ai: true, available: true, reason: '' }, ...status().plans] }))
    expect(o.map((x) => x.version)).toEqual(['p2-semantic-v3', 'p2-semantic-v2', 'p1-storage-v2', 'p1-storage-v1', 'p9-future-v1'])
    expect(o[0]!.label).toBe('Store + full analysis (p2-semantic-v3)')
    expect(o[4]!.label).toBe('p9-future-v1')
    expect(planLabel('p1-storage-v2')).toContain('no AI')
  })

  it('keeps unavailable plans with the server reason', () => {
    const o = planOptions(disabled())
    expect(selectablePlans(o).map((x) => x.version)).toEqual(['p1-storage-v2', 'p1-storage-v1'])
    expect(planBlockReason(o, 'p2-semantic-v3')).toBe(DISABLED_REASON)
    expect(planBlockReason(o, 'p1-storage-v2')).toBeNull()
    expect(planBlockReason(o, 'p2-semantic-v2')).toBe('not offered by this server')
    expect(planOptions(status({ plans: [{ version: 'p2-semantic-v3', ai: true, available: false, reason: '' }] }))[0]!.reason).not.toBe('')
  })

  it('degrades safely while the status is unknown: storage only, AI plans "AI status unknown"', () => {
    for (const s of [undefined, null, status({ plans: [] })]) {
      const o = planOptions(s)
      expect(selectablePlans(o).map((x) => x.version)).toEqual(['p1-storage-v2', 'p1-storage-v1'])
      expect(o.filter((x) => x.ai).every((x) => !x.available && x.reason === AI_STATUS_UNKNOWN)).toBe(true)
      expect(effectiveDefaultPlan(o, undefined)).toBe('p1-storage-v2')
      // even a server default cannot select an AI plan while unknown
      expect(effectiveDefaultPlan(o, 'p2-semantic-v3')).toBe('p1-storage-v2')
    }
  })

  it('knows AI plans from the server flag, else from the version prefix', () => {
    expect(isAiPlan(planOptions(status()), 'p2-semantic-v3')).toBe(true)
    expect(isAiPlan(planOptions(status()), 'p1-storage-v2')).toBe(false)
    expect(isAiPlan([], 'p2-semantic-v9')).toBe(true)
    expect(isAiPlan([], 'p1-storage-v9')).toBe(false)
  })
})

describe('default plan', () => {
  it('enabled: the server default', () => {
    expect(effectiveDefaultPlan(planOptions(status()), 'p2-semantic-v3')).toBe('p2-semantic-v3')
    expect(effectiveDefaultPlan(planOptions(status()), 'p1-storage-v1')).toBe('p1-storage-v1')
  })

  it('disabled: the storage default, never an AI plan', () => {
    expect(effectiveDefaultPlan(planOptions(disabled()), 'p1-storage-v2')).toBe('p1-storage-v2')
  })

  it('falls back to p1-storage-v2, then p1-storage-v1, when the server default is unavailable or missing', () => {
    expect(effectiveDefaultPlan(planOptions(disabled()), 'p2-semantic-v3')).toBe('p1-storage-v2')
    expect(effectiveDefaultPlan(planOptions(status()), '')).toBe('p1-storage-v2')
    expect(effectiveDefaultPlan(planOptions(status()), 'nope')).toBe('p1-storage-v2')
    const onlyV1 = planOptions(status({ plans: [{ version: 'p1-storage-v2', ai: false, available: false, reason: 'metadata store is off' }, { version: 'p1-storage-v1', ai: false, available: true, reason: '' }, { version: 'p2-semantic-v3', ai: true, available: true, reason: '' }] }))
    expect(effectiveDefaultPlan(onlyV1, 'p1-storage-v2')).toBe('p1-storage-v1')
  })

  it('never falls back to an AI plan; null when nothing without AI can run', () => {
    const aiOnly = planOptions(status({ plans: [{ version: 'p1-storage-v2', ai: false, available: false, reason: 'storage is off' }, { version: 'p2-semantic-v3', ai: true, available: true, reason: '' }] }))
    expect(effectiveDefaultPlan(aiOnly, 'p1-storage-v2')).toBeNull()
    expect(effectiveDefaultPlan(aiOnly, 'p2-semantic-v3')).toBe('p2-semantic-v3') // only when the server names it
    const other = planOptions(status({ plans: [{ version: 'p0-embedding-v1', ai: false, available: true, reason: '' }] }))
    expect(effectiveDefaultPlan(other, undefined)).toBe('p0-embedding-v1')
  })
})

describe('remembered plan', () => {
  it('is kept while available', () => {
    expect(resolvePlan(planOptions(status()), 'p2-semantic-v3', 'p1-storage-v1')).toEqual({ plan: 'p1-storage-v1', replaced: null })
    expect(resolvePlan(planOptions(status()), 'p1-storage-v2', 'p2-semantic-v2')).toEqual({ plan: 'p2-semantic-v2', replaced: null })
  })

  it('no remembered plan: the effective default, nothing replaced', () => {
    expect(resolvePlan(planOptions(disabled()), 'p1-storage-v2', null)).toEqual({ plan: 'p1-storage-v2', replaced: null })
    expect(resolvePlan(planOptions(status()), 'p2-semantic-v3', undefined)).toEqual({ plan: 'p2-semantic-v3', replaced: null })
  })

  it('remembered but unavailable: switches to the effective default and reports why', () => {
    expect(resolvePlan(planOptions(disabled()), 'p1-storage-v2', 'p2-semantic-v3')).toEqual({
      plan: 'p1-storage-v2',
      replaced: { from: 'p2-semantic-v3', reason: DISABLED_REASON },
    })
    expect(resolvePlan(planOptions(disabled()), 'p1-storage-v2', 'p2-semantic-v1').replaced?.reason).toBe('not offered by this server')
  })

  it('remembered AI plan while the status is unknown: a storage plan, reason "AI status unknown"', () => {
    expect(resolvePlan(planOptions(undefined), undefined, 'p2-semantic-v3')).toEqual({
      plan: 'p1-storage-v2',
      replaced: { from: 'p2-semantic-v3', reason: AI_STATUS_UNKNOWN },
    })
    expect(resolvePlan(planOptions(undefined), undefined, 'p1-storage-v1')).toEqual({ plan: 'p1-storage-v1', replaced: null })
  })
})

describe('blocked_code wording', () => {
  it('keeps disabled, provider configuration and budget problems apart', () => {
    expect(blockedCodeInfo('')).toMatchObject({ kind: 'ready', tone: 'ok' })
    expect(blockedCodeInfo('ai_disabled')).toMatchObject({ kind: 'disabled', tone: 'neutral', label: 'AI disabled' })
    expect(blockedCodeInfo('not_configured')).toMatchObject({ kind: 'provider_config', label: 'not configured' })
    expect(blockedCodeInfo('provider_config')).toMatchObject({ kind: 'provider_config', tone: 'error' })
    expect(blockedCodeInfo('budget_exhausted')).toMatchObject({ kind: 'budget', tone: 'warn', label: 'budget cap reached' })
    expect(blockedCodeInfo('budget_unavailable')).toMatchObject({ kind: 'budget', tone: 'warn' })
    expect(blockedCodeInfo('worker_unavailable')).toMatchObject({ kind: 'worker' })
  })

  it('explains every known code and never treats an unknown code as ready', () => {
    for (const c of ['ai_disabled', 'not_configured', 'provider_config', 'budget_exhausted', 'budget_unavailable', 'worker_unavailable']) {
      expect(blockedCodeInfo(c).explanation.length).toBeGreaterThan(20)
    }
    expect(blockedCodeInfo('ai_disabled').explanation).toContain('not a fault')
    expect(blockedCodeInfo('something_new')).toMatchObject({ kind: 'unknown', tone: 'warn', label: 'blocked (something_new)' })
    expect(blockedCodeInfo(null).kind).toBe('ready')
  })

  it('budget accounts: blocked or with unknown reservations is a warning', () => {
    expect(budgetTone({ available: true, unknown_reservations: 0 })).toBe('ok')
    expect(budgetTone({ available: true, unknown_reservations: 2 })).toBe('warn')
    expect(budgetTone({ available: false, unknown_reservations: 0 })).toBe('warn')
  })
})
