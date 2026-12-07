// Usage figures shared by Processing (usage) and System (providers):
// actual, estimated and unknown cost as separate figures, never summed and
// never "free" when anything is unknown.
import type { UsageTotals } from '../api/types'
import { usageView } from '../usage'
import { StatusBadge } from './Status'
import { Table, type Column } from './Table'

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

