import { describe, expect, it } from 'vitest'
import { compareValues, nextSort, paginate, sortRows } from './table'

describe('table logic', () => {
  it('sorts numbers and strings, nulls last in both directions, stable on ties', () => {
    const rows = [
      { n: 3, s: 'b10' },
      { n: null, s: 'a' },
      { n: 1, s: 'b2' },
      { n: 3, s: 'z' },
    ]
    expect(sortRows(rows, (r) => r.n, 'asc').map((r) => r.s)).toEqual(['b2', 'b10', 'z', 'a'])
    expect(sortRows(rows, (r) => r.n, 'desc').map((r) => r.s)).toEqual(['b10', 'z', 'b2', 'a'])
    expect(sortRows(rows, (r) => r.s, 'asc').map((r) => r.s)).toEqual(['a', 'b2', 'b10', 'z'])
    expect(compareValues(undefined, '', 'asc')).toBe(0)
  })
  it('paginates with clamping and reports the range', () => {
    const rows = Array.from({ length: 23 }, (_, i) => i)
    expect(paginate(rows, 1, 10)).toMatchObject({ page: 1, pages: 3, from: 1, to: 10, total: 23 })
    expect(paginate(rows, 9, 10)).toMatchObject({ page: 3, from: 21, to: 23, rows: [20, 21, 22] })
    expect(paginate([], 1, 10)).toMatchObject({ page: 1, pages: 1, from: 0, to: 0 })
  })
  it('toggles sort direction on the same column', () => {
    expect(nextSort(null, 'a')).toEqual({ id: 'a', dir: 'asc' })
    expect(nextSort({ id: 'a', dir: 'asc' }, 'a')).toEqual({ id: 'a', dir: 'desc' })
    expect(nextSort({ id: 'a', dir: 'desc' }, 'b')).toEqual({ id: 'b', dir: 'asc' })
  })
})
