// Jobs list: state filter (server side), page size and cursor pagination.
import { useSearchParams, Link } from 'react-router'
import { CursorPager, ErrorState, Select, SortHint, Spinner, StateBadge, Table, type Column } from '../../core/ui'
import type { JobSummary } from '../../core/api/types'
import { formatTime, shortId } from '../../core/format'
import { JOB_STATES, useJobs } from './api'
import { ProcessingPage } from './Nav'

const SIZES = [20, 50, 100]

export function JobsPage() {
  const [sp, setSp] = useSearchParams()
  const state = sp.get('state') ?? ''
  const limit = SIZES.includes(Number(sp.get('limit'))) ? Number(sp.get('limit')) : 20
  // Cursor stack in the URL so Back/Forward and reloads keep the page.
  const cursors = (sp.get('c') ?? '').split(',').filter(Boolean)
  const cursor = cursors[cursors.length - 1] ?? ''
  const q = useJobs({ state, cursor, limit })
  const set = (patch: Record<string, string | null>) => {
    const n = new URLSearchParams(sp)
    for (const [k, v] of Object.entries(patch)) {
      if (v === null || v === '') n.delete(k)
      else n.set(k, v)
    }
    setSp(n)
  }
  const columns: Column<JobSummary>[] = [
    { id: 'id', header: 'Job', rowHeader: true, cell: (j) => <Link to={`/processing/jobs/${j.id}`} className="mono">{shortId(j.id)}</Link>, sortValue: (j) => j.id },
    { id: 'state', header: 'State', cell: (j) => <StateBadge state={j.state} />, sortValue: (j) => j.state },
    { id: 'plan', header: 'Plan', cell: (j) => <span className="mono">{j.plan_version}</span>, sortValue: (j) => j.plan_version },
    { id: 'asset', header: 'Asset', cell: (j) => <Link to={`/explore/assets/${j.asset.id}`} className="mono">{shortId(j.asset.id)}</Link>, sortValue: (j) => j.asset.id },
    { id: 'retries', header: 'Retries', numeric: true, cell: (j) => j.retry_count, sortValue: (j) => j.retry_count },
    { id: 'created', header: 'Created', cell: (j) => <span className="num">{formatTime(j.created_at)}</span>, sortValue: (j) => j.created_at },
    { id: 'finished', header: 'Finished', cell: (j) => <span className="num">{j.finished_at ? formatTime(j.finished_at) : j.cancel_requested_at ? 'cancel requested' : '—'}</span>, sortValue: (j) => j.finished_at },
  ]
  return (
    <ProcessingPage title="Processing">
      <div className="toolbar">
        <Select
          label="State"
          value={state}
          onChange={(e) => set({ state: e.target.value, c: null })}
          options={[{ value: '', label: 'Any state' }, ...JOB_STATES.map((s) => ({ value: s, label: s.replace(/_/g, ' ') }))]}
        />
        <Select label="Page size" value={String(limit)} onChange={(e) => set({ limit: e.target.value, c: null })} options={SIZES.map((n) => ({ value: String(n), label: String(n) }))} />
        <SortHint />
      </div>
      {q.isPending ? (
        <Spinner label="Loading jobs" />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <>
          <Table
            caption="Jobs, newest first"
            rows={q.data.items}
            columns={columns}
            rowKey={(j) => j.id}
            sortNote="sorting applies to this page"
            empty={state ? `No ${state.replace(/_/g, ' ')} jobs.` : 'No jobs yet.'}
          />
          <CursorPager
            label="Jobs pages"
            index={cursors.length}
            hasNext={!!q.data.next_cursor && q.data.items.length > 0}
            onPrev={() => set({ c: cursors.slice(0, -1).join(',') || null })}
            onNext={() => q.data.next_cursor && set({ c: [...cursors, q.data.next_cursor].join(',') })}
          />
        </>
      )}
    </ProcessingPage>
  )
}
