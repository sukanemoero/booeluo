import { describe, expect, it } from 'vitest'
import type { UsageTotals } from './api/types'
import { usageView, usd } from './usage'

const u = (p: Partial<UsageTotals>): UsageTotals => ({ requests: 0, succeeded: 0, failed: 0, unknown: 0, not_sent: 0, actual_usd: '0', estimated_usd: '0', unknown_cost_requests: 0, ...p })

describe('usage view', () => {
  it('never shows unknown cost as free', () => {
    const v = usageView(u({ requests: 3, actual_usd: '0', unknown_cost_requests: 3 }))
    expect(v.costLabel).toBe('$0.00 reported + 3 requests with unknown cost')
    expect(v.costLabel).not.toMatch(/free/i)
    expect(v.complete).toBe(false)
  })
  it('keeps actual and estimated separate', () => {
    const v = usageView(u({ requests: 2, actual_usd: '0.0012', estimated_usd: '0.5' }))
    expect(v.actual).toBe('$0.001200')
    expect(v.estimated).toBe('$0.50')
    expect(v.costLabel).toBe('$0.001200 reported + $0.50 estimated')
  })
  it('handles nothing sent and bad numbers', () => {
    expect(usageView(u({ requests: 2, not_sent: 2 })).costLabel).toBe('no requests sent')
    expect(usd('x')).toBe('—')
    expect(usageView(u({ requests: 1, actual_usd: '0.02' })).complete).toBe(true)
  })
})
