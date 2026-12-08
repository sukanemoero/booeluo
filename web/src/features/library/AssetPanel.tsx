// Linked Processing asset: storage/provenance, integrity, attributes with
// versions, tag provenance, jobs, regions (overlay toggle) and comparisons.
// Judgment confidence is labelled uncalibrated; refused pairs are "not sent".
import { Link } from 'react-router'
import type { AssetDetail, ComparisonPair, Region, RegionSet } from '../../core/api/types'
import { useCurrentSession } from '../../core/auth/session'
import { formatBytes, formatTime, shortId } from '../../core/format'
import { Button, ErrorState, JudgmentTable, Spinner, StateBadge, StatusBadge, Thumbnail, Unsupported } from '../../core/ui'
import { useAsset, useComparisons, useRegions } from './api'
import { ApiError } from '../../core/api/errors'

export function AssetPanel({
  assetId,
  overlayOn,
  onOverlay,
}: {
  assetId: string
  overlayOn: boolean
  onOverlay: (o: { regions: Region[]; w: number; h: number } | null) => void
}) {
  const session = useCurrentSession()
  const a = useAsset(assetId)
  const regions = useRegions(assetId, session.features.regions)
  const comps = useComparisons(assetId, session.features.knowledge || session.features.regions)
  if (a.isPending) return <Spinner label="Loading asset" />
  if (a.isError) return <ErrorState title="Asset unavailable" error={a.error} onRetry={() => void a.refetch()} />
  const asset = a.data
  const rev = asset.revisions.find((r) => r.revision === asset.current_revision) ?? asset.revisions[0]

  return (
    <div className="stack">
      <p className="small muted">
        Asset <span className="mono">{shortId(asset.id)}</span> · revision {asset.current_revision} · lifecycle {asset.lifecycle}
      </p>
      {asset.integrity?.quarantined && <StatusBadge tone="error" icon="ban" label="Quarantined: media is withheld" />}

      <section aria-labelledby="as-storage">
        <h2 id="as-storage" className="h-sub">
          Storage and provenance
        </h2>
        {rev?.storage ? (
          <dl className="kv">
            <dt>State</dt>
            <dd>
              <StateBadge state={rev.storage.state ?? 'unknown'} />
            </dd>
            <dt>Provenance</dt>
            <dd>{rev.storage.provenance ?? <span className="muted">withheld</span>}</dd>
            <dt>Transformed</dt>
            <dd>{rev.storage.transformed === undefined ? '—' : rev.storage.transformed ? 'yes (stored bytes differ from upload)' : 'no'}</dd>
            <dt>Verified</dt>
            <dd className="num">{formatTime(rev.storage.verified_at)}</dd>
            <dt>Size</dt>
            <dd className="num">{formatBytes(rev.storage.stored_size ?? rev.size_bytes)}</dd>
            <dt>SHA-256</dt>
            <dd className="mono break">{rev.storage.stored_sha256 ?? rev.sha256}</dd>
          </dl>
        ) : (
          <p className="muted">No storage record yet.</p>
        )}
        {asset.integrity && (
          <p className="small">
            Integrity: <StateBadge state={asset.integrity.status ?? 'unknown'} /> {asset.integrity.last_verified_at && <span className="muted">checked {formatTime(asset.integrity.last_verified_at)}</span>}
          </p>
        )}
      </section>

      <Attributes asset={asset} />
      <TagProvenance asset={asset} />

      <section aria-labelledby="as-jobs">
        <h2 id="as-jobs" className="h-sub">
          Jobs
        </h2>
        {asset.jobs && asset.jobs.length > 0 ? (
          <ul className="rows">
            {asset.jobs.map((j) => (
              <li key={j.id} className="row">
                <StateBadge state={j.state} />
                <Link to={`/processing/jobs/${j.id}`} className="mono">
                  {shortId(j.id)}
                </Link>
                <span className="mono small">{j.plan_version}</span>
                <span className="muted small num">{formatTime(j.created_at)}</span>
              </li>
            ))}
          </ul>
        ) : (
          <p className="muted">No visible jobs.</p>
        )}
      </section>

      <section aria-labelledby="as-regions">
        <h2 id="as-regions" className="h-sub">
          Regions
        </h2>
        {!session.features.regions ? (
          <Unsupported what="Regions" reason="not_enabled" />
        ) : regions.isPending ? (
          <Spinner />
        ) : regions.isError ? (
          <ErrorState compact error={regions.error} title="Regions unavailable" />
        ) : (
          <RegionSets sets={regions.data.region_sets} overlayOn={overlayOn} onOverlay={onOverlay} />
        )}
      </section>

      <section aria-labelledby="as-cmp">
        <h2 id="as-cmp" className="h-sub">
          Comparisons
        </h2>
        {comps.isPending && comps.fetchStatus === 'idle' ? (
          <Unsupported what="Comparisons" reason="not_enabled" />
        ) : comps.isPending ? (
          <Spinner />
        ) : comps.isError ? (
          comps.error instanceof ApiError && comps.error.code === 'not_enabled' ? (
            <Unsupported what="Comparisons" reason="not_enabled" />
          ) : (
            <ErrorState compact error={comps.error} title="Comparisons unavailable" />
          )
        ) : comps.data.comparison_runs.length === 0 ? (
          <p className="muted">No comparison runs.</p>
        ) : (
          <div className="stack">
            {comps.data.comparison_runs.map((run) => (
              <div key={run.id} className="subpanel">
                <p className="small">
                  Run <span className="mono">{shortId(run.id)}</span> · {run.outcome} · {run.pairs.length} of max {run.max_pairs} pairs
                  {run.skipped_candidates > 0 && ` · ${run.skipped_candidates} candidates skipped`} · <span className="mono">{run.contract_version}</span>
                </p>
                <ul className="pairs">
                  {run.pairs.map((pr) => (
                    <PairRow key={pr.id} pair={pr} originId={asset.id} />
                  ))}
                </ul>
              </div>
            ))}
            {comps.data.hidden_pairs > 0 && <p className="muted small">{comps.data.hidden_pairs} pairs hidden (the other image is not visible to you).</p>}
          </div>
        )}
      </section>
    </div>
  )
}

function Attributes({ asset }: { asset: AssetDetail }) {
  const ms = asset.attributes.measurements
  return (
    <section aria-labelledby="as-attr">
      <h2 id="as-attr" className="h-sub">
        Attributes
      </h2>
      {ms.length === 0 ? (
        <p className="muted">Not measured yet.</p>
      ) : (
        ms.map((m, i) => (
          <div key={`${m.algorithm_version}-${m.revision}-${i}`} className="subpanel">
            <p className="small">
              <span className="mono">{m.algorithm_version}</span> · revision {m.revision} <span className="muted">· {formatTime(m.measured_at)}</span>
            </p>
            <dl className="kv">
              <dt>Size</dt>
              <dd className="num">
                {m.oriented_width} × {m.oriented_height} {m.exif_orientation && m.exif_orientation !== 1 ? `(EXIF ${m.exif_orientation})` : ''}
              </dd>
              <dt>Aspect</dt>
              <dd className="num">
                {m.aspect} {m.orientation && `· ${m.orientation}`}
              </dd>
              <dt>Alpha</dt>
              <dd>
                {m.alpha_mode ?? '—'} {m.opaque_fraction !== undefined && <span className="num muted">({Math.round(m.opaque_fraction * 100)}% opaque)</span>}
              </dd>
              {m.luma && (
                <>
                  <dt>Luma</dt>
                  <dd className="mono small">{summarize(m.luma)}</dd>
                </>
              )}
            </dl>
            {(m.classifications ?? []).map((c) => (
              <p key={c.policy_version} className="small">
                <span className="mono">{c.policy_version}</span>: {c.brightness_class} · {c.orientation_class}
                {c.technical_tags && c.technical_tags.length > 0 && (
                  <>
                    {' '}
                    · tags <span className="mono">{c.technical_tags.join(' ')}</span>
                  </>
                )}
              </p>
            ))}
          </div>
        ))
      )}
    </section>
  )
}

function summarize(o: Record<string, unknown>): string {
  return Object.entries(o)
    .filter(([, v]) => typeof v === 'number' || typeof v === 'string')
    .slice(0, 6)
    .map(([k, v]) => `${k} ${typeof v === 'number' ? Number(v.toFixed(3)) : v}`)
    .join(' · ')
}

function TagProvenance({ asset }: { asset: AssetDetail }) {
  const t = asset.tags
  return (
    <section aria-labelledby="as-tags">
      <h2 id="as-tags" className="h-sub">
        Tag provenance
      </h2>
      <p className="small">
        <strong>Booru</strong>{' '}
        {t.booru_withheld ? (
          <span className="muted">withheld (your upload did not create this post)</span>
        ) : t.booru ? (
          <>
            <span className="muted">read {formatTime(t.booru.observed_at)}:</span> <span className="mono">{(t.booru.tags ?? []).join(' ') || 'none'}</span>
          </>
        ) : (
          <span className="muted">not read yet</span>
        )}
      </p>
      <p className="small">
        <strong>Technical</strong> <span className="muted">(proposed, never adopted automatically)</span>:{' '}
        {t.technical.length ? (
          t.technical.map((x) => (
            <span key={`${x.tag}-${x.policy_version}`} className="mono tagpill" title={x.policy_version}>
              {x.tag}
              {x.adopted ? ' ✓' : ''}
            </span>
          ))
        ) : (
          <span className="muted">none</span>
        )}
      </p>
      <p className="small">
        <strong>Writeback</strong>:{' '}
        {t.writeback.length ? (
          t.writeback.map((x) => (
            <span key={`${x.tag}-${x.domain}`} className="mono tagpill" title={`${x.domain} · ${x.state}`}>
              {x.tag} ({x.state})
            </span>
          ))
        ) : (
          <span className="muted">none</span>
        )}
      </p>
    </section>
  )
}

function RegionSets({ sets, overlayOn, onOverlay }: { sets: RegionSet[]; overlayOn: boolean; onOverlay: (o: { regions: Region[]; w: number; h: number } | null) => void }) {
  const latest = sets[0]
  if (!latest) return <p className="muted">No region detection for this asset.</p>
  const regions = latest.regions ?? []
  const canOverlay = regions.length > 0 && !!latest.source_width && !!latest.source_height
  return (
    <div className="stack">
      <p className="small">
        {latest.outcome} · detector <span className="mono">{latest.detector_id}</span> ({latest.detector_kind}
        {latest.detector_remote ? ', remote' : ''}) · {regions.length} regions
        {latest.synthetic && ' · synthetic boxes (not a detection)'}
        {latest.truncated > 0 && ` · ${latest.truncated} truncated`}
      </p>
      {canOverlay && (
        <Button
          icon="image"
          aria-pressed={overlayOn}
          onClick={() => onOverlay(overlayOn ? null : { regions, w: latest.source_width ?? 0, h: latest.source_height ?? 0 })}
        >
          {overlayOn ? 'Hide region boxes' : 'Show region boxes'}
        </Button>
      )}
      {regions.length > 0 && (
        <table className="table compact">
          <thead>
            <tr>
              <th scope="col">Key</th>
              <th scope="col">Label</th>
              <th scope="col">Score</th>
              <th scope="col">Embedding</th>
            </tr>
          </thead>
          <tbody>
            {regions.map((r) => (
              <tr key={r.id}>
                <th scope="row" className="mono">
                  {r.key}
                </th>
                <td>{r.label}</td>
                <td className="num">
                  {r.raw_score == null ? '—' : r.raw_score.toFixed(2)} <span className="muted small">{r.score_kind.replace(/_/g, ' ')}</span>
                </td>
                <td>
                  {r.output ? (
                    r.output.embedding_status === 'skipped_transfer_not_approved' ? (
                      <StatusBadge tone="warn" icon="ban" label="not sent (transfer not approved)" />
                    ) : (
                      <StateBadge state={r.output.embedding_status} />
                    )
                  ) : (
                    <StatusBadge tone="pending" label="pending" />
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </div>
  )
}

function PairRow({ pair, originId }: { pair: ComparisonPair; originId: string }) {
  const other = pair.a.asset_id === originId ? pair.b : pair.a
  return (
    <li className="pair">
      <div className="pair-thumb">
        <Thumbnail src={`/v1/assets/${other.asset_id}/media/preview`} alt={`Compared asset ${shortId(other.asset_id)}`} />
      </div>
      <div className="pair-body">
        <p className="small">
          <span className="mono">{pair.key}</span> vs <span className="mono">{shortId(other.asset_id)}</span>{' '}
          {pair.state === 'refused' ? (
            <StatusBadge tone="warn" icon="ban" label={`not sent (${pair.reason ?? 'refused'})`} />
          ) : pair.state === 'judged' ? (
            <StatusBadge tone="ok" label="judged" />
          ) : (
            <StateBadge state={pair.state} label={pair.reason ? `${pair.state} (${pair.reason})` : pair.state} />
          )}
          {pair.real_person_excluded && <StatusBadge tone="neutral" label="real person: no identity judgment" />}
        </p>
        {pair.state === 'judged' && pair.judgments.length > 0 && <JudgmentTable judgments={pair.judgments} />}
        {pair.state === 'judged' && pair.untrusted_notes && <p className="muted small">Evidence notes are untrusted model text.</p>}
      </div>
    </li>
  )
}

