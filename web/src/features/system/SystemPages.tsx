// System (admin): health and workers, AI status (capabilities, plans and
// budget; no secrets), providers (redacted) with usage,
// messaging per backend, storage capacity and integrity, recent events,
// the effective configuration the API exposes, and settings. A client
// session is refused before any admin request is sent (settings excepted).
import { useState, type ReactNode } from 'react'
import { Link, NavLink } from 'react-router'
import { blockedCodeInfo, budgetTone, planLabel } from '../../core/ai/status'
import { useAiStatus } from '../../core/ai/useAiStatus'
import { isAdmin, useCurrentSession } from '../../core/auth/session'
import { formatBytes, formatCount, formatTime, shortId } from '../../core/format'
import { setTheme, useTheme, type ThemePref } from '../../core/shell/theme'
import { EmptyState, ErrorState, Select, Spinner, StatusBadge, Table, UsageCells, UsageTable, type Column } from '../../core/ui'
import type { AIBudgetAccount, AICapability, Instance } from '../../core/api/types'
import { failureHelp } from '../../core/jobs/failureHelp'
import { usd } from '../../core/usage'
import { useBooruCaps, useEvents, useHealth, useLifecycle, useMessaging, useProviders, useStorage, useWorkers, useWritebackMode } from './api'
import { instanceHealth, roleTone } from './health'
import { AIManagement } from './ai-management/Management'

const NAV = [
  { to: '/system', label: 'Health', end: true },
  { to: '/system/ai', label: 'AI' },
  { to: '/system/providers', label: 'Providers' },
  { to: '/system/messaging', label: 'Messaging' },
  { to: '/system/storage', label: 'Storage' },
  { to: '/system/events', label: 'Events' },
  { to: '/system/config', label: 'Configuration' },
  { to: '/system/settings', label: 'Settings' },
]

function SystemPage({ title, children, adminOnly = true }: { title: string; children: ReactNode; adminOnly?: boolean }) {
  const s = useCurrentSession()
  const admin = isAdmin(s)
  return (
    <section className="page" aria-labelledby="sys-h">
      <div className="page-head">
        <h1 id="sys-h">{title}</h1>
      </div>
      {admin && (
        <nav className="subnav" aria-label="System sections">
          {NAV.map((i) => (
            <NavLink key={i.to} to={i.to} end={i.end} className={({ isActive }) => (isActive ? 'active' : undefined)}>
              {i.label}
            </NavLink>
          ))}
        </nav>
      )}
      {adminOnly && !admin ? (
        <EmptyState title="Administrators only" icon="ban">
          System views are for administrators. Your session ({s.principal}, role {s.role}) cannot open them; the API answers 403. Your own <Link to="/system/settings">settings</Link> are available.
        </EmptyState>
      ) : (
        children
      )}
    </section>
  )
}

function Loading<T>({ q, children }: { q: { isPending: boolean; isError: boolean; error: unknown; data?: T; refetch: () => unknown }; children: (d: T) => ReactNode }) {
  if (q.isPending) return <Spinner />
  if (q.isError || q.data === undefined) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  return <>{children(q.data)}</>
}

function InstanceBadge({ i }: { i: Pick<Instance, 'stale' | 'status' | 'checks' | 'stale_after_ms'> }) {
  const h = instanceHealth(i)
  return <StatusBadge tone={h.tone} label={h.label} />
}

function HealthBody() {
  const h = useHealth()
  const w = useWorkers()
  return (
    <div className="stack">
      <Loading q={h}>
        {(d) => (
          <div className="panel">
            <div className="panel-head">
              <h2>Roles</h2>
              <span className="row">
                <StatusBadge tone={roleTone(d.status)} label={`overall ${d.status}`} />
                <span className="small muted num">{formatTime(d.generated_at)}</span>
              </span>
            </div>
            <p className="small muted">Stale means no heartbeat within the instance&apos;s own window (process gone, hung or cut off from PostgreSQL). Not ready means the instance is alive but a required check fails.</p>
            <table className="table compact">
              <caption className="sr-only">Roles and instances</caption>
              <thead>
                <tr>
                  <th scope="col">Role</th>
                  <th scope="col">Status</th>
                  <th scope="col" className="num">Ready</th>
                  <th scope="col" className="num">Not ready</th>
                  <th scope="col" className="num">Stale</th>
                  <th scope="col" className="num">Stopped</th>
                  <th scope="col">Instances</th>
                </tr>
              </thead>
              <tbody>
                {d.roles.map((r) => (
                  <tr key={r.role} data-role={r.role}>
                    <th scope="row" className="mono">
                      {r.role}
                    </th>
                    <td>
                      <StatusBadge tone={roleTone(r.status)} label={r.status} />
                    </td>
                    <td className="num">{r.ready_instances}</td>
                    <td className="num">{r.not_ready_instances}</td>
                    <td className="num">{r.stale_instances}</td>
                    <td className="num">{r.stopped_instances}</td>
                    <td>
                      <ul className="rows">
                        {r.instances.map((i) => (
                          <li key={i.instance_id} className="row small" data-instance-kind={instanceHealth(i).kind}>
                            <span className="mono">{i.label ?? shortId(i.instance_id)}</span>
                            <InstanceBadge i={i} />
                            <span className="muted num">seen {formatTime(i.last_seen_at)}</span>
                          </li>
                        ))}
                        {r.instances.length === 0 && <li className="muted small">no recorded instance</li>}
                        {r.truncated && <li className="small muted">more instances not listed</li>}
                      </ul>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            <p className="small">
              API process: <StatusBadge tone={d.api.status === 'ready' ? 'ok' : 'error'} label={d.api.status} />{' '}
              {d.api.checks.filter((c) => c.status !== 'ok').map((c) => `${c.name} ${c.code}`).join(', ')}
            </p>
          </div>
        )}
      </Loading>
      <Loading q={w}>
        {(d) => (
          <div className="panel">
            <h2>Workers and leases</h2>
            <Table
              compact
              caption="Worker instances from heartbeats"
              rows={d.workers}
              rowKey={(x) => x.instance_id}
              columns={[
                { id: 'role', header: 'Role', rowHeader: true, cell: (x) => <span className="mono">{x.role}</span>, sortValue: (x) => x.role },
                { id: 'id', header: 'Instance', cell: (x) => <span className="mono">{x.label ?? shortId(x.instance_id)}</span> },
                { id: 'h', header: 'Heartbeat', cell: (x) => <InstanceBadge i={x} />, sortValue: (x) => instanceHealth(x).kind },
                { id: 'act', header: 'Active steps', numeric: true, cell: (x) => x.active_steps, sortValue: (x) => x.active_steps },
                { id: 'lease', header: 'Lease expires', cell: (x) => (x.lease_expires_at ? formatTime(x.lease_expires_at) : '—') },
                { id: 'seen', header: 'Last seen', cell: (x) => <span className="num">{formatTime(x.last_seen_at)}</span>, sortValue: (x) => x.last_seen_at },
              ]}
            />
            {d.unattributed_leases.length > 0 && <p className="small">{d.unattributed_leases.length} lease owner(s) hold steps without a recorded instance.</p>}
          </div>
        )}
      </Loading>
    </div>
  )
}

export const HealthPage = () => (
  <SystemPage title="System">
    <HealthBody />
  </SystemPage>
)

function AIBody() {
  const q = useAiStatus()
  const capCols: Column<AICapability>[] = [
    { id: 'cap', header: 'Capability', rowHeader: true, cell: (c) => <span className="mono">{c.capability}</span>, sortValue: (c) => c.capability },
    { id: 'conf', header: 'Configured', cell: (c) => (c.configured ? 'yes' : 'no') },
    {
      id: 'ready',
      header: 'State',
      cell: (c) => {
        const b = blockedCodeInfo(c.ready ? '' : c.blocked_code || 'unknown')
        return <StatusBadge tone={b.tone} label={b.label} />
      },
      sortValue: (c) => (c.ready ? '' : c.blocked_code),
    },
    { id: 'profile', header: 'Profile', cell: (c) => <span className="mono break">{c.profile_id || '—'}</span> },
    { id: 'model', header: 'Model', cell: (c) => <span className="mono break">{c.model || '—'}</span> },
    { id: 'conn', header: 'Connection', cell: (c) => <span className="mono">{c.connection || '—'}</span> },
    {
      id: 'why',
      header: 'Blocked reason',
      cell: (c) =>
        c.ready ? (
          '—'
        ) : (
          <span className="break">
            {c.blocked_reason || blockedCodeInfo(c.blocked_code).explanation}
            {c.blocked_code && <span className="mono muted"> ({c.blocked_code})</span>}
          </span>
        ),
    },
  ]
  const budgetCols: Column<AIBudgetAccount>[] = [
    { id: 'acct', header: 'Account', rowHeader: true, cell: (a) => <span className="mono">{a.account}</span>, sortValue: (a) => a.account },
    { id: 'state', header: 'State', cell: (a) => <StatusBadge tone={budgetTone(a)} label={a.available ? (a.unknown_reservations > 0 ? 'available, unknown reservations' : 'available') : 'budget blocked'} /> },
    { id: 'cap', header: 'Cap', numeric: true, cell: (a) => usd(a.cap_usd), sortValue: (a) => Number(a.cap_usd) },
    { id: 'settled', header: 'Settled', numeric: true, cell: (a) => usd(a.settled_usd), sortValue: (a) => Number(a.settled_usd) },
    { id: 'reserved', header: 'Reserved', numeric: true, cell: (a) => usd(a.reserved_usd), sortValue: (a) => Number(a.reserved_usd) },
    { id: 'unresolved', header: 'Unresolved', numeric: true, cell: (a) => usd(a.unresolved_usd), sortValue: (a) => Number(a.unresolved_usd) },
    { id: 'remaining', header: 'Remaining', numeric: true, cell: (a) => usd(a.remaining_usd), sortValue: (a) => Number(a.remaining_usd) },
    { id: 'attempts', header: 'Attempts', numeric: true, cell: (a) => `${formatCount(a.attempts)} of ${formatCount(a.max_attempts)}`, sortValue: (a) => a.attempts },
    { id: 'open', header: 'Open reservations', numeric: true, cell: (a) => a.open_reservations, sortValue: (a) => a.open_reservations },
    {
      id: 'unknown',
      header: 'Unknown reservations',
      numeric: true,
      cell: (a) => (a.unknown_reservations ? <StatusBadge tone="warn" label={`${a.unknown_reservations}, not free`} /> : '0'),
      sortValue: (a) => a.unknown_reservations,
    },
    { id: 'why', header: 'Blocked reason', cell: (a) => (a.blocked_reason ? <span className="break">{a.blocked_reason}</span> : '—') },
  ]
  return (
    <Loading q={q}>
      {(d) => {
        const blocked = d.capabilities.filter((c) => !c.ready).map((c) => blockedCodeInfo(c.blocked_code || 'unknown'))
        const configProblem = blocked.some((b) => b.kind === 'provider_config')
        const budgetProblem = blocked.some((b) => b.kind === 'budget') || d.budget.some((a) => !a.available)
        const workerProblem = blocked.some((b) => b.kind === 'worker' || b.kind === 'unknown')
        const runnable = d.plans.filter((p) => p.available)
        const notRunnable = d.plans.filter((p) => !p.available)
        return (
          <div className="stack" data-ai-enabled={d.enabled}>
            <div className="panel">
              <div className="panel-head">
                <h2>AI</h2>
                <span className="row">
                  {!d.enabled ? (
                    <StatusBadge tone="neutral" label="AI disabled" />
                  ) : configProblem || budgetProblem || workerProblem ? (
                    <StatusBadge tone="warn" label="AI enabled, partly blocked" />
                  ) : (
                    <StatusBadge tone="ok" label="AI enabled" />
                  )}
                  <span className="small muted num">{formatTime(d.generated_at)}</span>
                </span>
              </div>
              {!d.enabled && (
                <p className="small muted">
                  AI is switched off on this server. This is a setting, not a fault: storage plans work, AI plans are refused. To enable it, configure managed AI (or the legacy provider file) and turn AI on in the
                  deployment settings.
                </p>
              )}
              {d.enabled && configProblem && (
                <p className="small" role="status">
                  <StatusBadge tone="error" label="provider configuration problem" /> A capability has no profile or its provider configuration is invalid. Review the managed configuration or legacy provider file and deployment settings.
                </p>
              )}
              {d.enabled && budgetProblem && (
                <p className="small" role="status">
                  <StatusBadge tone="warn" label="budget problem" /> A budget account refuses new paid requests. Raise its cap or resolve its open and unknown reservations.
                </p>
              )}
              {d.enabled && workerProblem && (
                <p className="small" role="status">
                  <StatusBadge tone="warn" label="worker unavailable" /> A configured capability has no ready worker. See Health.
                </p>
              )}
              <p className="small muted">No key, key file path, endpoint or header is shown here; the server does not send them.</p>
            </div>
            <div className="panel">
              <h2>Capabilities</h2>
              <Table compact caption="AI capabilities" rows={d.capabilities} columns={capCols} rowKey={(c) => c.capability} empty="The server reports no capabilities." />
            </div>
            <div className="panel">
              <h2>Budget accounts</h2>
              {d.budget.length === 0 ? (
                <p className="muted">{d.enabled ? 'No budget account is reported.' : 'None while AI is disabled.'}</p>
              ) : (
                <Table compact caption="AI budget accounts" rows={d.budget} columns={budgetCols} rowKey={(a) => a.account} />
              )}
              <p className="small muted">Remaining is the cap minus settled, reserved and unresolved amounts. Unknown reservations keep their amount held until an operator resolves them.</p>
            </div>
            <div className="cols">
              <div className="panel">
                <h2>Executable plans</h2>
                {runnable.length === 0 ? (
                  <p className="muted">No plan can run.</p>
                ) : (
                  <ul className="rows">
                    {runnable.map((p) => (
                      <li key={p.version} className="row" data-plan={p.version}>
                        <StatusBadge tone="ok" label={p.ai ? 'AI plan' : 'storage plan'} />
                        <span>{planLabel(p.version)}</span>
                        {p.version === d.default_plan && <span className="flag">default</span>}
                      </li>
                    ))}
                  </ul>
                )}
                {notRunnable.length > 0 && (
                  <>
                    <h3 className="h-sub">Cannot run now</h3>
                    <ul className="rows small">
                      {notRunnable.map((p) => (
                        <li key={p.version} data-plan={p.version}>
                          <span className="mono">{p.version}</span>: {p.reason || 'not available'}
                        </li>
                      ))}
                    </ul>
                  </>
                )}
              </div>
              <div className="panel">
                <h2>Search</h2>
                <dl className="kv">
                  <dt>Text queries</dt>
                  <dd>{d.search.text_query ? <StatusBadge tone="ok" label="available" /> : <StatusBadge tone="neutral" label="not configured" />}</dd>
                  <dt>Vector space</dt>
                  <dd className="mono break">{d.search.space_id || '—'}</dd>
                  <dt>Query profile</dt>
                  <dd className="mono break">{d.search.query_profile_id || '—'}</dd>
                  <dt>Rerank profile</dt>
                  <dd className="mono break">{d.search.rerank_profile_id || '—'}</dd>
                </dl>
              </div>
            </div>
          </div>
        )
      }}
    </Loading>
  )
}
export const AIPage = () => (
  <SystemPage title="AI">
    <AIManagement overview={<AIBody />} />
  </SystemPage>
)

function ProvidersBody() {
  const [win, setWin] = useState('24h')
  const q = useProviders(win)
  return (
    <div className="stack">
      <div className="toolbar">
        <Select label="Usage window" value={win} onChange={(e) => setWin(e.target.value)} options={['1h', '24h', '7d', '30d'].map((x) => ({ value: x, label: x }))} />
      </div>
      <Loading q={q}>
        {(d) => (
          <>
            <div className="panel">
              <div className="panel-head">
                <h2>Usage</h2>
                <StatusBadge tone={d.providers_enabled === false ? 'neutral' : 'ok'} label={d.providers_enabled === false ? 'providers disabled' : 'providers enabled'} />
              </div>
              <UsageCells u={d.totals} />
            </div>
            <UsageTable rows={d.profiles.map((p) => ({ id: p.id, capability: p.capability, model: p.model, usage: p.usage }))} />
            <div className="panel">
              <h2>Profiles (redacted)</h2>
              <ul className="rows">
                {d.profiles.map((p) => (
                  <li key={p.id}>
                    <details>
                      <summary>
                        <span className="mono">{p.id}</span> · {p.capability} · <span className="mono">{p.model ?? '—'}</span>
                      </summary>
                      <pre className="code">{JSON.stringify(p.config ?? {}, null, 2)}</pre>
                    </details>
                  </li>
                ))}
              </ul>
            </div>
          </>
        )}
      </Loading>
    </div>
  )
}
export const ProvidersPage = () => (
  <SystemPage title="Providers">
    <ProvidersBody />
  </SystemPage>
)

function MessagingBody() {
  const q = useMessaging()
  return (
    <Loading q={q}>
      {(d) => (
        <div className="cols">
          {d.backends.map((b) => (
            <div key={b.name} className="panel" data-backend={b.name}>
              <div className="panel-head">
                <h2 className="mono">{b.name}</h2>
                <StatusBadge
                  tone={b.broker.status === 'ok' ? 'ok' : b.broker.status === 'not_configured' ? 'neutral' : 'error'}
                  label={`broker ${b.broker.status.replace(/_/g, ' ')}${b.broker.error_code ? ` (${b.broker.error_code})` : ''}`}
                />
              </div>
              <h3 className="h-sub">Outbox</h3>
              <div className="stats">
                {(['pending', 'claimed', 'dead', 'published_last_hour'] as const).map((k) => (
                  <div className="stat" key={k}>
                    <span className="stat-v">{formatCount(b.outbox[k] ?? 0)}</span>
                    <span className="stat-k">{k.replace(/_/g, ' ')}</span>
                  </div>
                ))}
              </div>
              {b.outbox.oldest_pending_at && <p className="small">Oldest pending {formatTime(b.outbox.oldest_pending_at)}</p>}
              <h3 className="h-sub">Streams and consumers</h3>
              {(b.broker.streams ?? []).length === 0 ? (
                <p className="small muted">{b.broker.status === 'ok' ? 'No streams.' : 'Not available for this backend.'}</p>
              ) : (
                <ul className="rows small">
                  {(b.broker.streams ?? []).map((st) => (
                    <li key={st.name}>
                      <span className="mono">{st.name}</span> · {formatCount(st.messages)} msgs · {formatBytes(st.bytes)}
                      <ul className="rows">
                        {(st.consumers ?? []).map((c) => (
                          <li key={c.name} className="muted">
                            <span className="mono">{c.name}</span>: {c.num_pending} pending, {c.num_ack_pending} awaiting ack, {c.num_redelivered} redelivered
                          </li>
                        ))}
                      </ul>
                    </li>
                  ))}
                </ul>
              )}
              <h3 className="h-sub">Route revisions</h3>
              <ul className="rows small">
                {b.routes.map((r) => (
                  <li key={r.revision}>
                    #{r.revision} {r.description} <span className="muted num">{formatTime(r.created_at)}</span>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
      )}
    </Loading>
  )
}
export const MessagingPage = () => (
  <SystemPage title="Messaging">
    <MessagingBody />
  </SystemPage>
)

function StorageBody() {
  const q = useStorage()
  const lc = useLifecycle()
  return (
    <Loading q={q}>
      {(d) => {
        const fs = d.artifacts.filesystem
        return (
          <div className="cols">
            <div className="panel">
              <h2>Staging</h2>
              {d.staging.enabled === false ? (
                <StatusBadge tone="neutral" label="staging disabled" />
              ) : (
                <div className="stats">
                  <div className="stat">
                    <span className="stat-v">{formatBytes(d.staging.used_bytes)}</span>
                    <span className="stat-k">used of {formatBytes(d.staging.quota_bytes)} quota</span>
                  </div>
                  <div className="stat">
                    <span className="stat-v">{formatCount(d.staging.retained_inputs)}</span>
                    <span className="stat-k">retained inputs ({formatBytes(d.staging.retained_bytes)})</span>
                  </div>
                </div>
              )}
            </div>
            <div className="panel">
              <h2>Artifacts</h2>
              <div className="stats">
                <div className="stat">
                  <span className="stat-v">{formatBytes(d.artifacts.total_bytes)}</span>
                  <span className="stat-k">stored artifacts</span>
                </div>
                {fs ? (
                  <div className="stat">
                    <span className="stat-v">{formatBytes(fs.free_bytes)}</span>
                    <span className="stat-k">free of {formatBytes(fs.total_bytes)} on the artifact volume</span>
                  </div>
                ) : (
                  <span className="small muted">Artifact volume capacity not reported.</span>
                )}
              </div>
              <ul className="rows small">
                {(d.artifacts.by_profile ?? []).map((p) => (
                  <li key={p.profile}>
                    <span className="mono">{p.profile}</span>: {formatCount(p.count)} · {formatBytes(p.bytes)}
                  </li>
                ))}
              </ul>
            </div>
            <div className="panel">
              <h2>Integrity and lifecycle</h2>
              <dl className="kv">
                <dt>By status</dt>
                <dd>
                  {Object.keys(d.integrity.by_status ?? {}).length === 0
                    ? 'nothing scanned yet'
                    : Object.entries(d.integrity.by_status ?? {})
                        .map(([k, v]) => `${v} ${k}`)
                        .join(', ')}
                </dd>
                <dt>Quarantined</dt>
                <dd className="num">{d.integrity.quarantined ?? 0}</dd>
                <dt>Orphaned</dt>
                <dd className="num">{d.integrity.orphaned ?? 0}</dd>
                <dt>Open deletion intents</dt>
                <dd className="num">{d.integrity.open_deletion_intents ?? 0}</dd>
                <dt>Last watchdog scan</dt>
                <dd>{d.integrity.last_scan_at ? formatTime(d.integrity.last_scan_at) : 'never'}</dd>
                <dt>Storage states</dt>
                <dd>
                  {Object.entries(d.storage_states)
                    .map(([k, v]) => `${v} ${k}`)
                    .join(', ') || '—'}
                </dd>
              </dl>
              {lc.isError ? <ErrorState compact title="Lifecycle status unavailable" error={lc.error} /> : lc.data && (
                <details>
                  <summary className="small">Lifecycle status</summary>
                  <pre className="code">{JSON.stringify(lc.data, null, 2)}</pre>
                </details>
              )}
            </div>
          </div>
        )
      }}
    </Loading>
  )
}
export const StoragePage = () => (
  <SystemPage title="Storage">
    <StorageBody />
  </SystemPage>
)

type Fail = NonNullable<ReturnType<typeof useEvents>['data']>['failures'][number]

function EventsBody() {
  const q = useEvents(50)
  const cols: Column<Fail>[] = [
    { id: 'at', header: 'When', rowHeader: true, cell: (f) => <span className="num">{formatTime(f.at)}</span>, sortValue: (f) => f.at },
    { id: 'job', header: 'Job', cell: (f) => (f.job_id ? <Link to={`/processing/jobs/${f.job_id}`} className="mono">{shortId(f.job_id)}</Link> : '—') },
    { id: 'step', header: 'Step', cell: (f) => <span className="mono">{f.step}</span>, sortValue: (f) => f.step },
    { id: 'code', header: 'Code', cell: (f) => <span className="mono">{f.code}</span>, sortValue: (f) => f.code },
    {
      id: 'class',
      header: 'Class',
      cell: (f) => {
        const h = failureHelp(f)
        return h ? <StatusBadge tone={h.tone} label={h.label} title={f.class} /> : f.class
      },
    },
    {
      id: 'msg',
      header: 'Message',
      cell: (f) => {
        const h = failureHelp(f)
        return (
          <span className="break">
            {f.message}
            {h && <span className="muted"> {h.next}</span>}
          </span>
        )
      },
    },
  ]
  return (
    <Loading q={q}>
      {(d) => (
        <div className="stack">
          <p className="small muted">Newest first; codes and safe messages only. Refreshes every 15 s. Generated {formatTime(d.generated_at)}.</p>
          <div className="panel">
            <h2>Step failures</h2>
            <Table compact caption="Recent step failures" rows={d.failures} columns={cols} rowKey={(f) => `${f.job_id}-${f.step}-${f.attempt}-${f.at}`} pageSize={20} empty="No recent failures." />
          </div>
          <div className="cols">
            <div className="panel">
              <h2>Lifecycle transitions</h2>
              {d.lifecycle.length === 0 ? (
                <p className="muted">None.</p>
              ) : (
                <ul className="rows small">
                  {d.lifecycle.map((l, i) => (
                    <li key={i}>
                      <span className="num">{formatTime(l.at)}</span> <span className="mono">{shortId(l.asset_id)}</span> {l.from} → {l.to} <span className="muted">{l.reason}</span>
                    </li>
                  ))}
                </ul>
              )}
            </div>
            <div className="panel">
              <h2>Writeback incidents</h2>
              {d.incidents.length === 0 ? (
                <p className="muted">None.</p>
              ) : (
                <ul className="rows small">
                  {d.incidents.map((x) => (
                    <li key={x.id}>
                      <span className="num">{formatTime(x.at)}</span> {x.kind} post #{x.post_id} {x.open ? <StatusBadge tone="error" label="open" /> : <StatusBadge tone="ok" label="resolved" />}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </div>
        </div>
      )}
    </Loading>
  )
}
export const EventsPage = () => (
  <SystemPage title="Recent events">
    <EventsBody />
  </SystemPage>
)

function ConfigBody() {
  const s = useCurrentSession()
  const booru = useBooruCaps()
  const wb = useWritebackMode()
  return (
    <div className="stack">
      <EmptyState title="The full effective configuration is not exposed" icon="info">
        The API publishes no configuration endpoint (it could carry secrets and host paths). Below is what the server reports about its effective feature switches. Provider profiles
        (redacted) are under Providers.
      </EmptyState>
      <div className="cols">
        <div className="panel">
          <h2>Features (from this session)</h2>
          <dl className="kv">
            {Object.entries(s.features).map(([k, v]) => (
              <div key={k} className="contents">
                <dt className="mono">{k}</dt>
                <dd>{v ? <StatusBadge tone="ok" label="enabled" /> : <StatusBadge tone="neutral" label="disabled" />}</dd>
              </div>
            ))}
          </dl>
        </div>
        <div className="panel">
          <h2>Booru adapter</h2>
          <Loading q={booru}>
            {(b) => (
              <dl className="kv">
                <dt>Instance</dt>
                <dd className="mono">{b.instance_id}</dd>
                <dt>Adapter</dt>
                <dd>
                  {b.adapter} @ <span className="mono">{b.upstream_revision}</span>
                </dd>
                <dt>Edit mode</dt>
                <dd className="mono">{b.edit_mode}</dd>
                <dt>Unsupported</dt>
                <dd className="small">
                  {Object.entries(b.operations)
                    .filter(([, o]) => !o.supported)
                    .map(([k, o]) => `${k} (${o.reason ?? 'unsupported'})`)
                    .join(', ') || 'none'}
                </dd>
              </dl>
            )}
          </Loading>
        </div>
        <div className="panel">
          <h2>Writeback</h2>
          {wb.isError ? (
            <ErrorState compact error={wb.error} />
          ) : !wb.data ? (
            <Spinner />
          ) : (
            <dl className="kv">
              <dt>Mode</dt>
              <dd className="mono">{wb.data.mode}</dd>
              <dt>Sending</dt>
              <dd>{wb.data.sending_allowed ? 'allowed' : 'not allowed'}</dd>
              <dt>Production</dt>
              <dd>{wb.data.production ? 'yes' : 'no'}</dd>
            </dl>
          )}
        </div>
      </div>
    </div>
  )
}
export const ConfigPage = () => (
  <SystemPage title="Configuration">
    <ConfigBody />
  </SystemPage>
)

const DENSITY_KEY = 'booeluo.density'

function SettingsBody() {
  const s = useCurrentSession()
  const theme = useTheme()
  const [density, setDensity] = useState(() => {
    try {
      return localStorage.getItem(DENSITY_KEY) ?? 'm'
    } catch {
      return 'm'
    }
  })
  return (
    <div className="cols">
      <div className="panel">
        <h2>Appearance</h2>
        <Select
          label="Theme"
          value={theme}
          onChange={(e) => setTheme(e.target.value as ThemePref)}
          options={[
            { value: 'system', label: 'Follow the system' },
            { value: 'light', label: 'Light' },
            { value: 'dark', label: 'Dark' },
          ]}
        />
        <Select
          label="Gallery density"
          value={density}
          onChange={(e) => {
            setDensity(e.target.value)
            try {
              localStorage.setItem(DENSITY_KEY, e.target.value)
            } catch {
              /* storage unavailable */
            }
          }}
          options={[
            { value: 's', label: 'Small' },
            { value: 'm', label: 'Medium' },
            { value: 'l', label: 'Large' },
          ]}
        />
        <p className="small muted">Stored in this browser only.</p>
      </div>
      <div className="panel">
        <h2>Session</h2>
        <dl className="kv">
          <dt>Principal</dt>
          <dd className="mono">{s.principal}</dd>
          <dt>Role</dt>
          <dd>{s.role}</dd>
          <dt>Authentication</dt>
          <dd>{s.auth === 'session' ? 'browser session (HttpOnly cookie)' : 'bearer token'}</dd>
          <dt>Expires</dt>
          <dd className="num">{s.expires_at ? formatTime(s.expires_at) : '—'}</dd>
        </dl>
        <p className="small muted">The sign-in token is never stored in the browser. Sign out from the session menu.</p>
      </div>
    </div>
  )
}
export const SettingsPage = () => (
  <SystemPage title="Settings" adminOnly={false}>
    <SettingsBody />
  </SystemPage>
)
