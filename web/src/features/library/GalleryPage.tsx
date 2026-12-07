// Posts gallery: square thumbnails, density S/M/L, arrow-key navigation,
// native tag search (URL is the state), sort and page pagination.
import { useRef, useState, type KeyboardEvent } from 'react'
import { Link, useSearchParams } from 'react-router'
import { useCurrentSession } from '../../core/auth/session'
import { validateQuery } from '../../core/tags/tagQuery'
import { EmptyState, ErrorState, Pager, Select, Spinner, StatusBadge, Thumbnail } from '../../core/ui'
import { altText, isSort, MAX_PAGE, SORTS, usePosts } from './api'

type Density = 's' | 'm' | 'l'
const DENSITY_KEY = 'booeluo.density'

export function GalleryPage() {
  const session = useCurrentSession()
  const [params, setParams] = useSearchParams()
  const tags = params.get('tags') ?? ''
  const sortRaw = params.get('sort')
  const sort = isSort(sortRaw) ? sortRaw : ''
  const page = clampPage(params.get('page'))
  const [density, setDensity] = useState<Density>(() => {
    const d = localStorage.getItem(DENSITY_KEY)
    return d === 's' || d === 'l' ? d : 'm'
  })
  const issues = validateQuery(tags, { sort, admin: session.role === 'admin' })
  const q = usePosts({ tags, sort, page })

  const set = (k: string, v: string | null) => {
    const n = new URLSearchParams(params)
    if (v) n.set(k, v)
    else n.delete(k)
    if (k !== 'page') n.delete('page')
    setParams(n)
  }
  const ctx = new URLSearchParams()
  if (tags) ctx.set('q', tags)
  const ctxStr = ctx.toString()

  return (
    <section className="page" aria-labelledby="gallery-title">
      <div className="page-head">
        <h1 id="gallery-title">Posts</h1>
        <div className="toolbar">
          <Select
            label="Sort"
            className="inline"
            value={sort}
            onChange={(e) => set('sort', e.target.value || null)}
            options={SORTS.map((s) => ({ value: s.value, label: s.label }))}
          />
          <div className="seg" role="group" aria-label="Thumbnail size">
            {(['s', 'm', 'l'] as const).map((d) => (
              <button
                key={d}
                type="button"
                className="seg-btn"
                aria-pressed={density === d}
                onClick={() => {
                  setDensity(d)
                  localStorage.setItem(DENSITY_KEY, d)
                }}
              >
                {d.toUpperCase()}
              </button>
            ))}
          </div>
        </div>
      </div>
      {tags && (
        <p className="muted small">
          Native tag search: <span className="mono">{tags}</span>
          {q.data && q.data.query !== tags && (
            <>
              {' '}
              · sent as <span className="mono">{q.data.query}</span>
            </>
          )}
        </p>
      )}
      {issues.length > 0 && (
        <div className="notice" role="alert">
          {issues.map((i) => (
            <StatusBadge key={i.code} tone="warn" label={i.message} />
          ))}
        </div>
      )}
      {q.isPending ? (
        <Spinner label="Loading posts" />
      ) : q.isError ? (
        <ErrorState title="Posts could not be loaded" error={q.error} onRetry={() => void q.refetch()} />
      ) : q.data.posts.length === 0 ? (
        <EmptyState title={page > 1 ? 'No more posts' : 'No posts match'}>
          {tags ? 'Try removing a tag or an exclusion.' : 'Upload images to start the collection.'}
        </EmptyState>
      ) : (
        <>
          <PostGrid posts={q.data.posts} density={density} ctx={ctxStr} busy={q.isFetching} />
          <Pager page={page} hasMore={q.data.has_more && page < MAX_PAGE} onPage={(p) => set('page', p > 1 ? String(p) : null)} />
        </>
      )}
    </section>
  )
}

function clampPage(s: string | null): number {
  const n = Number(s)
  return Number.isInteger(n) && n >= 1 ? Math.min(n, MAX_PAGE) : 1
}

export function PostGrid({
  posts,
  density,
  ctx,
  busy,
}: {
  posts: Array<{ id: number; tags: string[]; media: { preview?: string }; media_restricted?: string; processing?: unknown; status: string }>
  density: Density
  ctx: string
  busy?: boolean
}) {
  const [focusRaw, setFocus] = useState(0)
  const focus = Math.min(focusRaw, Math.max(0, posts.length - 1))
  const listRef = useRef<HTMLUListElement>(null)
  const refs = useRef<Array<HTMLAnchorElement | null>>([])

  const columns = () => {
    const el = listRef.current
    if (!el) return 1
    return Math.max(1, getComputedStyle(el).gridTemplateColumns.split(' ').filter(Boolean).length)
  }

  const onKey = (e: KeyboardEvent) => {
    const cols = columns()
    let n: number
    switch (e.key) {
      case 'ArrowRight':
        n = focus + 1
        break
      case 'ArrowLeft':
        n = focus - 1
        break
      case 'ArrowDown':
        n = focus + cols
        break
      case 'ArrowUp':
        n = focus - cols
        break
      case 'Home':
        n = 0
        break
      case 'End':
        n = posts.length - 1
        break
      default:
        return
    }
    e.preventDefault()
    n = Math.max(0, Math.min(posts.length - 1, n))
    setFocus(n)
    refs.current[n]?.focus()
  }

  return (
    <ul ref={listRef} className={`grid grid-${density}${busy ? ' is-busy' : ''}`} aria-label="Posts (use arrow keys to move)" onKeyDown={onKey}>
      {posts.map((p, i) => (
        <li key={p.id} className="grid-cell">
          <Link
            ref={(el) => {
              refs.current[i] = el
            }}
            to={`/posts/${p.id}${ctx ? `?${ctx}` : ''}`}
            className="grid-link"
            tabIndex={i === focus ? 0 : -1}
            onFocus={() => setFocus(i)}
            aria-label={altText(p)}
          >
            <Thumbnail src={p.media.preview} alt="" restricted={p.media_restricted} />
            {(p.status !== 'active' || p.processing !== undefined) && (
              <span className="grid-flags">
                {p.status !== 'active' && <span className="flag">{p.status}</span>}
                {p.processing !== undefined && <span className="flag flag-processing" title="Linked to a Processing asset">P</span>}
              </span>
            )}
          </Link>
        </li>
      ))}
    </ul>
  )
}
