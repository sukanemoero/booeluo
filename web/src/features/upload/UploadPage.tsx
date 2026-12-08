// Upload page: add files or a folder (also while transferring), shared and
// per-item metadata, bounded concurrency, pause, per-item cancel/retry,
// receipt lookup and the full queue. The plan list, its default and the
// reason a plan cannot run come from the server (GET /v1/system/ai); the
// page never preselects an AI plan the server did not offer.
import { useEffect, useRef, useState, type DragEvent } from 'react'
import { isAiPlan, planBlockReason, resolvePlan, selectablePlans, type PlanOption } from '../../core/ai/status'
import { useAiPlans, type AiPlans } from '../../core/ai/useAiStatus'
import { api } from '../../core/api/client'
import { toApiError, type ApiError } from '../../core/api/errors'
import type { UploadReceipt, UploadReceiptList } from '../../core/api/types'
import { useCurrentSession } from '../../core/auth/session'
import { formatBytes, formatTime, shortId } from '../../core/format'
import { Button, EmptyState, ErrorState, Icon, Select, StateBadge, StatusBadge, TextField, toast } from '../../core/ui'
import { useQueue, useQueueCounts } from './hooks'
import { ItemPreview, phaseBadge, PostLink, ServerStates, TransferBar } from './ItemStatus'
import { BATCH_RE, newBatchLabel, PLAN_UNAVAILABLE, type ItemMeta, type QueueItem } from './queue'
import { uploadRunner } from './runner'

const META_KEY = 'booeluo.upload.meta'
const PLAN_RE = /^[a-z0-9][a-z0-9._-]{0,63}$/

/** Only the plan is remembered. External transfer approval is never restored. */
function loadRememberedPlan(): string | null {
  try {
    const m = JSON.parse(localStorage.getItem(META_KEY) ?? '{}') as { plan?: unknown }
    return typeof m.plan === 'string' && PLAN_RE.test(m.plan) ? m.plan : null
  } catch {
    return null
  }
}

function rememberPlan(plan: string): void {
  try {
    localStorage.setItem(META_KEY, JSON.stringify({ plan }))
  } catch {
    /* storage unavailable: the choice lasts for this page only */
  }
}

/** Select options: unavailable plans stay visible but cannot be chosen. */
function selectOptions(options: readonly PlanOption[], current?: string): Array<{ value: string; label: string; disabled?: boolean }> {
  const out = options.map((o) => ({ value: o.version, label: o.available ? o.label : `${o.label} (unavailable)`, disabled: !o.available }))
  if (current && !options.some((o) => o.version === current)) out.unshift({ value: current, label: `${current} (unavailable)`, disabled: true })
  return out
}

/** The reasons behind the disabled options, grouped; never hidden in a tooltip. */
function UnavailablePlans({ ai }: { ai: AiPlans }) {
  const off = ai.options.filter((o) => !o.available)
  if (ai.state === 'loading') return <p className="small muted" role="status">Checking which plans can run on this server. Until then only storage plans can be selected.</p>
  if (off.length === 0) return null
  const byReason = new Map<string, string[]>()
  for (const o of off) byReason.set(o.reason, [...(byReason.get(o.reason) ?? []), o.version])
  return (
    <div className="subpanel small" data-testid="plans-unavailable">
      <strong>{ai.state === 'unknown' ? 'AI status unknown' : 'Unavailable plans'}</strong>
      {ai.state === 'unknown' && (
        <>
          <p className="muted">The server did not report which AI plans can run, so only storage plans can be selected.</p>
          <div className="row-actions">
            <Button icon="retry" onClick={ai.refetch}>
              Check again
            </Button>
          </div>
        </>
      )}
      <ul className="rows">
        {[...byReason].map(([reason, versions]) => (
          <li key={reason}>
            <span className="mono">{versions.join(', ')}</span>: {reason}
          </li>
        ))}
      </ul>
    </div>
  )
}

export function UploadPage() {
  const session = useCurrentSession()
  const q = useQueue()
  const c = useQueueCounts()
  const ai = useAiPlans()
  // The user's own choice (or the remembered one); validated on every render.
  const [chosen, setChosen] = useState<string | null>(loadRememberedPlan)
  const [batch, setBatch] = useState(newBatchLabel)
  // Explicit per page visit: never pre-checked, never implied by AI being enabled.
  const [externalTransfer, setExternalTransfer] = useState(false)
  const [writebackOptOut, setWritebackOptOut] = useState(false)
  const [switched, setSwitched] = useState<{ from: string; to: string; reason: string } | null>(null)
  const [drag, setDrag] = useState(false)
  const files = useRef<HTMLInputElement>(null)
  const folder = useRef<HTMLInputElement>(null)
  const batchOk = batch === '' || BATCH_RE.test(batch)

  const choice = resolvePlan(ai.options, ai.status?.default_plan, chosen)
  const plan = choice.plan
  // The remembered plan can no longer run (the server said so): switch to the
  // effective default once and say so. While the status is merely unknown
  // the preference is kept and a storage plan is used meanwhile.
  if (ai.state === 'known' && choice.replaced && plan) {
    setChosen(plan)
    setSwitched({ from: choice.replaced.from, to: plan, reason: choice.replaced.reason })
  }
  useEffect(() => {
    if (!switched) return
    rememberPlan(switched.to)
    toast(`Plan ${switched.from} is no longer available (${switched.reason}). Using ${switched.to}.`, 'warn')
  }, [switched])

  const aiPlan = plan !== null && isAiPlan(ai.options, plan)
  const choosePlan = (v: string) => {
    if (planBlockReason(ai.options, v) !== null) return
    setChosen(v)
    setSwitched(null)
    rememberPlan(v)
  }
  const canAdd = batchOk && plan !== null
  const add = (list: FileList | File[] | null) => {
    if (!list || !batchOk || plan === null) return
    const meta: ItemMeta = { plan, batch, externalTransfer, writebackOptOut }
    const n = uploadRunner.addFiles(Array.from(list), meta)
    if (n) toast(`${n} file${n === 1 ? '' : 's'} added to the queue`, 'info')
  }
  const onDrop = (e: DragEvent) => {
    e.preventDefault()
    setDrag(false)
    add(e.dataTransfer.files)
  }

  if (!session.features.uploads) {
    return (
      <section className="page">
        <h1>Upload</h1>
        <EmptyState title="Uploads are disabled on this server" icon="ban" />
      </section>
    )
  }

  return (
    <section className="page upload-page" aria-labelledby="up-h">
      <div className="page-head">
        <h1 id="up-h">Upload</h1>
        <p className="muted small num" aria-live="polite">
          {c.transferring} sending · {c.waiting} waiting · {c.processing} processing · {c.done} done · {c.problems} need attention
        </p>
      </div>

      <div className="upload-grid">
        <div
          className={drag ? 'dropzone is-drag' : 'dropzone'}
          onDragOver={(e) => {
            e.preventDefault()
            setDrag(true)
          }}
          onDragLeave={() => setDrag(false)}
          onDrop={onDrop}
        >
          <Icon name="upload" size={28} />
          <p>Drop PNG or JPEG files here, up to 16 MiB each. You can keep adding while files are sending.</p>
          <div className="row-actions">
            <Button variant="primary" icon="file" onClick={() => files.current?.click()} disabled={!canAdd}>
              Choose files
            </Button>
            <Button icon="library" onClick={() => folder.current?.click()} disabled={!canAdd}>
              Choose folder
            </Button>
          </div>
          <input
            ref={files}
            data-testid="file-input"
            type="file"
            multiple
            accept="image/png,image/jpeg"
            className="sr-only"
            tabIndex={-1}
            aria-hidden="true"
            onChange={(e) => {
              add(e.target.files)
              e.target.value = ''
            }}
          />
          <input
            ref={(el) => {
              folder.current = el
              el?.setAttribute('webkitdirectory', '')
            }}
            type="file"
            multiple
            className="sr-only"
            tabIndex={-1}
            aria-hidden="true"
            onChange={(e) => {
              add(e.target.files)
              e.target.value = ''
            }}
          />
          <p className="muted small">Files are not opened or previewed in the browser. A preview appears after the server checked and stored the image.</p>
        </div>

        <form className="meta-form" aria-labelledby="meta-h" onSubmit={(e) => e.preventDefault()}>
          <h2 id="meta-h" className="h-sub">
            For files added next
          </h2>
          <Select label="Processing plan" value={plan ?? ''} onChange={(e) => choosePlan(e.target.value)} options={selectOptions(ai.options)} disabled={plan === null} />
          {plan === null && (
            <p className="small qheld" role="alert">
              No upload plan can run on this server right now, so files cannot be added.
            </p>
          )}
          {switched && (
            <p className="small qheld" role="status" data-testid="plan-switched">
              Your previous plan <span className="mono">{switched.from}</span> is no longer available ({switched.reason}). Now using <span className="mono">{switched.to}</span>.
            </p>
          )}
          {!switched && ai.state !== 'known' && choice.replaced && plan && (
            <p className="small muted" role="status">
              Your previous plan <span className="mono">{choice.replaced.from}</span> cannot be confirmed yet; <span className="mono">{plan}</span> is used meanwhile.
            </p>
          )}
          <UnavailablePlans ai={ai} />
          <TextField
            label="Batch label"
            value={batch}
            onChange={(e) => setBatch(e.target.value)}
            error={batchOk ? null : 'Letters, digits, . _ - (max 64), starting with a letter or digit.'}
            hint="Lets you find these uploads later by batch."
            spellCheck={false}
          />
          <label className="check">
            <input type="checkbox" checked={externalTransfer} onChange={(e) => setExternalTransfer(e.target.checked)} />
            <span>Approve sending these images to the configured external AI provider</span>
          </label>
          <label className="check">
            <input type="checkbox" checked={writebackOptOut} onChange={(e) => setWritebackOptOut(e.target.checked)} />
            <span>Do not write back tags for these uploads</span>
          </label>
          {!externalTransfer && aiPlan && (
            <p className="small muted">Without approval, AI steps that need an external provider are not sent and are shown as “not sent”.</p>
          )}
          {!aiPlan && plan !== null && <p className="small muted">The selected plan runs no AI step and sends nothing to an AI provider; the approval only matters for AI plans.</p>}
          <div className="subpanel small">
            <strong>Tags, rating and source</strong>
            <p className="muted">
              Not accepted by the upload API (it refuses them). Add them on the post after it is stored, where edits are enabled.
            </p>
          </div>
        </form>
      </div>

      <div className="queue-toolbar" role="toolbar" aria-label="Queue controls">
        {q.paused ? (
          <Button icon="play" onClick={() => uploadRunner.dispatch({ type: 'resume' })}>
            Resume
          </Button>
        ) : (
          <Button icon="pause" onClick={() => uploadRunner.dispatch({ type: 'pause' })}>
            Pause
          </Button>
        )}
        <Select
          label="At the same time"
          className="inline"
          value={String(q.concurrency)}
          onChange={(e) => uploadRunner.dispatch({ type: 'concurrency', n: Number(e.target.value) })}
          options={[1, 2, 3, 4].map((n) => ({ value: String(n), label: String(n) }))}
        />
        <Button icon="trash" onClick={() => uploadRunner.clearCompleted()} disabled={q.items.length === 0}>
          Clear completed
        </Button>
        {q.paused && <StatusBadge tone="warn" icon="pause" label="Paused: no new transfers start" />}
      </div>
      <p className="muted small">Clear completed removes these rows from this browser only. It never deletes uploads, jobs or images.</p>

      {q.items.length === 0 ? (
        <EmptyState title="The queue is empty" icon="queue">
          Add files to start. Accepted uploads keep processing on the server even if you close this page.
        </EmptyState>
      ) : (
        <ol className="queue" aria-label="Upload queue">
          {q.items.map((it) => (
            <QueueRow key={it.id} it={it} plans={ai.options} />
          ))}
        </ol>
      )}

      <ReceiptLookup />
    </section>
  )
}

function QueueRow({ it, plans }: { it: QueueItem; plans: readonly PlanOption[] }) {
  const [err, setErr] = useState<ApiError | null>(null)
  const editable = it.phase === 'waiting' || it.phase === 'hashing'
  // Not sent with a plan the server cannot run: held until changed or available.
  const held = editable ? planBlockReason(plans, it.plan) : null
  const pb = phaseBadge(it, held)
  const refused = it.phase === 'rejected' && it.error?.code === PLAN_UNAVAILABLE
  const others = selectablePlans(plans).filter((o) => o.version !== it.plan)
  const jobDone = it.server && ['succeeded', 'failed', 'canceled', 'superseded'].includes(it.server.jobState)
  return (
    <li className="qrow" data-phase={it.phase} aria-label={it.name}>
      <ItemPreview it={it} />
      <div className="qmain">
        <div className="qtitle">
          <span className="qname" title={it.relPath ?? it.name}>
            {it.relPath ?? it.name}
          </span>
          <StatusBadge tone={pb.tone} label={pb.label} />
        </div>
        <TransferBar it={it} />
        <ServerStates it={it} />
        {held && (
          <p className="qheld small" role="status" data-testid="plan-held">
            Not sent: plan <span className="mono">{it.plan}</span> is unavailable ({held}). Choose another plan under “Settings for this file”, or remove the file.
          </p>
        )}
        {refused && it.error && (
          <div className="qheld small" role="alert" data-testid="plan-refused">
            <p>
              The server cannot run plan <span className="mono">{it.plan}</span>: {it.error.message} <span className="mono muted">({it.error.code})</span>
              {it.error.requestId && <span className="muted mono"> · request {it.error.requestId}</span>}
            </p>
            <p className="muted">Nothing was stored and the file itself was not rejected.</p>
            {uploadRunner.hasFile(it.id) && others.length > 0 ? (
              <Select
                label="Send with an available plan"
                value=""
                onChange={(e) => e.target.value && uploadRunner.replan(it.id, e.target.value)}
                options={[{ value: '', label: 'Choose a plan…' }, ...others.map((o) => ({ value: o.version, label: o.label }))]}
              />
            ) : (
              <p className="muted">Add the file again with an available plan.</p>
            )}
          </div>
        )}
        {it.error && !refused && (
          <p className="qerr small" role="alert">
            <span className="mono">{it.error.code}</span> {it.error.message}
            {it.error.requestId && <span className="muted mono"> · request {it.error.requestId}</span>}
          </p>
        )}
        {it.phase === 'duplicate' && <p className="small muted">The same file with the same plan is already in the queue; it is sent once.</p>}
        {it.phase === 'interrupted' && (
          <p className="small muted">The page was reloaded before this file was accepted. Add the file again to send it; nothing was stored for it.</p>
        )}
        {it.replayed && it.phase === 'accepted' && <p className="small muted">The server already had this upload; the existing job is shown. Nothing was sent twice.</p>}
        <p className="small muted num">
          {formatBytes(it.size)} · <span className="mono">{it.plan}</span>
          {it.batch && (
            <>
              {' '}
              · batch <span className="mono">{it.batch}</span>
            </>
          )}
          {it.externalTransfer ? ' · external AI approved' : ''}
          {it.writebackOptOut ? ' · no tag writeback' : ''}
          {it.jobId && (
            <>
              {' '}
              · job <span className="mono">{shortId(it.jobId)}</span>
            </>
          )}{' '}
          <PostLink it={it} />
        </p>
        {editable && (
          <details className="qmeta" open={held ? true : undefined}>
            <summary className="small">Settings for this file</summary>
            <Select
              label="Plan"
              value={it.plan}
              onChange={(e) => {
                if (planBlockReason(plans, e.target.value) === null) uploadRunner.dispatch({ type: 'setMeta', id: it.id, meta: { plan: e.target.value } })
              }}
              options={selectOptions(plans, it.plan)}
            />
            <label className="check">
              <input
                type="checkbox"
                checked={it.externalTransfer}
                onChange={(e) => uploadRunner.dispatch({ type: 'setMeta', id: it.id, meta: { externalTransfer: e.target.checked } })}
              />
              <span>Approve external AI transfer</span>
            </label>
            <label className="check">
              <input type="checkbox" checked={it.writebackOptOut === true} disabled={it.attempts > 0}
                onChange={(e) => uploadRunner.dispatch({ type: 'setMeta', id: it.id, meta: { writebackOptOut: e.target.checked } })} />
              <span>Do not write back tags for this upload</span>
            </label>
          </details>
        )}
        {err && <ErrorState compact error={err} title="Action failed" />}
      </div>
      <div className="qactions">
        {(it.phase === 'hashing' || it.phase === 'waiting' || it.phase === 'transferring' || it.phase === 'checking') && (
          <Button icon="x" onClick={() => uploadRunner.cancel(it.id)} aria-label={`Cancel ${it.name}`}>
            Cancel
          </Button>
        )}
        {(it.phase === 'failed' || (it.phase === 'interrupted' && it.key)) && (
          <Button icon="retry" onClick={() => uploadRunner.retry(it.id)} aria-label={`${it.phase === 'interrupted' ? 'Check receipt for' : 'Retry'} ${it.name}`}>
            {it.phase === 'interrupted' ? 'Check receipt' : 'Retry'}
          </Button>
        )}
        {it.phase === 'accepted' && it.server?.jobState === 'failed' && (
          <Button icon="retry" onClick={() => void uploadRunner.retryJob(it.id).then(setErr)} aria-label={`Retry processing of ${it.name}`}>
            Retry processing
          </Button>
        )}
        {it.phase === 'accepted' && !jobDone && (
          <Button icon="x" onClick={() => void uploadRunner.cancelJob(it.id).then(setErr)} aria-label={`Cancel job of ${it.name}`}>
            Cancel job
          </Button>
        )}
        {it.phase !== 'transferring' && it.phase !== 'checking' && (
          <Button variant="ghost" icon="trash" onClick={() => uploadRunner.remove(it.id)} aria-label={`Remove ${it.name} from the list`}>
            Remove
          </Button>
        )}
      </div>
    </li>
  )
}

function ReceiptLookup() {
  const [key, setKey] = useState('')
  const [busy, setBusy] = useState(false)
  const [res, setRes] = useState<UploadReceipt[] | null>(null)
  const [err, setErr] = useState<ApiError | null>(null)
  const look = async () => {
    setBusy(true)
    setErr(null)
    setRes(null)
    try {
      const r = await api.get<UploadReceiptList>('/v1/uploads', { query: { idempotency_key: key.trim(), limit: 1 } })
      setRes(r.receipts)
    } catch (e) {
      setErr(toApiError(e))
    } finally {
      setBusy(false)
    }
  }
  return (
    <section className="subpanel" aria-labelledby="rc-h">
      <h2 id="rc-h" className="h-sub">
        Find an upload by its key
      </h2>
      <p className="muted small">
        If a response was lost, look up the Idempotency-Key before uploading again. An empty result means nothing was accepted under that key.
      </p>
      <form
        className="toolbar"
        onSubmit={(e) => {
          e.preventDefault()
          if (key.trim()) void look()
        }}
      >
        <TextField label="Idempotency-Key" className="inline grow" value={key} maxLength={128} onChange={(e) => setKey(e.target.value)} spellCheck={false} />
        <Button type="submit" icon="search" disabled={busy || !key.trim()}>
          Look up
        </Button>
      </form>
      {err && <ErrorState compact error={err} title="Lookup failed" />}
      {res && res.length === 0 && <p role="status">Nothing was accepted under this key. It is safe to upload again with it.</p>}
      {res && res[0] && (
        <dl className="kv" role="status">
          <dt>Job</dt>
          <dd className="mono">{res[0].job_id}</dd>
          <dt>State</dt>
          <dd>
            <StateBadge state={res[0].state} />
          </dd>
          <dt>Storage</dt>
          <dd>{res[0].storage_state ?? '—'}</dd>
          <dt>Plan</dt>
          <dd className="mono">{res[0].plan_version}</dd>
          <dt>Batch</dt>
          <dd className="mono">{res[0].batch ?? '—'}</dd>
          <dt>Accepted</dt>
          <dd className="num">{formatTime(res[0].created_at)}</dd>
        </dl>
      )}
    </section>
  )
}
