// One image in Explore: semantic snapshot (caption, tags, entities) with
// their source evidence, observations, regions, comparisons, and entry
// points to the bounded graph and to image-origin search.
import { useMutation } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router'
import { api, safeMediaPath } from '../../core/api/client'
import { toApiError } from '../../core/api/errors'
import type { JobSummary } from '../../core/api/types'
import { isAdmin, useCurrentSession } from '../../core/auth/session'
import { formatTime, shortId } from '../../core/format'
import { Button, EmptyState, ErrorState, RegionOverlay, Spinner, StateBadge, StatusBadge, Table, Thumbnail, toast, type Column } from '../../core/ui'
import { useAsset, useComparisons, useObservations, useRegions, useSnapshot } from './api'
import { ComparisonRuns } from './Comparisons'
import { ExplorePage } from './Nav'

type Ev = { source_kind?: string; source_ref?: string; observation_id?: string; score_kind?: string; passes?: boolean }
type SnapTag = { tag: string; namespace?: string; state?: string; evidence?: Ev[] }
type SnapEntity = { entity_type?: string; name?: string; namespace?: string; state?: string; evidence?: Ev[]; anonymous_key?: string }
type SnapContent = { caption?: { text?: string; source_kind?: string; source_ref?: string }; tags?: SnapTag[]; tag_candidates?: SnapTag[]; entities?: SnapEntity[] }

function Evidence({ ev }: { ev?: Ev[] | undefined }) {
  if (!ev?.length) return <span className="muted">no evidence recorded</span>
  return (
    <span className="small">
      {ev.map((e, i) => (
        <span key={i} className="tagpill" title={e.observation_id}>
          {e.source_kind}:{e.source_ref}
        </span>
      ))}
    </span>
  )
}

function newKey(): string {
  const r = crypto.getRandomValues(new Uint8Array(12))
  return `ui-analysis-${Array.from(r, (b) => b.toString(16).padStart(2, '0')).join('')}`
}

export function AssetPage() {
  const { id = '' } = useParams()
  const s = useCurrentSession()
  const nav = useNavigate()
  const a = useAsset(id)
  const ok = a.isSuccess
  const snap = useSnapshot(id, ok)
  const obs = useObservations(id, ok)
  const regions = useRegions(id, ok && s.features.regions)
  const cmp = useComparisons(id, ok && s.features.regions)
  const refresh = useMutation({
    mutationFn: () => api.raw<JobSummary>('POST', `/v1/assets/${id}/analysis/refresh`, { headers: { 'Idempotency-Key': newKey() } }),
    onSuccess: (r) => {
      toast(r.status === 200 ? 'A refresh is already in progress for this revision.' : 'Analysis refresh accepted.')
      nav(`/processing/jobs/${r.data.id}`)
    },
  })
  if (a.isPending) return <ExplorePage title="Image"><Spinner /></ExplorePage>
  if (a.isError) return <ExplorePage title="Image"><ErrorState error={a.error} /></ExplorePage>
  const d = a.data
  const content = (snap.data?.content ?? {}) as SnapContent
  const set0 = regions.data?.region_sets[0]
  const obsCols: Column<NonNullable<NonNullable<typeof obs.data>['observations']>[number]>[] = [
    { id: 'kind', header: 'Kind', rowHeader: true, cell: (o) => <span className="mono">{o.kind}</span>, sortValue: (o) => o.kind },
    { id: 'src', header: 'Source', cell: (o) => `${o.source_kind}:${o.source_ref}`, sortValue: (o) => o.source_kind },
    { id: 'score', header: 'Score', numeric: true, cell: (o) => (o.raw_score == null ? '—' : `${o.raw_score} ${o.score_kind}`), sortValue: (o) => o.raw_score ?? null },
    { id: 'life', header: 'Lifecycle', cell: (o) => o.lifecycle },
    { id: 'at', header: 'Recorded', cell: (o) => <span className="num">{formatTime(o.created_at)}</span>, sortValue: (o) => o.created_at },
  ]
  return (
    <ExplorePage
      title={`Image ${shortId(d.id)}`}
      actions={
        <div className="row-actions">
          <Button icon="search" onClick={() => nav(`/explore?mode=image&origin=${d.id}`)}>
            Find similar
          </Button>
          {d.graph_node_id ? (
            <Button icon="explore" onClick={() => nav(`/explore/nodes/${d.graph_node_id}`)}>
              Graph neighborhood
            </Button>
          ) : (
            <StatusBadge tone="neutral" label="not in the graph yet" />
          )}
        </div>
      }
    >
      <div className="cols-2">
        <div className="stack">
          <div className="panel">
            <div className="detail-frame">
              {d.links.media_sample || d.links.media_preview ? (
                <img src={safeMediaPath(d.links.media_sample ?? d.links.media_preview)} alt={content.caption?.text ?? `image ${shortId(d.id)}`} className="asset-img" />
              ) : (
                <div className="detail-placeholder">no authorized media</div>
              )}
              {set0?.regions && set0.source_width && set0.source_height && <RegionOverlay regions={set0.regions} width={set0.source_width} height={set0.source_height} />}
            </div>
            <dl className="kv">
              <dt>Revision</dt>
              <dd className="num">{d.current_revision}</dd>
              <dt>Post</dt>
              <dd>{d.links.booru_post ? <Link to={`/posts/${d.links.booru_post.split('/').pop()}`}>open in Library</Link> : <span className="muted">withheld or not stored</span>}</dd>
              <dt>Jobs</dt>
              <dd>
                {(d.jobs ?? []).slice(0, 5).map((j) => (
                  <Link key={j.id} to={`/processing/jobs/${j.id}`} className="mono tagpill">
                    {shortId(j.id)}
                  </Link>
                ))}
              </dd>
            </dl>
            <div className="row-actions">
              <Button icon="retry" disabled={refresh.isPending} onClick={() => refresh.mutate()}>
                Run analysis refresh
              </Button>
              {isAdmin(s) && <Link to={`/processing/review?asset=${d.id}`}>Correct tags or entities</Link>}
            </div>
            {refresh.isError && <ErrorState compact title="Refresh refused" error={refresh.error} />}
          </div>
          <div className="panel">
            <h2>Comparisons</h2>
            {!s.features.regions ? (
              <p className="muted">Comparisons are not enabled on this server.</p>
            ) : cmp.isPending ? (
              <Spinner />
            ) : cmp.isError ? (
              <ErrorState compact error={cmp.error} />
            ) : (
              <ComparisonRuns data={cmp.data} />
            )}
          </div>
        </div>
        <div className="stack">
          <div className="panel">
            <h2>Semantic snapshot</h2>
            {snap.isPending ? (
              <Spinner />
            ) : snap.isError ? (
              toApiError(snap.error).status === 404 ? <p className="muted">No snapshot yet.</p> : <ErrorState compact error={snap.error} />
            ) : (
              <div className="stack">
                <p className="small muted">
                  Version {snap.data.version} · policy <span className="mono">{snap.data.policy_version}</span> · {snap.data.observation_ids?.length ?? 0} observations
                </p>
                {content.caption?.text && (
                  <p>
                    <q>{content.caption.text}</q>{' '}
                    <span className="small muted">
                      ({content.caption.source_kind}:{content.caption.source_ref})
                    </span>
                  </p>
                )}
                <h3 className="h-sub">Entities</h3>
                {(content.entities ?? []).length === 0 ? (
                  <p className="muted small">No adopted entities.</p>
                ) : (
                  <ul className="rows">
                    {(content.entities ?? []).map((e, i) => (
                      <li key={i} className="row">
                        <span className="mono">
                          {e.entity_type}: {e.name ?? e.anonymous_key ?? 'anonymous'}
                        </span>
                        {e.namespace && <span className="muted small">{e.namespace}</span>}
                        {e.state && <StateBadge state={e.state === 'confirmed' ? 'succeeded' : 'pending'} label={e.state.replace(/_/g, ' ')} />}
                        <Evidence ev={e.evidence} />
                      </li>
                    ))}
                  </ul>
                )}
                <h3 className="h-sub">Tags</h3>
                <ul className="rows">
                  {(content.tags ?? []).map((t) => (
                    <li key={`${t.namespace}:${t.tag}`} className="row">
                      <span className="mono">
                        {t.namespace}:{t.tag}
                      </span>
                      <span className="small muted">{t.state?.replace(/_/g, ' ')}</span>
                      <Evidence ev={t.evidence} />
                    </li>
                  ))}
                  {(content.tag_candidates ?? []).map((t) => (
                    <li key={`c-${t.namespace}:${t.tag}`} className="row">
                      <span className="mono muted">
                        {t.namespace}:{t.tag}
                      </span>
                      <StatusBadge tone="pending" label={`candidate: ${t.state?.replace(/_/g, ' ') ?? 'not adopted'}`} />
                      <Evidence ev={t.evidence} />
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
          <div className="panel">
            <h2>Regions</h2>
            {!set0 ? (
              <p className="muted">{regions.isPending ? 'Loading…' : 'No region set.'}</p>
            ) : (
              <div className="stack">
                <div className="row small">
                  <StatusBadge tone={set0.synthetic ? 'neutral' : 'info'} label={set0.synthetic ? 'synthetic boxes (not a detection)' : `${set0.detector_kind} detector`} />
                  <span className="mono muted">{set0.detector_id}</span>
                  <span>outcome {set0.outcome.replace(/_/g, ' ')}</span>
                </div>
                <ul className="pick-strip" aria-label="Region crops">
                  {(set0.regions ?? []).map((r) => (
                    <li key={r.id} className="stack small">
                      <span className="pick">
                        {s.features.media_artifacts && r.output ? <Thumbnail src={`/v1/regions/${r.id}/crop`} alt={`region ${r.key} ${r.label}`} /> : <Thumbnail alt={`region ${r.key}`} />}
                      </span>
                      <span className="mono">
                        {r.key} {r.label}
                      </span>
                      <span className="muted">{r.output ? r.output.embedding_status.replace(/_/g, ' ') : 'not analysed'}</span>
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
          <div className="panel">
            <h2>Observations (source evidence)</h2>
            {obs.isPending ? <Spinner /> : obs.isError ? <ErrorState compact error={obs.error} /> : <Table compact caption="Observations, newest first" rows={obs.data.observations ?? []} columns={obsCols} rowKey={(o) => o.id ?? ''} pageSize={10} empty={<EmptyState title="No observations" />} />}
          </div>
        </div>
      </div>
    </ExplorePage>
  )
}
