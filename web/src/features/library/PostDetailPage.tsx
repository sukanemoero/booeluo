// Post detail: large image (true aspect, fit to viewport) and a side panel
// with tags by type, info + download, favorites, the linked Processing asset
// and edits (only where the backend reports them supported).
import { useQueryClient } from '@tanstack/react-query'
import { useEffect, useMemo, useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { safeMediaPath } from '../../core/api/client'
import type { BooruPostDetail, Region } from '../../core/api/types'
import { useCurrentSession } from '../../core/auth/session'
import { formatBytes, formatTime, RATING_LABEL } from '../../core/format'
import { qk } from '../../core/query/keys'
import { EmptyState, ErrorState, Icon, IconButton, RegionOverlay, Spinner, StateBadge, Tabs, Unsupported } from '../../core/ui'
import { altText, fetchNeighbor, useBooruCapabilities, useFavorites, usePost } from './api'
import { AssetPanel } from './AssetPanel'
import { EditPanel } from './EditPanel'

const TYPE_ORDER = ['artist', 'circle', 'copyright', 'character', 'general', 'faults']

export function PostDetailPage() {
  const { id: idStr } = useParams()
  const id = Number(idStr)
  const [params] = useSearchParams()
  const ctx = params.get('q') ?? ''
  const q = usePost(id)
  const nav = useNavigate()
  const qc = useQueryClient()
  const [overlayState, setOverlayState] = useState<{ postId: number; regions: Region[]; w: number; h: number } | null>(null)
  const overlay = overlayState && overlayState.postId === id ? overlayState : null
  const setOverlay = (o: { regions: Region[]; w: number; h: number } | null) => setOverlayState(o ? { ...o, postId: id } : null)
  const [tab, setTab] = useState('tags')
  const [navBusy, setNavBusy] = useState(false)

  const go = async (dir: 'prev' | 'next') => {
    if (navBusy) return
    setNavBusy(true)
    try {
      const n = await qc.fetchQuery({ queryKey: qk.booru.neighbor(id, dir, ctx), queryFn: () => fetchNeighbor(id, dir, ctx), staleTime: 30_000 })
      if (n) nav(`/posts/${n}${ctx ? `?q=${encodeURIComponent(ctx)}` : ''}`)
    } catch {
      /* keep the current post; the error is transient */
    } finally {
      setNavBusy(false)
    }
  }

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const t = e.target as HTMLElement | null
      if (t && (t.closest('input, textarea, select, [role=tablist], dialog') || t.isContentEditable)) return
      if (e.altKey || e.ctrlKey || e.metaKey) return
      if (e.key === 'ArrowLeft') void go('prev')
      if (e.key === 'ArrowRight') void go('next')
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  })

  if (!Number.isSafeInteger(id) || id < 1) return <EmptyState title="Not a post ID" />
  if (q.isPending) return <Spinner label="Loading post" />
  if (q.isError) return <ErrorState title={`Post ${id} could not be loaded`} error={q.error} onRetry={() => void q.refetch()} />
  const p = q.data
  const back = `/posts${ctx ? `?tags=${encodeURIComponent(ctx)}` : ''}`

  return (
    <article className="detail" aria-labelledby="post-title">
      <div className="detail-media">
        <div className="detail-nav">
          <Link to={back} className="btn btn-ghost">
            <Icon name="left" />
            <span>Posts</span>
          </Link>
          <h1 id="post-title" className="detail-title">
            Post <span className="num">{p.id}</span>
          </h1>
          <div className="detail-nav-btns">
            <IconButton icon="left" label="Previous post (←)" onClick={() => void go('prev')} disabled={navBusy} />
            <IconButton icon="right" label="Next post (→)" onClick={() => void go('next')} disabled={navBusy} />
          </div>
        </div>
        <PostImage key={p.id} post={p} overlay={overlay} />
      </div>
      <aside className="detail-panel" aria-label="Post information">
        <Tabs
          label="Post sections"
          value={tab}
          onChange={setTab}
          tabs={[
            { id: 'tags', label: 'Tags' },
            { id: 'info', label: 'Info' },
            { id: 'processing', label: 'Processing' },
            { id: 'edit', label: 'Edit' },
          ]}
        >
          {tab === 'tags' && <TagGroups post={p} />}
          {tab === 'info' && <InfoPanel post={p} />}
          {tab === 'processing' &&
            (p.processing ? (
              <AssetPanel assetId={p.processing.asset_id} overlayOn={overlay !== null} onOverlay={setOverlay} />
            ) : (
              <EmptyState title="No Processing asset" icon="processing">
                This post works without one. A Processing asset exists only for uploads that went through booeluo and that you may read.
              </EmptyState>
            ))}
          {tab === 'edit' && <EditPanel post={p} />}
        </Tabs>
      </aside>
    </article>
  )
}

function PostImage({ post, overlay }: { post: BooruPostDetail; overlay: { regions: Region[]; w: number; h: number } | null }) {
  const src = safeMediaPath(post.media.sample) ?? safeMediaPath(post.media.original)
  const [failed, setFailed] = useState(false)
  if (post.media_restricted || !src || failed) {
    return (
      <div className="detail-placeholder" role="img" aria-label={`${altText(post)} (media unavailable)`}>
        <Icon name="ban" size={28} />
        <p>{post.media_restricted ? `Media ${post.media_restricted}` : 'Media unavailable'}</p>
      </div>
    )
  }
  return (
    <figure className="detail-figure">
      <div className="detail-frame">
        <img src={src} alt={altText(post)} onError={() => setFailed(true)} />
        {overlay && <RegionOverlay regions={overlay.regions} width={overlay.w} height={overlay.h} />}
      </div>
      <figcaption className="muted small num">
        {post.width} × {post.height}
        {post.file_size ? ` · ${formatBytes(post.file_size)}` : ''}
      </figcaption>
    </figure>
  )
}

function TagGroups({ post }: { post: BooruPostDetail }) {
  const groups = useMemo(() => {
    const m = new Map<string, string[]>()
    for (const t of post.tags) {
      const ty = post.tag_types[t] ?? 'general'
      m.set(ty, [...(m.get(ty) ?? []), t])
    }
    return [...m.entries()].sort((a, b) => rank(a[0]) - rank(b[0]))
  }, [post])
  if (post.tags.length === 0) {
    return (
      <EmptyState title="No tags" icon="info">
        This post has no tags yet.
      </EmptyState>
    )
  }
  return (
    <div className="taggroups">
      {groups.map(([ty, tags]) => (
        <section key={ty} aria-labelledby={`tg-${ty}`}>
          <h2 id={`tg-${ty}`} className="h-sub">
            {ty} <span className="muted num">{tags.length}</span>
          </h2>
          <ul className="taglist">
            {tags.map((t) => (
              <li key={t}>
                <Link to={`/posts?tags=${encodeURIComponent(t)}`} className={`tagtype tagtype-${ty}`}>
                  {t}
                </Link>
                <Link to={`/posts?tags=${encodeURIComponent('-' + t)}`} className="tag-exclude" aria-label={`Search excluding ${t}`} title="Exclude">
                  −
                </Link>
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  )
}

function rank(t: string): number {
  const i = TYPE_ORDER.indexOf(t)
  return i < 0 ? TYPE_ORDER.length : i
}

function InfoPanel({ post }: { post: BooruPostDetail }) {
  const session = useCurrentSession()
  const caps = useBooruCapabilities()
  const favRead = caps.data?.operations.favorites_read
  const fav = useFavorites(post.id, favRead?.supported !== false)
  const original = safeMediaPath(post.media.original)
  const ops = caps.data?.operations ?? {}
  return (
    <div className="stack">
      <dl className="kv">
        <dt>Status</dt>
        <dd>
          <StateBadge state={post.status} />
        </dd>
        <dt>Rating</dt>
        <dd>{RATING_LABEL[post.rating] ?? post.rating}</dd>
        <dt>Source</dt>
        <dd className="break">{post.source ? <span className="mono">{post.source}</span> : <span className="muted">none</span>}</dd>
        <dt>Size</dt>
        <dd className="num">
          {post.width} × {post.height} · {formatBytes(post.file_size)} {post.file_ext && <span className="mono">.{post.file_ext}</span>}
        </dd>
        <dt>Score</dt>
        <dd className="num">{post.score ?? '—'}</dd>
        {post.md5 && (
          <>
            <dt>MD5</dt>
            <dd className="mono break">{post.md5}</dd>
          </>
        )}
        <dt>Created</dt>
        <dd className="num">{formatTime(post.created_at)}</dd>
        <dt>Instance</dt>
        <dd className="mono">{post.instance_id}</dd>
      </dl>
      {original ? (
        <a className="btn btn-primary" href={original} download={`post-${post.id}${post.file_ext ? `.${post.file_ext}` : ''}`}>
          <Icon name="download" />
          <span>Download original</span>
        </a>
      ) : (
        <Unsupported what="Original download" reason={post.media_restricted ?? 'media_unavailable'} />
      )}

      <section aria-labelledby="fav-h">
        <h2 id="fav-h" className="h-sub">
          Favorites
        </h2>
        {favRead && !favRead.supported ? (
          <Unsupported what="Favorites" reason={favRead.reason} />
        ) : fav.isPending ? (
          <Spinner />
        ) : fav.isError ? (
          <ErrorState compact error={fav.error} title="Favorites unavailable" />
        ) : fav.data.users.length === 0 ? (
          <p className="muted">No favorites.</p>
        ) : (
          <p>
            {fav.data.users.join(', ')}
            {fav.data.truncated && <span className="muted"> (first 200)</span>}
          </p>
        )}
        {ops.favorites_write && !ops.favorites_write.supported && <Unsupported what="Adding favorites" reason={ops.favorites_write.reason} />}
      </section>

      <section aria-labelledby="pool-h">
        <h2 id="pool-h" className="h-sub">
          Pools
        </h2>
        <p className="muted small">The adapter cannot list the pools of one post. Browse pools to find posts by pool.</p>
        <Link to="/pools">Browse pools</Link>
      </section>

      <section aria-labelledby="hist-h">
        <h2 id="hist-h" className="h-sub">
          History
        </h2>
        {ops.history && !ops.history.supported ? <Unsupported what="Post history" reason={ops.history.reason} /> : <p className="muted">—</p>}
      </section>
      {session.role === 'admin' && caps.data && (
        <p className="muted small">
          Adapter {caps.data.adapter} @ <span className="mono">{caps.data.upstream_revision}</span>, edits {caps.data.edit_mode}
        </p>
      )}
    </div>
  )
}
