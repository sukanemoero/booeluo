// Discovery starting points: the caller's own stored uploads.
import { Link } from 'react-router'
import { shortId, formatTime } from '../../core/format'
import { EmptyState, ErrorState, Spinner, StateBadge, Thumbnail } from '../../core/ui'
import { previewPath, useMyAssets } from './api'
import { ExplorePage } from './Nav'

export function ImagesPage() {
  const q = useMyAssets()
  const seen = new Set<string>()
  const items = (q.data?.receipts ?? []).filter((r) => r.asset_id && !seen.has(r.asset_id) && seen.add(r.asset_id))
  return (
    <ExplorePage title="Your images">
      {q.isPending ? (
        <Spinner />
      ) : q.isError ? (
        <ErrorState error={q.error} />
      ) : items.length === 0 ? (
        <EmptyState title="No uploads yet" icon="upload">
          Images you upload appear here as starting points for search, comparison and the graph.
        </EmptyState>
      ) : (
        <ul className="results" aria-label="Your uploaded images">
          {items.map((r) => (
            <li key={r.asset_id} className="result">
              <Link to={`/explore/assets/${r.asset_id}`} className="result-media" aria-label={`Image ${shortId(r.asset_id)}`}>
                <Thumbnail src={r.storage_state === 'stored' ? previewPath(r.asset_id) : undefined} alt={`image ${shortId(r.asset_id)}`} />
              </Link>
              <div className="result-body">
                <span className="row">
                  <StateBadge state={r.state} label={`job ${r.state}`} />
                  {r.storage_state && <StateBadge state={r.storage_state} />}
                </span>
                <span className="small muted num">
                  {r.plan_version} · {formatTime(r.created_at)}
                </span>
              </div>
            </li>
          ))}
        </ul>
      )}
    </ExplorePage>
  )
}
