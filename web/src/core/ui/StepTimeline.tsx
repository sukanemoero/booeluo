// StepTimeline: dependency levels top to bottom, parallel steps of a level
// side by side (lanes), fan-out children nested under their parent. Shows
// attempts, blocked reasons, next retry and the safe error code; never a
// percentage or ETA.
import type { JobSnapshot, Failure, Step } from '../api/types'
import { formatTime } from '../format'
import { failureHelp } from '../jobs/failureHelp'
import { BLOCKED_LABEL, buildTimeline, type TimelineStep } from '../jobs/timeline'
import { StateBadge, StatusBadge } from './Status'

function StepFacts({ s }: { s: Step }) {
  return (
    <dl className="kv small">
      <dt>Attempt</dt>
      <dd className="num">
        {s.attempt} of {s.max_attempts}
        {s.redispatch_count ? <span className="muted"> · redispatched {s.redispatch_count}</span> : null}
      </dd>
      {s.profile_id && (
        <>
          <dt>Profile</dt>
          <dd className="mono break">{s.profile_id}</dd>
        </>
      )}
      {s.started_at && (
        <>
          <dt>Started</dt>
          <dd className="num">{formatTime(s.started_at)}</dd>
        </>
      )}
      {s.finished_at && (
        <>
          <dt>Finished</dt>
          <dd className="num">{formatTime(s.finished_at)}</dd>
        </>
      )}
      {s.due_at && (
        <>
          <dt>Next retry</dt>
          <dd className="num">{formatTime(s.due_at)}</dd>
        </>
      )}
    </dl>
  )
}

/** Budget, provider-configuration and transfer refusals: what it is and what to do. */
function BlockedHelp({ f }: { f: { class?: string | null | undefined; code?: string | null | undefined } | null | undefined }) {
  const h = failureHelp(f)
  if (!h) return null
  return (
    <p className="small tl-help" data-failure-kind={h.kind}>
      <StatusBadge tone={h.tone} label={h.label} /> {h.explanation} <span className="muted">{h.next}</span>
    </p>
  )
}

function StepBadges({ s }: { s: Step }) {
  return (
    <div className="row">
      <StateBadge state={s.state} />
      {s.optional && <span className="flag">optional</span>}
      {s.blocked && <StatusBadge tone={s.blocked.reason === 'retry_scheduled' ? 'warn' : 'pending'} icon="clock" label={BLOCKED_LABEL[s.blocked.reason] ?? s.blocked.reason} />}
      {s.error && <StatusBadge tone={s.error.category === 'permanent' ? 'error' : 'warn'} label={`${s.error.code}${s.error.class ? ` · ${s.error.class}` : ''} (${s.error.category})`} />}
    </div>
  )
}

function FailureList({ items }: { items: Failure[] }) {
  if (!items.length) return null
  return (
    <details className="tl-failures">
      <summary>
        {items.length} recorded failure{items.length === 1 ? '' : 's'}
      </summary>
      <ul className="rows small">
        {items.map((f) => (
          <li key={f.id} className="row">
            <span className="num">attempt {f.attempt}</span>
            <span className="mono">{f.code}</span>
            <span className="muted">{f.class}</span>
            <span>{f.retryable ? 'retryable' : 'not retryable'}</span>
            <span className="muted">next: {f.next_action.replace(/_/g, ' ')}</span>
            {f.next_retry_at && <span className="num">retry at {formatTime(f.next_retry_at)}</span>}
            <span className="muted break">{f.message}</span>
            {failureHelp(f) && <span className="break">{failureHelp(f)!.label}: {failureHelp(f)!.next}</span>}
          </li>
        ))}
      </ul>
    </details>
  )
}

function Lane({ t }: { t: TimelineStep }) {
  const s = t.step
  return (
    <li className={`tl-step tl-${s.state}`} data-step={s.name}>
      <div className="tl-head">
        <h3 className="mono">{s.name}</h3>
        <StepBadges s={s} />
      </div>
      <StepFacts s={s} />
      <BlockedHelp f={s.error} />
      {s.depends_on.length > 0 && <p className="small muted">after {s.depends_on.join(', ')}</p>}
      {t.branch && (
        <p className="small">
          Fan-out <span className="mono">{t.branch.outcome.replace(/_/g, ' ')}</span>: {t.branch.child_count} child step{t.branch.child_count === 1 ? '' : 's'}
          {t.branch.children_optional ? ' (optional)' : ''}
        </p>
      )}
      {t.children.length > 0 && (
        <details className="tl-children" open={t.children.length <= 8}>
          <summary>
            {t.children.length} branch{t.children.length === 1 ? '' : 'es'}:{' '}
            {Object.entries(t.childSummary)
              .map(([k, v]) => `${v} ${k.replace(/_/g, ' ')}`)
              .join(', ')}
          </summary>
          <ul className="tl-branches" aria-label={`${s.name} branches`}>
            {t.children.map((c) => (
              <li key={c.id ?? c.branch_key ?? c.name} className="tl-branch">
                <span className="mono">{c.branch_key ?? c.name}</span>
                <StepBadges s={c} />
                {failureHelp(c.error) && <StatusBadge tone={failureHelp(c.error)!.tone} label={failureHelp(c.error)!.label} title={failureHelp(c.error)!.next} />}
                <span className="small muted num">
                  attempt {c.attempt}/{c.max_attempts}
                  {c.due_at ? ` · next retry ${formatTime(c.due_at)}` : ''}
                </span>
              </li>
            ))}
          </ul>
        </details>
      )}
      <FailureList items={t.failures} />
    </li>
  )
}

export function StepTimeline({ snapshot, failures }: { snapshot: JobSnapshot; failures?: Failure[] }) {
  const levels = buildTimeline(snapshot.steps, snapshot.branches ?? [], failures ?? [])
  return (
    <ol className="timeline" aria-label="Job steps by dependency level">
      {levels.map((lv) => (
        <li key={lv.depth} className="tl-level">
          <span className="tl-depth small muted">
            Level {lv.depth + 1}
            {lv.steps.length > 1 ? ` · ${lv.steps.length} in parallel` : ''}
          </span>
          <ul className="tl-lanes">
            {lv.steps.map((t) => (
              <Lane key={t.key} t={t} />
            ))}
          </ul>
        </li>
      ))}
    </ol>
  )
}
