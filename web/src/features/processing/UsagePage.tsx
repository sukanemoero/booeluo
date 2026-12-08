// Usage (admin): provider requests per profile with actual, estimated and
// unknown cost kept separate. Unknown cost is never shown as free.
import { useState } from 'react'
import { formatTime } from '../../core/format'
import { ErrorState, Select, Spinner, UsageCells, UsageTable } from '../../core/ui'
import { useProviders } from './api'
import { AdminOnly, ProcessingPage } from './Nav'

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
