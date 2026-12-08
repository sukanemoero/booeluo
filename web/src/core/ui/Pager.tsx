import { Button } from './Button'

/** Page pagination for sources without a total count (has_more only). */
export function Pager({ page, hasMore, onPage, label = 'Pagination' }: { page: number; hasMore: boolean; onPage: (p: number) => void; label?: string }) {
  return (
    <nav className="pager" aria-label={label}>
      <Button icon="left" disabled={page <= 1} onClick={() => onPage(page - 1)}>
        Previous
      </Button>
      <span className="num" aria-current="page">
        Page {page}
      </span>
      <Button icon="right" disabled={!hasMore} onClick={() => onPage(page + 1)}>
        Next
      </Button>
    </nav>
  )
}
