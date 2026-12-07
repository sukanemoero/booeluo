import { describe, expect, it } from 'vitest'
import { BLOCKED_CLASS, failureHelp } from './failureHelp'

const blocked = (code: string) => failureHelp({ class: BLOCKED_CLASS, code })

describe('failureHelp', () => {
  it('budget failures: ask the administrator to raise the cap or resolve reservations', () => {
    expect(blocked('budget_refused')).toMatchObject({ kind: 'budget', tone: 'warn', label: 'AI budget cap reached' })
    expect(blocked('budget_refused')!.next).toMatch(/administrator.*raise the budget cap.*resolve open reservations/)
    expect(blocked('budget_unavailable')).toMatchObject({ kind: 'budget' })
    expect(blocked('budget_unavailable')!.next).toMatch(/administrator/)
    expect(blocked('budget_concurrency')).toMatchObject({ kind: 'budget' })
  })

  it('transfer not approved: approve external transfer for the asset', () => {
    expect(blocked('transfer_not_approved')).toMatchObject({ kind: 'transfer', tone: 'warn' })
    expect(blocked('transfer_not_approved')!.next).toBe('Approve external transfer for the asset, then retry.')
  })

  it('profile problems: the administrator must re-run setup', () => {
    for (const c of ['profile_not_found', 'profile_mismatch']) {
      expect(blocked(c)).toMatchObject({ kind: 'provider_config', tone: 'error' })
      expect(blocked(c)!.next).toMatch(/administrator must .*re-run setup/)
    }
    expect(blocked('profile_not_found')!.label).not.toBe(blocked('profile_mismatch')!.label)
  })

  it('each code has its own explanation', () => {
    const codes = ['budget_refused', 'budget_unavailable', 'budget_concurrency', 'transfer_not_approved', 'profile_not_found', 'profile_mismatch']
    expect(new Set(codes.map((c) => blocked(c)!.explanation)).size).toBe(codes.length)
  })

  it('ordinary processing failures get no special help', () => {
    expect(failureHelp({ class: 'transient', code: 'provider_timeout' })).toBeNull()
    expect(failureHelp({ class: 'invalid_input', code: 'invalid_image' })).toBeNull()
    // a known code under an unrelated class is not reinterpreted
    expect(failureHelp({ class: 'transient', code: 'budget_refused' })).toBeNull()
    expect(failureHelp({ class: BLOCKED_CLASS })).toBeNull()
    expect(failureHelp(null)).toBeNull()
    expect(failureHelp({ class: 'transient', code: 'toString' })).toBeNull()
  })

  it('other failures of the blocked class are still a configuration problem, not a processing failure', () => {
    expect(blocked('tls_failed')).toMatchObject({ kind: 'provider_config', label: 'provider configuration problem' })
  })

  it('accepts step errors without a class and budget_concurrency recorded as resource pressure', () => {
    expect(failureHelp({ code: 'transfer_not_approved' })?.kind).toBe('transfer')
    expect(failureHelp({ code: 'provider_timeout' })).toBeNull()
    expect(failureHelp({ class: 'resource_pressure', code: 'budget_concurrency' })?.kind).toBe('budget')
    expect(failureHelp({ class: 'resource_pressure', code: 'staging_full' })).toBeNull()
  })
})
