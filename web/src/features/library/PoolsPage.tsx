import { useState } from 'react'
import { Link, useParams, useSearchParams } from 'react-router'
import { formatCount } from '../../core/format'
import { EmptyState, ErrorState, Pager, Spinner, TextField } from '../../core/ui'
import { usePool, usePools } from './api'
import { PostGrid } from './GalleryPage'

function pageParam(s: string | null): number {
  const n = Number(s)
  return Number.isInteger(n) && n >= 1 && n <= 1000 ? n : 1
}

export function PoolsPage() {
  const [params, setParams] = useSearchParams()
  const q = params.get('q') ?? ''
  const page = pageParam(params.get('page'))
  const [text, setText] = useState(q)
  const r = usePools(q, page)
  return (
    <section className="page" aria-labelledby="pools-h">
      <div className="page-head">
        <h1 id="pools-h">Pools</h1>
        <form
          className="toolbar"
          role="search"
          onSubmit={(e) => {
            e.preventDefault()
            setParams(text ? { q: text } : {})
          }}
        >
          <TextField label="Pool name" className="inline" value={text} onChange={(e) => setText(e.target.value)} maxLength={200} />
        </form>
      </div>
      {r.isPending ? (
        <Spinner />
      ) : r.isError ? (
        <ErrorState error={r.error} title="Pools could not be loaded" onRetry={() => void r.refetch()} />
      ) : r.data.pools.length === 0 ? (
        <EmptyState title="No pools" icon="library" />
      ) : (
        <>
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Pool</th>
                <th scope="col" className="num">
                  Posts
                </th>
                <th scope="col">Public</th>
              </tr>
            </thead>
            <tbody>
              {r.data.pools.map((p) => (
                <tr key={p.id}>
                  <th scope="row">
                    <Link to={`/pools/${p.id}`}>{p.name.replace(/_/g, ' ')}</Link>
                  </th>
                  <td className="num">{formatCount(p.post_count)}</td>
                  <td>{p.is_public === false ? 'no' : 'yes'}</td>
                </tr>
              ))}
            </tbody>
          </table>
          <Pager page={page} hasMore={r.data.pools.length >= 20} onPage={(n) => setParams({ ...(q ? { q } : {}), page: String(n) })} />
        </>
      )}
    </section>
  )
}

export function PoolPage() {
  const { id } = useParams()
  const pid = Number(id)
  const [params, setParams] = useSearchParams()
  const page = pageParam(params.get('page'))
  const r = usePool(pid, page)
  if (r.isPending) return <Spinner />
  if (r.isError) return <ErrorState error={r.error} title={`Pool ${pid} could not be loaded`} onRetry={() => void r.refetch()} />
  const pool = r.data
  return (
    <section className="page" aria-labelledby="pool-h">
      <div className="page-head">
        <h1 id="pool-h">{pool.name.replace(/_/g, ' ')}</h1>
        <span className="muted num">{formatCount(pool.post_count)} posts</span>
      </div>
      {pool.description && <p className="muted">{pool.description}</p>}
      {pool.posts.length === 0 ? (
        <EmptyState title="No posts on this page" />
      ) : (
        <PostGrid posts={pool.posts} density="m" ctx={`q=${encodeURIComponent(`pool:${pool.id}`)}`} />
      )}
      <Pager page={page} hasMore={page * 40 < pool.post_count} onPage={(n) => setParams({ page: String(n) })} />
    </section>
  )
}
