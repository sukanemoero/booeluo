// Usage (admin): provider requests per profile with actual, estimated and
// unknown cost kept separate. Unknown cost is never shown as free.
import { useState } from 'react'
import type { UsageTotals } from '../../core/api/types'
import { formatTime } from '../../core/format'
import { ErrorState, Select, Spinner, StatusBadge, Table, type Column } from '../../core/ui'
import { usageView } from '../../core/usage'
import { useProviders } from './api'
import { AdminOnly, ProcessingPage } from './Nav'

export function UsageCells({ u }: { u: UsageTotals }) {
  const v = usageView(u)
  return (
    <div className="stats">
      <div className="stat">
        <span className="stat-v">{u.requests}</span>
        <span className="stat-k">requests ({u.succeeded} ok, {u.failed} failed, {u.unknown} outcome unknown)</span>
      </div>
      <div className="stat">
        <span className="stat-v">{v.actual}</span>
        <span className="stat-k">actual (reported)</span>
      </div>
      <div className="stat">
        <span className="stat-v">{v.estimated}</span>
        <span className="stat-k">estimated (not reported)</span>
      </div>
      <div className="stat">
        <span className="stat-v">{v.unknownRequests}</span>
        <span className="stat-k">requests with unknown cost {v.unknownRequests ? '(not free)' : ''}</span>
      </div>
      <div className="stat">
        <span className="stat-v">{u.not_sent}</span>
        <span className="stat-k">not sent</span>
      </div>
      {u.free_model_requests != null && (
        <div className="stat">
          <span className="stat-v">{u.free_model_requests}</span>
          <span className="stat-k">free-model requests</span>
        </div>
      )}
    </div>
  )
}

type Row = { id: string; capability: string; model?: string | undefined; usage: UsageTotals }

export function UsageTable({ rows }: { rows: Row[] }) {
  const columns: Column<Row>[] = [
    { id: 'id', header: 'Profile', rowHeader: true, cell: (r) => <span className="mono">{r.id}</span>, sortValue: (r) => r.id },
    { id: 'cap', header: 'Capability', cell: (r) => r.capability, sortValue: (r) => r.capability },
    { id: 'req', header: 'Requests', numeric: true, cell: (r) => r.usage.requests, sortValue: (r) => r.usage.requests },
    { id: 'act', header: 'Actual', numeric: true, cell: (r) => usageView(r.usage).actual, sortValue: (r) => Number(r.usage.actual_usd) },
    { id: 'est', header: 'Estimated', numeric: true, cell: (r) => usageView(r.usage).estimated, sortValue: (r) => Number(r.usage.estimated_usd) },
    {
      id: 'unk',
      header: 'Unknown cost',
      numeric: true,
      cell: (r) => (r.usage.unknown_cost_requests ? <StatusBadge tone="warn" label={`${r.usage.unknown_cost_requests} req, not free`} /> : '0'),
      sortValue: (r) => r.usage.unknown_cost_requests,
    },
    { id: 'ns', header: 'Not sent', numeric: true, cell: (r) => r.usage.not_sent, sortValue: (r) => r.usage.not_sent },
  ]
  return <Table caption="Usage per provider profile" rows={rows} columns={columns} rowKey={(r) => r.id} initialSort={{ id: 'req', dir: 'desc' }} />
}

export function UsagePage() {
  return (
    <ProcessingPage title="Usage">
      <AdminOnly what="Provider usage">
        <UsageBody />
      </AdminOnly>
    </ProcessingPage>
  )
}

function UsageBody() {
  const [win, setWin] = useState('24h')
  const q = useProviders(win)
  return (
    <div className="stack">
      <div className="toolbar">
        <Select label="Window" value={win} onChange={(e) => setWin(e.target.value)} options={['1h', '24h', '7d', '30d'].map((w) => ({ value: w, label: w }))} />
        <span className="small muted">Actual, estimated and unknown cost are separate figures and are never added together.</span>
      </div>
      {q.isPending ? (
        <Spinner />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <>
          <div className="panel">
            <div className="panel-head">
              <h2>Total</h2>
              <span className="small muted">
                {q.data.providers_enabled === false ? 'providers disabled · ' : ''}window {q.data.window} · {formatTime(q.data.generated_at)}
              </span>
            </div>
            <UsageCells u={q.data.totals} />
            {q.data.unprofiled_usage && q.data.unprofiled_usage.requests > 0 && (
              <>
                <h3 className="h-sub">Requests without a profile</h3>
                <UsageCells u={q.data.unprofiled_usage} />
              </>
            )}
          </div>
          <UsageTable rows={q.data.profiles.map((p) => ({ id: p.id, capability: p.capability, model: p.model, usage: p.usage }))} />
        </>
      )}
    </div>
  )
}
