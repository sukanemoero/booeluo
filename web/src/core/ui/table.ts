// Pure sorting/pagination for the shared Table. Null/undefined values sort
// last in both directions so missing data never masquerades as smallest.
export type SortDir = 'asc' | 'desc'
export type SortValue = string | number | null | undefined

export function compareValues(a: SortValue, b: SortValue, dir: SortDir): number {
  const an = a === null || a === undefined || a === ''
  const bn = b === null || b === undefined || b === ''
  if (an && bn) return 0
  if (an) return 1
  if (bn) return -1
  let c: number
  if (typeof a === 'number' && typeof b === 'number') c = a - b
  else c = String(a).localeCompare(String(b), undefined, { numeric: true, sensitivity: 'base' })
  return dir === 'asc' ? c : -c
}

/** Stable sort (ties keep the input order). */
export function sortRows<T>(rows: readonly T[], value: ((r: T) => SortValue) | undefined, dir: SortDir): T[] {
  const idx = rows.map((r, i) => [r, i] as const)
  if (!value) return rows.slice()
  idx.sort((x, y) => compareValues(value(x[0]), value(y[0]), dir) || x[1] - y[1])
  return idx.map((x) => x[0])
}

export interface PageSlice<T> {
  rows: T[]
  page: number
  pages: number
  from: number
  to: number
  total: number
}

/** 1-based page; clamps out-of-range pages into [1, pages]. */
export function paginate<T>(rows: readonly T[], page: number, size: number): PageSlice<T> {
  const total = rows.length
  const pages = Math.max(1, Math.ceil(total / Math.max(1, size)))
  const p = Math.min(Math.max(1, Math.floor(page) || 1), pages)
  const start = (p - 1) * size
  const slice = rows.slice(start, start + size)
  return { rows: slice, page: p, pages, from: total ? start + 1 : 0, to: start + slice.length, total }
}

export function nextSort(cur: { id: string; dir: SortDir } | null, id: string): { id: string; dir: SortDir } {
  if (!cur || cur.id !== id) return { id, dir: 'asc' }
  return { id, dir: cur.dir === 'asc' ? 'desc' : 'asc' }
}
