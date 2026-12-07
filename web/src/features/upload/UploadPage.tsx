// Upload page: add files or a folder (also while transferring), shared and
// per-item metadata, bounded concurrency, pause, per-item cancel/retry,
// receipt lookup and the full queue.
import { useRef, useState, type DragEvent } from 'react'
import { api } from '../../core/api/client'
import { toApiError, type ApiError } from '../../core/api/errors'
import type { UploadPlan, UploadReceipt, UploadReceiptList } from '../../core/api/types'
import { useCurrentSession } from '../../core/auth/session'
import { formatBytes, formatTime, shortId } from '../../core/format'
import { Button, EmptyState, ErrorState, Icon, Select, StateBadge, StatusBadge, TextField, toast } from '../../core/ui'
import { useQueue, useQueueCounts } from './hooks'
import { ItemPreview, phaseBadge, PostLink, ServerStates, TransferBar } from './ItemStatus'
import { BATCH_RE, newBatchLabel, type ItemMeta, type QueueItem } from './queue'
import { uploadRunner } from './runner'

export const PLANS: ReadonlyArray<{ value: UploadPlan; label: string }> = [
  { value: 'p2-semantic-v3', label: 'Store + full analysis (p2-semantic-v3)' },
  { value: 'p2-semantic-v2', label: 'Store + analysis (p2-semantic-v2)' },
  { value: 'p1-storage-v2', label: 'Store + source metadata, no AI (p1-storage-v2)' },
  { value: 'p1-storage-v1', label: 'Store only (p1-storage-v1)' },
]

const META_KEY = 'booeluo.upload.meta'

function loadMeta(): ItemMeta {
  try {
    const m = JSON.parse(localStorage.getItem(META_KEY) ?? '{}') as Partial<ItemMeta>
    return {
      plan: PLANS.some((p) => p.value === m.plan) ? (m.plan as UploadPlan) : 'p2-semantic-v3',
      batch: newBatchLabel(),
      externalTransfer: m.externalTransfer === true,
    }
  } catch {
    return { plan: 'p2-semantic-v3', batch: newBatchLabel(), externalTransfer: false }
  }
}

export function UploadPage() {
  const session = useCurrentSession()
  const q = useQueue()
  const c = useQueueCounts()
  const [meta, setMeta] = useState<ItemMeta>(loadMeta)
  const [drag, setDrag] = useState(false)
  const files = useRef<HTMLInputElement>(null)
  const folder = useRef<HTMLInputElement>(null)
  const batchOk = meta.batch === '' || BATCH_RE.test(meta.batch)

  const updateMeta = (m: Partial<ItemMeta>) => {
    const n = { ...meta, ...m }
    setMeta(n)
    localStorage.setItem(META_KEY, JSON.stringify({ plan: n.plan, externalTransfer: n.externalTransfer }))
  }
  const add = (list: FileList | File[] | null) => {
    if (!list || !batchOk) return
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
            <Button variant="primary" icon="file" onClick={() => files.current?.click()} disabled={!batchOk}>
              Choose files
            </Button>
            <Button icon="library" onClick={() => folder.current?.click()} disabled={!batchOk}>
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
          <Select label="Processing plan" value={meta.plan} onChange={(e) => updateMeta({ plan: e.target.value as UploadPlan })} options={PLANS} />
          <TextField
            label="Batch label"
            value={meta.batch}
            onChange={(e) => updateMeta({ batch: e.target.value })}
            error={batchOk ? null : 'Letters, digits, . _ - (max 64), starting with a letter or digit.'}
            hint="Lets you find these uploads later by batch."
            spellCheck={false}
          />
          <label className="check">
            <input type="checkbox" checked={meta.externalTransfer} onChange={(e) => updateMeta({ externalTransfer: e.target.checked })} />
            <span>Approve sending these images to the configured external AI provider</span>
          </label>
          {!meta.externalTransfer && meta.plan.startsWith('p2') && (
            <p className="small muted">Without approval, AI steps that need an external provider are not sent and are shown as “not sent”.</p>
          )}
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
            <QueueRow key={it.id} it={it} />
          ))}
        </ol>
      )}

      <ReceiptLookup />
    </section>
  )
}

function QueueRow({ it }: { it: QueueItem }) {
  const pb = phaseBadge(it)
  const [err, setErr] = useState<ApiError | null>(null)
  const editable = it.phase === 'waiting' || it.phase === 'hashing'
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
        {it.error && (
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
          {it.jobId && (
            <>
              {' '}
              · job <span className="mono">{shortId(it.jobId)}</span>
            </>
          )}{' '}
          <PostLink it={it} />
        </p>
        {editable && (
          <details className="qmeta">
            <summary className="small">Settings for this file</summary>
            <Select
              label="Plan"
              value={it.plan}
              onChange={(e) => uploadRunner.dispatch({ type: 'setMeta', id: it.id, meta: { plan: e.target.value as UploadPlan } })}
              options={PLANS}
            />
            <label className="check">
              <input
                type="checkbox"
                checked={it.externalTransfer}
                onChange={(e) => uploadRunner.dispatch({ type: 'setMeta', id: it.id, meta: { externalTransfer: e.target.checked } })}
              />
              <span>Approve external AI transfer</span>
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
