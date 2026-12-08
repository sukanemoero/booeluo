// Writeback (admin): one durable automatic-add switch, plus audit diagnostics.
import { useState } from 'react'
import { Link } from 'react-router'
import type { WritebackIncident, WritebackProposal } from '../../core/api/types'
import { formatTime, shortId } from '../../core/format'
import { Button, CursorPager, Dialog, Drawer, EmptyState, ErrorState, Select, Spinner, StateBadge, StatusBadge, Table, TextField, toast, type Column } from '../../core/ui'
import { useIncidents, useProposalDecision, useProposals, useResolveIncident, useWritebackPlan, useWritebackSettings, useWritebackStatus, type WritebackStatus } from './api'
import { AdminOnly, ProcessingPage } from './Nav'

const STATES = ['proposed', 'approved', 'sending', 'ambiguous', 'applied', 'rejected', 'superseded', 'stale', 'failed', 'blocked']

function ModePanel({ st }: { st: WritebackStatus }) {
  const settings = useWritebackSettings()
  const state = st.effective_state ?? (st.mode === 'off' ? 'disabled' : 'checking')
  return (
    <div className="panel" data-writeback-mode={st.mode}>
      <div className="panel-head">
        <h2>Automatic tag writeback</h2>
        <StatusBadge tone={state === 'blocked' ? 'warn' : 'info'} label={state} />
      </div>
      <label className="check">
        <input type="checkbox" checked={settings.isPending ? settings.variables ?? false : st.enabled === true}
          disabled={settings.isPending || st.enabled === undefined} onChange={(e) => settings.mutate(e.target.checked)} />
        <span>Automatically append accepted tags</span>
      </label>
      <p className="small muted">Additive only (OR). Existing tags are preserved; no approval required. Disabling skips unsent work; in-flight attempts are reconciled.</p>
      {st.blocked_reason && <p className="small">Safety status: {st.blocked_reason}</p>}
      {settings.isError && <ErrorState compact title="Setting update failed" error={settings.error} />}
      <dl className="kv">
        <dt>Mode</dt>
        <dd className="mono">{st.mode ?? 'unknown'}</dd>
        <dt>Sending</dt>
        <dd>{st.sending_allowed ? 'allowed' : 'not allowed'}</dd>
        <dt>Settings revision</dt>
        <dd>{st.revision ?? '—'}</dd>
        <dt>Requests</dt>
        <dd>{Object.entries(st.requests_by_state ?? {}).map(([k, v]) => `${k}: ${v}`).join(', ') || '—'}</dd>
        <dt>Booru</dt>
        <dd className="mono">{st.booru_instance ?? '—'}</dd>
        <dt>Guard capability</dt>
        <dd>{st.capability ? <span className="mono">{JSON.stringify(st.capability)}</span> : 'not verified'}</dd>
        <dt>Needs verified CAS</dt>
        <dd>{st.requires_verified_cas ? 'yes' : 'no'}</dd>
        <dt>Open incidents</dt>
        <dd className="num">{st.open_incidents ?? 0}</dd>
        <dt>Suppressions</dt>
        <dd className="num">{st.suppressions ?? 0}</dd>
        <dt>Proposals</dt>
        <dd>
          {Object.keys(st.proposals_by_state ?? {}).length === 0
            ? 'none'
            : Object.entries(st.proposals_by_state ?? {})
                .map(([k, v]) => `${v} ${k}`)
                .join(', ')}
        </dd>
      </dl>
      {st.policy && (
        <details>
          <summary className="small">Policy</summary>
          <pre className="code">{JSON.stringify(st.policy, null, 2)}</pre>
        </details>
      )}
    </div>
  )
}

function PlanPanel({ off }: { off: boolean }) {
  const [asset, setAsset] = useState('')
  const plan = useWritebackPlan()
  const ok = /^[0-9a-f-]{36}$/i.test(asset)
  const out = plan.data as { mode?: string; persisted?: boolean; planned?: unknown[]; skipped?: { domain: string; tag: string; reason: string }[] } | undefined
  return (
    <form
      className="panel"
      onSubmit={(e) => {
        e.preventDefault()
        if (ok) plan.mutate(asset.toLowerCase())
      }}
    >
      <h2>Preview one asset</h2>
      <p className="small muted">
        Previews eligible tags for diagnostics only. No proposal is authorized or sent.
        {off && ' Automatic writeback is disabled.'}
      </p>
      <div className="form-row">
        <TextField label="Asset ID" value={asset} onChange={(e) => setAsset(e.target.value.trim())} className="grow" />
        <Button type="submit" disabled={!ok || plan.isPending}>
          Plan
        </Button>
      </div>
      {plan.isError && <ErrorState compact title="Planning refused" error={plan.error} />}
      {out && (
        <div className="stack">
          <p>
            Mode <span className="mono">{out.mode}</span> · {out.persisted ? 'persisted as proposals' : 'not persisted (dry run)'} · {out.planned?.length ?? 0} planned · {out.skipped?.length ?? 0} skipped
          </p>
          {out.skipped && out.skipped.length > 0 && (
            <ul className="rows small">
              {out.skipped.map((s, i) => (
                <li key={i}>
                  <span className="mono">
                    {s.domain}:{s.tag}
                  </span>{' '}
                  — {s.reason}
                </li>
              ))}
            </ul>
          )}
          <details>
            <summary className="small">Plan response</summary>
            <pre className="code">{JSON.stringify(out, null, 2)}</pre>
          </details>
        </div>
      )}
    </form>
  )
}

function ProposalDrawer({ p, onClose }: { p: WritebackProposal | null; onClose: () => void }) {
  const [note, setNote] = useState('')
  const d = useProposalDecision()
  return (
    <Drawer
      open={!!p}
      onClose={onClose}
      title="Proposal"
      footer={
        (p?.state === 'proposed' || p?.state === 'approved') ? (
          <>
            <Button variant="danger" disabled={d.isPending} onClick={() => p.id && d.mutate({ id: p.id, approve: false, note }, { onSuccess: () => (toast('Rejected; an add becomes a suppression for this post.'), onClose()) })}>
              Reject
            </Button>

          </>
        ) : undefined
      }
    >
      {p && (
        <>
          <dl className="kv">
            <dt>Tag</dt>
            <dd className="mono">
              {p.op} {p.domain}:{p.tag}
            </dd>
            <dt>State</dt>
            <dd>
              <StateBadge state={p.state === 'applied' ? 'succeeded' : p.state ?? 'pending'} label={p.state} />
            </dd>
            <dt>Post</dt>
            <dd>
              {p.post_id ? <Link to={`/posts/${p.post_id}`}>#{p.post_id}</Link> : '—'} <span className="muted mono">{p.booru_instance}</span>
            </dd>
            <dt>Asset</dt>
            <dd className="mono">
              {shortId(p.asset_id)} rev {p.asset_revision} gen {p.asset_generation}
            </dd>
            <dt>Policy</dt>
            <dd className="mono">{p.policy_version}</dd>
            <dt>Expected tags</dt>
            <dd className="mono break">{(p.expected_tags ?? []).join(' ') || '—'}</dd>
            <dt>Attempts</dt>
            <dd className="num">{p.attempt ?? 0}</dd>
            {p.error_code && (
              <>
                <dt>Error</dt>
                <dd className="mono">{p.error_code}</dd>
              </>
            )}
            <dt>Decided</dt>
            <dd>{p.decided_at ? `${p.decided_by} ${formatTime(p.decided_at)}` : '—'}</dd>
            <dt>Applied</dt>
            <dd>{p.applied_at ? formatTime(p.applied_at) : '—'}</dd>
            <dt>Created</dt>
            <dd className="num">{formatTime(p.created_at)}</dd>
          </dl>
          {(p.state === 'proposed' || p.state === 'approved') && <TextField label="Note (optional)" value={note} maxLength={512} onChange={(e) => setNote(e.target.value)} />}
          {d.isError && <ErrorState compact error={d.error} />}
        </>
      )}
    </Drawer>
  )
}

function Proposals() {
  const [state, setState] = useState('')
  const [afters, setAfters] = useState<string[]>([])
  const [sel, setSel] = useState<WritebackProposal | null>(null)
  const q = useProposals({ state, after: afters[afters.length - 1] ?? '' })
  const columns: Column<WritebackProposal>[] = [
    { id: 'tag', header: 'Tag', rowHeader: true, cell: (p) => <button type="button" className="linkish mono" onClick={() => setSel(p)}>{`${p.op === 'remove' ? '−' : '+'}${p.domain}:${p.tag}`}</button>, sortValue: (p) => p.tag },
    { id: 'state', header: 'State', cell: (p) => <StateBadge state={p.state === 'applied' ? 'succeeded' : p.state ?? 'pending'} label={p.state} />, sortValue: (p) => p.state },
    { id: 'post', header: 'Post', numeric: true, cell: (p) => p.post_id ?? '—', sortValue: (p) => p.post_id },
    { id: 'attempt', header: 'Attempts', numeric: true, cell: (p) => p.attempt ?? 0, sortValue: (p) => p.attempt },
    { id: 'updated', header: 'Updated', cell: (p) => <span className="num">{formatTime(p.updated_at)}</span>, sortValue: (p) => p.updated_at },
  ]
  return (
    <div className="panel">
      <div className="panel-head">
        <h2>Proposals (intent ledger)</h2>
        <Select
          label="State"
          value={state}
          onChange={(e) => {
            setState(e.target.value)
            setAfters([])
          }}
          options={[{ value: '', label: 'Any' }, ...STATES.map((s) => ({ value: s, label: s }))]}
        />
      </div>
      {q.isPending ? (
        <Spinner />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : (
        <>
          <Table caption="Writeback proposals" rows={q.data.items ?? []} columns={columns} rowKey={(p) => p.id ?? ''} sortNote="sorting applies to this page" empty="No proposals." />
          <CursorPager
            label="Proposal pages"
            index={afters.length}
            hasNext={!!q.data.next_after}
            onPrev={() => setAfters((a) => a.slice(0, -1))}
            onNext={() => q.data.next_after && setAfters((a) => [...a, q.data.next_after as string])}
          />
        </>
      )}
      <ProposalDrawer key={sel?.id} p={sel} onClose={() => setSel(null)} />
    </div>
  )
}

function Incidents() {
  const [open, setOpen] = useState(true)
  const [sel, setSel] = useState<WritebackIncident | null>(null)
  const [note, setNote] = useState('')
  const q = useIncidents(open)
  const r = useResolveIncident()
  return (
    <div className="panel">
      <div className="panel-head">
        <h2>Incidents</h2>
        <Select
          label="Show"
          value={open ? 'open' : 'all'}
          onChange={(e) => setOpen(e.target.value === 'open')}
          options={[
            { value: 'open', label: 'Open' },
            { value: 'all', label: 'All' },
          ]}
        />
      </div>
      <p className="small muted">An open incident (possible lost update) freezes edits of its post. Lost tags are restored by the owner, never automatically.</p>
      {q.isPending ? (
        <Spinner />
      ) : q.isError ? (
        <ErrorState error={q.error} />
      ) : (q.data.items ?? []).length === 0 ? (
        <p className="muted">No {open ? 'open ' : ''}incidents.</p>
      ) : (
        <ul className="rows">
          {(q.data.items ?? []).map((i) => (
            <li key={i.id} className="row">
              <StateBadge state={i.state === 'open' ? 'failed' : 'succeeded'} label={i.state} />
              <span className="mono">{i.kind}</span>
              <span>post #{i.post_id}</span>
              <span className="mono small">{(i.tags ?? []).join(' ')}</span>
              <span className="num small muted">{formatTime(i.created_at)}</span>
              {i.state === 'open' && <Button onClick={() => setSel(i)}>Resolve…</Button>}
            </li>
          ))}
        </ul>
      )}
      <Dialog
        open={!!sel}
        onClose={() => setSel(null)}
        title="Resolve incident"
        footer={
          <Button variant="primary" disabled={r.isPending} onClick={() => sel?.id && r.mutate({ id: sel.id, note }, { onSuccess: () => (toast('Resolved; the post is unfrozen.'), setSel(null)) })}>
            Resolve
          </Button>
        }
      >
        <p>Resolving unfreezes the post. It does not restore tags.</p>
        <TextField label="Note" value={note} maxLength={512} onChange={(e) => setNote(e.target.value)} />
        {r.isError && <ErrorState compact error={r.error} />}
      </Dialog>
    </div>
  )
}

export function WritebackPage() {
  return (
    <ProcessingPage title="Writeback">
      <AdminOnly what="Writeback">
        <WritebackBody />
      </AdminOnly>
    </ProcessingPage>
  )
}

function WritebackBody() {
  const st = useWritebackStatus()
  if (st.isPending) return <Spinner />
  if (st.isError) return <ErrorState title="Writeback status unavailable" error={st.error} onRetry={() => void st.refetch()} />
  return (
    <div className="stack">
      <div className="cols">
        <ModePanel st={st.data} />
        <details className="panel"><summary>Advanced preview</summary><PlanPanel off={st.data.enabled === false} /></details>
      </div>
      <Proposals />
      <Incidents />
      <EmptyState title="Automatic processing" icon="info">
        The metadata worker processes authorized requests when the safety guard is verified. The ledger and incidents remain available for inspection.
      </EmptyState>
    </div>
  )
}
