// Sortable, paginated table. Sorting and paging are client-side over the
// rows given (for cursor-paginated APIs pass one server page and say so in
// `sortNote`). Headers are buttons with aria-sort; never colour-only.
import { useState, type ReactNode } from 'react'
import { Button } from './Button'
import { Icon } from './Icon'
import { nextSort, paginate, sortRows, type SortDir, type SortValue } from './table'

export interface Column<T> {
  id: string
  header: ReactNode
  cell: (row: T) => ReactNode
  sortValue?: (row: T) => SortValue
  numeric?: boolean
  /** Rendered as <th scope="row">. */
  rowHeader?: boolean
}

export function Table<T>({
  rows,
  columns,
  rowKey,
  caption,
  captionVisible,
  initialSort,
  pageSize,
  empty = 'Nothing to show.',
  sortNote,
  compact,
  rowClassName,
}: {
  rows: readonly T[]
  columns: Column<T>[]
  rowKey: (row: T) => string
  caption: string
  captionVisible?: boolean
  initialSort?: { id: string; dir: SortDir }
  pageSize?: number
  empty?: ReactNode
  sortNote?: string
  compact?: boolean
  rowClassName?: (row: T) => string | undefined
}) {
  const [sort, setSort] = useState<{ id: string; dir: SortDir } | null>(initialSort ?? null)
  const [page, setPage] = useState(1)
  const col = sort ? columns.find((c) => c.id === sort.id) : undefined
  const sorted = sortRows(rows, col?.sortValue, sort?.dir ?? 'asc')
  const slice = paginate(sorted, page, pageSize ?? Math.max(1, sorted.length))
  return (
    <div className="table-wrap">
      <table className={compact ? 'table compact' : 'table'}>
        <caption className={captionVisible ? 'table-caption' : 'sr-only'}>
          {caption}
          {sortNote ? ` (${sortNote})` : ''}
        </caption>
        <thead>
          <tr>
            {columns.map((c) => {
              const active = sort?.id === c.id
              const ariaSort = active ? (sort.dir === 'asc' ? 'ascending' : 'descending') : c.sortValue ? 'none' : undefined
              return (
                <th key={c.id} scope="col" aria-sort={ariaSort} className={c.numeric ? 'num' : undefined}>
                  {c.sortValue ? (
                    <button
                      type="button"
                      className="th-sort"
                      onClick={() => {
                        setSort(nextSort(sort, c.id))
                        setPage(1)
                      }}
                    >
                      {c.header}
                      <span className="th-dir" aria-hidden="true">
                        {active ? (sort.dir === 'asc' ? '▲' : '▼') : '↕'}
                      </span>
                    </button>
                  ) : (
                    c.header
                  )}
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody>
          {slice.rows.length === 0 ? (
            <tr>
              <td colSpan={columns.length} className="muted table-empty">
                {empty}
              </td>
            </tr>
          ) : (
            slice.rows.map((r) => (
              <tr key={rowKey(r)} className={rowClassName?.(r)}>
                {columns.map((c) =>
                  c.rowHeader ? (
                    <th key={c.id} scope="row" className={c.numeric ? 'num' : undefined}>
                      {c.cell(r)}
                    </th>
                  ) : (
                    <td key={c.id} className={c.numeric ? 'num' : undefined}>
                      {c.cell(r)}
                    </td>
                  ),
                )}
              </tr>
            ))
          )}
        </tbody>
      </table>
      {pageSize !== undefined && slice.pages > 1 && (
        <nav className="pager" aria-label={`${caption} pages`}>
          <Button icon="left" disabled={slice.page <= 1} onClick={() => setPage(slice.page - 1)}>
            Previous
          </Button>
          <span className="num">
            {slice.from}–{slice.to} of {slice.total}
          </span>
          <Button icon="right" disabled={slice.page >= slice.pages} onClick={() => setPage(slice.page + 1)}>
            Next
          </Button>
        </nav>
      )}
    </div>
  )
}

/** Cursor pagination for APIs that give only a next cursor. */
export function CursorPager({
  index,
  hasNext,
  onPrev,
  onNext,
  label,
}: {
  index: number
  hasNext: boolean
  onPrev: () => void
  onNext: () => void
  label: string
}) {
  return (
    <nav className="pager" aria-label={label}>
      <Button icon="left" disabled={index <= 0} onClick={onPrev}>
        Previous
      </Button>
      <span className="num" aria-current="page">
        Page {index + 1}
      </span>
      <Button icon="right" disabled={!hasNext} onClick={onNext}>
        Next
      </Button>
    </nav>
  )
}

export function SortHint() {
  return (
    <span className="muted small">
      <Icon name="info" size={12} /> Column sorting applies to the rows on this page.
    </span>
  )
}
