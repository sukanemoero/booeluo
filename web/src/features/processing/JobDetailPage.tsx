// Job detail: state and separate dimensions, the step timeline (levels,
// fan-out branches, attempts, blocked reasons, next retry), the safe
// failure history and the live event log. Retry/cancel exactly as the API
// supports them; cancel is never deletion. No percentage or ETA.
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import type { JobSnapshot } from '../../core/api/types'
import { isAdmin, useCurrentSession } from '../../core/auth/session'
import { formatTime, shortId } from '../../core/format'
import { failureHelp } from '../../core/jobs/failureHelp'
import { isTerminal, jobActions, progressText } from '../../core/jobs/timeline'
import { Button, Dialog, ErrorState, Spinner, StateBadge, StatusBadge, StepTimeline, toast, type Tone } from '../../core/ui'
import { useAnalysisRefresh, useJob, useJobAction, useJobFailures } from './api'
import { useJobLive, type LiveStatus } from './live'
import { ProcessingPage } from './Nav'

const LIVE: Record<LiveStatus, { tone: Tone; label: string }> = {
  connecting: { tone: 'pending', label: 'connecting' },
  live: { tone: 'ok', label: 'live' },
  reconnecting: { tone: 'warn', label: 'reconnecting (resumes from the last event)' },
  ended: { tone: 'neutral', label: 'ended: job finished, all events received' },
  closed: { tone: 'warn', label: 'not live' },
}

function Dimensions({ j }: { j: JobSnapshot }) {
  const d = j.dimensions
  if (!d) return null
  const caps = d.ai_capabilities
  return (
    <div className="row" aria-label="Status dimensions">
      {d.security && <StateBadge state={d.security.state === 'passed' ? 'passed' : d.security.state.startsWith('rejected') ? 'rejected' : d.security.state} label={`security ${d.security.state.replace(/_/g, ' ')}`} />}
      {d.ingestion && <StateBadge state={d.ingestion} label={`storage ${d.ingestion.replace(/_/g, ' ')}`} />}
      {d.attributes && <StateBadge state={d.attributes} label={`attributes ${d.attributes.replace(/_/g, ' ')}`} />}
      <StateBadge state={d.ai} label={`AI ${d.ai.replace(/_/g, ' ')}`} />
      {caps &&
        Object.entries(caps).map(([k, v]) => (
          <StateBadge key={k} state={v === 'missing' ? 'missing' : v} label={`${k.replace(/_/g, ' ')} ${v}`} />
        ))}
    </div>
  )
}

export function JobDetailPage() {
  const { id = '' } = useParams()
  const s = useCurrentSession()
  const nav = useNavigate()
  const q = useJob(id)
  const terminalKnown = q.data ? isTerminal(q.data.state) : false
  const live = useJobLive(id, q.isSuccess)
  const failures = useJobFailures(id, q.isSuccess)
  const action = useJobAction(id)
  const refresh = useAnalysisRefresh()
  const [confirmCancel, setConfirmCancel] = useState(false)

  if (q.isPending) return <ProcessingPage title="Job"><Spinner label="Loading job" /></ProcessingPage>
  if (q.isError) return <ProcessingPage title="Job"><ErrorState error={q.error} onRetry={() => void q.refetch()} /></ProcessingPage>
  const j = q.data
  const acts = jobActions(j.state)
  const run = (a: 'retry' | 'cancel') =>
    action.mutate(a, {
      onSuccess: () => toast(a === 'retry' ? 'Retry recorded. Failed steps will run again on the same plan.' : 'Cancellation requested. Nothing was deleted.'),
    })
  const prog = progressText(j.progress)
  return (
    <ProcessingPage title={`Job ${shortId(j.id)}`}>
      <div className="cols-2">
        <div className="stack">
          <div className="panel">
            <div className="panel-head">
              <div className="row">
                <StateBadge state={j.state} />
                {j.partial && <StatusBadge tone="warn" label="partial: some optional evidence is missing" />}
                {j.cancel_requested_at && <StatusBadge tone="warn" label={`cancel requested ${formatTime(j.cancel_requested_at)}`} />}
              </div>
              <div className="row-actions">
                {acts.retry && (
                  <Button icon="retry" onClick={() => run('retry')} disabled={action.isPending}>
                    Retry failed steps
                  </Button>
                )}
                {acts.cancel && (
                  <Button variant="danger" icon="x" onClick={() => setConfirmCancel(true)} disabled={action.isPending}>
                    Cancel job
                  </Button>
                )}
                {!acts.retry && !acts.cancel && <span className="small muted">No retry or cancel: the job is {j.state.replace(/_/g, ' ')}.</span>}
              </div>
            </div>
            {action.isError && <ErrorState compact title={`Could not ${action.variables === 'retry' ? 'retry' : 'cancel'}`} error={action.error} />}
            <Dimensions j={j} />
            <dl className="kv">
              <dt>Plan</dt>
              <dd className="mono">{j.plan_version}</dd>
              <dt>Execution pins</dt>
              <dd>See each step’s recorded profile ID below. Retrying preserves the accepted plan and immutable profiles; the active AI release is not substituted. Configuration release revision is not exposed by this job contract.</dd>
              <dt>Asset</dt>
              <dd>
                <Link to={`/explore/assets/${j.asset.id}`} className="mono">
                  {shortId(j.asset.id)}
                </Link>{' '}
                <span className="muted">revision {j.asset.revision}</span>
              </dd>
              <dt>Progress</dt>
              <dd>{prog ?? 'not reported for this plan'}</dd>
              {j.missing_evidence && j.missing_evidence.length > 0 && (
                <>
                  <dt>Missing evidence</dt>
                  <dd className="mono">{j.missing_evidence.join(', ')}</dd>
                </>
              )}
              <dt>Retries</dt>
              <dd className="num">{j.retry_count}</dd>
              <dt>Created</dt>
              <dd className="num">{formatTime(j.created_at)}</dd>
              <dt>Finished</dt>
              <dd className="num">{j.finished_at ? formatTime(j.finished_at) : 'not finished'}</dd>
              <dt>Trace</dt>
              <dd className="mono break">{j.trace_id}</dd>
              <dt>Result</dt>
              <dd>{j.result.available ? `available (${j.result.embeddings.length} embedding${j.result.embeddings.length === 1 ? '' : 's'})` : 'no result-producing output'}</dd>
            </dl>
            {j.storage && (
              <p className="small">
                Storage <StateBadge state={j.storage.state} />
              </p>
            )}
          </div>
          <div className="panel">
            <h2>Steps</h2>
            <StepTimeline snapshot={j} failures={failures.data?.items ?? []} />
          </div>
          <div className="panel">
            <h2>Failure history</h2>
            {failures.isError ? (
              <ErrorState compact error={failures.error} />
            ) : !failures.data ? (
              <Spinner />
            ) : failures.data.items.length === 0 ? (
              <p className="muted">No attempt failed.</p>
            ) : (
              <div className="table-wrap">
              <table className="table compact failures">
                <caption className="sr-only">Safe failure history, oldest first</caption>
                <thead>
                  <tr>
                    <th scope="col">When</th>
                    <th scope="col">Step</th>
                    <th scope="col">Attempt</th>
                    <th scope="col">Code</th>
                    <th scope="col">Class</th>
                    <th scope="col">Next</th>
                    <th scope="col">Message</th>
                  </tr>
                </thead>
                <tbody>
                  {failures.data.items.map((f) => {
                    const help = failureHelp(f)
                    return (
                    <tr key={f.id} data-failure-kind={help?.kind}>
                      <td className="num when">{formatTime(f.occurred_at)}</td>
                      <td className="mono">{f.source}</td>
                      <td className="num">{f.attempt}</td>
                      <td className="mono">{f.code}</td>
                      <td>
                        {help ? <StatusBadge tone={help.tone} label={help.label} title={f.class} /> : f.class} <span className="muted">({f.category})</span>
                      </td>
                      <td>
                        {f.next_action.replace(/_/g, ' ')}
                        {f.next_retry_at ? <span className="num"> at {formatTime(f.next_retry_at)}</span> : null}
                      </td>
                      <td className="msg">
                        {f.message}
                        {help && (
                          <span className="small">
                            {' '}
                            {help.explanation} <span className="muted">{help.next}</span>
                          </span>
                        )}
                      </td>
                    </tr>
                    )
                  })}
                </tbody>
              </table>
              </div>
            )}
          </div>
        </div>
        <div className="stack">
          <div className="panel" aria-live="polite">
            <div className="panel-head">
              <h2>Live events</h2>
              <StatusBadge tone={LIVE[live.status].tone} label={LIVE[live.status].label} />
            </div>
            <p className="small muted num" data-testid="live-cursor">
              Cursor {live.lastSeq} · reconnects {live.reconnects} · resets {live.resets}
            </p>
            {live.status === 'closed' && (
              <Button icon="retry" onClick={live.reconnect}>
                Reconnect live updates
              </Button>
            )}
            <ol className="rows small event-log" aria-label="Job events" reversed>
              {[...live.events].reverse().slice(0, 60).map((e) => (
                <li key={e.seq} className="row">
                  <span className="num muted">#{e.seq}</span>
                  <span className="mono">{e.type}</span>
                  {eventStep(e.data) && <span className="mono muted">{eventStep(e.data)}</span>}
                </li>
              ))}
            </ol>
            {terminalKnown && live.events.length === 0 && live.status !== 'connecting' && <p className="muted small">No events received.</p>}
          </div>
          <div className="panel">
            <h2>Selective reprocessing</h2>
            <p className="small">
              Analysis refresh runs the region and comparison branches again for this asset&apos;s current revision. It repeats no vision or embedding call, and
              only approved images are sent to a provider.
            </p>
            <Button
              icon="retry"
              disabled={refresh.isPending}
              onClick={() =>
                refresh.mutate(j.asset.id, {
                  onSuccess: (r) => {
                    toast(r.status === 200 ? 'A refresh for this revision is already in progress.' : 'Analysis refresh accepted.')
                    nav(`/processing/jobs/${r.data.id}`)
                  },
                })
              }
            >
              Run analysis refresh
            </Button>
            {refresh.isError && <ErrorState compact title="Refresh refused" error={refresh.error} />}
            {isAdmin(s) && (
              <p className="small muted">
                Transfer approval for this asset: <Link to={`/processing/transfers?asset=${j.asset.id}`}>check or grant</Link>.
              </p>
            )}
          </div>
        </div>
      </div>
      <Dialog
        open={confirmCancel}
        onClose={() => setConfirmCancel(false)}
        title="Cancel this job?"
        footer={
          <>
            <Button onClick={() => setConfirmCancel(false)}>Keep running</Button>
            <Button
              variant="danger"
              onClick={() => {
                setConfirmCancel(false)
                run('cancel')
              }}
            >
              Request cancellation
            </Button>
          </>
        }
      >
        <p>Waiting steps are canceled now; a running step stops after its current attempt.</p>
        <p>
          <strong>Cancel is not deletion.</strong> The image, the asset and anything already stored stay. A request already sent to a provider cannot be revoked.
        </p>
      </Dialog>
    </ProcessingPage>
  )
}

function eventStep(d: unknown): string | null {
  const v = (d as { step?: unknown } | null)?.step
  return typeof v === 'string' ? v : null
}
