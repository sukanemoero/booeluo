// Transfer approvals (admin): grant scope external_model for listed assets
// (each outcome reported independently) and look up an asset's approval.
// Without an active approval no image byte is sent to a provider.
import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { toApiError } from '../../core/api/errors'
import { formatTime, shortId } from '../../core/format'
import { Button, ErrorState, Spinner, StateBadge, StatusBadge, TextField } from '../../core/ui'
import { useApproveTransfers, useTransferApproval } from './api'
import { AdminOnly, ProcessingPage } from './Nav'

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

export function parseAssetIds(text: string): { ids: string[]; invalid: string[] } {
  const parts = text.split(/[\s,]+/).filter(Boolean)
  const ids = [...new Set(parts.filter((p) => UUID.test(p)).map((p) => p.toLowerCase()))]
  return { ids, invalid: parts.filter((p) => !UUID.test(p)) }
}

function Lookup({ initial }: { initial: string }) {
  const [asset, setAsset] = useState(initial)
  const [shown, setShown] = useState(initial)
  const q = useTransferApproval(shown, UUID.test(shown))
  const notFound = q.isError && toApiError(q.error).status === 404
  return (
    <form
      className="panel"
      onSubmit={(e) => {
        e.preventDefault()
        setShown(asset.trim().toLowerCase())
      }}
    >
      <h2>Look up one asset</h2>
      <div className="form-row">
        <TextField label="Asset ID" value={asset} onChange={(e) => setAsset(e.target.value)} className="grow" />
        <Button type="submit">Look up</Button>
      </div>
      {UUID.test(shown) &&
        (q.isPending ? (
          <Spinner />
        ) : notFound ? (
          <p data-approval="none">
            <StatusBadge tone="neutral" icon="ban" label="never approved: no image of this asset is sent to a provider" />
          </p>
        ) : q.isError ? (
          <ErrorState compact error={q.error} />
        ) : (
          <dl className="kv" data-approval={q.data.active ? 'active' : 'revoked'}>
            <dt>State</dt>
            <dd>{q.data.active ? <StatusBadge tone="ok" label="active: approved for external model transfer" /> : <StatusBadge tone="neutral" label={`revoked ${formatTime(q.data.revoked_at)}`} />}</dd>
            <dt>Scope</dt>
            <dd className="mono">{q.data.scope}</dd>
            <dt>Approved</dt>
            <dd>
              {q.data.approved_by} · {formatTime(q.data.approved_at)}
            </dd>
            {q.data.note && (
              <>
                <dt>Note</dt>
                <dd>{q.data.note}</dd>
              </>
            )}
          </dl>
        ))}
    </form>
  )
}

export function TransfersPage() {
  const [sp] = useSearchParams()
  return (
    <ProcessingPage title="Transfer approvals">
      <AdminOnly what="Transfer approval">
        <TransfersBody initial={sp.get('asset') ?? ''} />
      </AdminOnly>
    </ProcessingPage>
  )
}

function TransfersBody({ initial }: { initial: string }) {
  const [text, setText] = useState(initial)
  const [note, setNote] = useState('')
  const m = useApproveTransfers()
  const { ids, invalid } = parseAssetIds(text)
  const ok = ids.length >= 1 && ids.length <= 50 && invalid.length === 0
  return (
    <div className="cols">
      <form
        className="panel"
        onSubmit={(e) => {
          e.preventDefault()
          if (ok) m.mutate({ asset_ids: ids, note })
        }}
      >
        <h2>Approve external transfer</h2>
        <p className="small">
          Grants scope <span className="mono">external_model</span>: whole-image derivatives and region crops of these assets may be sent to the configured model provider. Approval
          alone runs nothing; start an analysis refresh to process an asset again.
        </p>
        <div className="field">
          <label htmlFor="tx-ids">Asset IDs (1 to 50, comma or line separated)</label>
          <textarea id="tx-ids" className="input" value={text} onChange={(e) => setText(e.target.value)} aria-describedby="tx-hint" />
          <div id="tx-hint" className="field-hint">
            {ids.length} valid{invalid.length ? `, ${invalid.length} not an asset ID` : ''}
          </div>
        </div>
        <TextField label="Note" value={note} maxLength={512} onChange={(e) => setNote(e.target.value)} />
        <div>
          <Button type="submit" variant="primary" disabled={!ok || m.isPending}>
            Approve {ids.length || ''}
          </Button>
        </div>
        {m.isError && <ErrorState compact title="Approval refused" error={m.error} />}
        {m.data && (
          <ul className="rows" aria-label="Approval outcomes">
            {(m.data.results ?? []).map((r) => (
              <li key={r.asset_id} className="row">
                <StateBadge state={r.status === 'approved' || r.status === 'already_approved' ? 'succeeded' : 'failed'} label={r.status?.replace(/_/g, ' ')} />
                <Link to={`/explore/assets/${r.asset_id}`} className="mono">
                  {shortId(r.asset_id)}
                </Link>
              </li>
            ))}
          </ul>
        )}
      </form>
      <Lookup initial={initial} />
    </div>
  )
}
