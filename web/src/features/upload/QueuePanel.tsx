// Global minimized queue panel (bottom-right), persistent across routes.
// Hidden on the Upload page itself (which shows the full queue).
import { useEffect, useState } from 'react'
import { Link, useLocation } from 'react-router'
import { planBlockReason } from '../../core/ai/status'
import { useAiPlans } from '../../core/ai/useAiStatus'
import { useCurrentSession } from '../../core/auth/session'
import { Icon, IconButton, StatusBadge } from '../../core/ui'
import { useQueue, useQueueCounts } from './hooks'
import { phaseBadge, ServerStates, TransferBar } from './ItemStatus'
import { uploadRunner } from './runner'

export function QueuePanel() {
  const loc = useLocation()
  const q = useQueue()
  const c = useQueueCounts()
  const ai = useAiPlans()
  const [open, setOpen] = useState(false)
  if (loc.pathname === '/upload' || q.items.length === 0) return null
  const recent = q.items.slice(-8).reverse()
  return (
    <section className={open ? 'qpanel is-open' : 'qpanel'} aria-label="Upload queue">
      <div className="qpanel-head">
        <button type="button" className="qpanel-summary" aria-expanded={open} onClick={() => setOpen(!open)}>
          <Icon name="queue" />
          <span className="num">
            Uploads: {c.transferring} sending · {c.waiting} waiting · {c.processing} processing
            {c.problems > 0 ? ` · ${c.problems} need attention` : ''}
          </span>
        </button>
        {q.paused && <StatusBadge tone="warn" icon="pause" label="paused" />}
        <IconButton icon={open ? 'minimize' : 'maximize'} label={open ? 'Minimize upload queue' : 'Expand upload queue'} onClick={() => setOpen(!open)} />
      </div>
      {open && (
        <div className="qpanel-body">
          <ul className="qmini">
            {recent.map((it) => {
              const b = phaseBadge(it, it.phase === 'waiting' ? planBlockReason(ai.options, it.plan) : null)
              return (
                <li key={it.id}>
                  <span className="qname small" title={it.name}>
                    {it.name}
                  </span>
                  <TransferBar it={it} />
                  {it.phase === 'accepted' ? <ServerStates it={it} compact /> : <StatusBadge tone={b.tone} label={b.label} />}
                </li>
              )
            })}
          </ul>
          <div className="row-actions">
            <Link to="/upload" className="btn btn-secondary">
              Open upload page
            </Link>
            {q.paused ? (
              <button type="button" className="btn btn-secondary" onClick={() => uploadRunner.dispatch({ type: 'resume' })}>
                Resume
              </button>
            ) : (
              <button type="button" className="btn btn-secondary" onClick={() => uploadRunner.dispatch({ type: 'pause' })}>
                Pause
              </button>
            )}
          </div>
        </div>
      )}
    </section>
  )
}

export function UploadActions() {
  const c = useQueueCounts()
  const active = c.transferring + c.waiting + c.hashing
  return (
    <Link to="/upload" className="btn btn-primary topbar-upload" aria-label={active ? `Upload (${active} in queue)` : 'Upload'}>
      <Icon name="upload" />
      <span className="topbar-upload-label">Upload</span>
      {active > 0 && (
        <span className="count num" aria-hidden="true">
          {active}
        </span>
      )}
    </Link>
  )
}

/** Binds the runner to the signed-in principal; warns before leaving mid-transfer. */
export function UploadRuntime() {
  const s = useCurrentSession()
  const c = useQueueCounts()
  const { options, refetch } = useAiPlans()
  useEffect(() => {
    uploadRunner.attach(s.principal)
    return () => uploadRunner.detach()
  }, [s.principal])
  // Plans that cannot run on the server are never sent; a refusal by the
  // server (plan_unavailable) means the status is stale, so it is re-read.
  useEffect(() => {
    uploadRunner.setPlanGate((plan) => planBlockReason(options, plan))
  }, [options])
  useEffect(() => uploadRunner.onPlanRefused(refetch), [refetch])
  useEffect(() => {
    if (c.transferring + c.waiting + c.hashing === 0) return
    const h = (e: BeforeUnloadEvent) => {
      e.preventDefault()
    }
    window.addEventListener('beforeunload', h)
    return () => window.removeEventListener('beforeunload', h)
  }, [c.transferring, c.waiting, c.hashing])
  return null
}
