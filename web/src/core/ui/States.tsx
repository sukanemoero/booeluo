import type { ReactNode } from 'react'
import { ApiError, nextAction, toApiError } from '../api/errors'
import { Button } from './Button'
import { Icon, type IconName } from './Icon'

export function EmptyState({ title, children, icon = 'image', action }: { title: string; children?: ReactNode; icon?: IconName; action?: ReactNode }) {
  return (
    <div className="empty" role="status">
      <Icon name={icon} size={28} />
      <h2 className="empty-title">{title}</h2>
      {children && <div className="empty-body">{children}</div>}
      {action}
    </div>
  )
}

/** Safe error display: code + message + request id + next action. */
export function ErrorState({ error, title = 'Could not load', onRetry, compact }: { error: unknown; title?: string; onRetry?: () => void; compact?: boolean }) {
  const e: ApiError = toApiError(error)
  const next = nextAction(e)
  return (
    <div className={compact ? 'error-state compact' : 'error-state'} role="alert">
      <div className="error-head">
        <Icon name="alert" />
        <strong>{title}</strong>
      </div>
      <p className="error-msg">{e.message}</p>
      <dl className="error-meta">
        <div>
          <dt>Code</dt>
          <dd className="mono">{e.code}</dd>
        </div>
        {e.requestId && (
          <div>
            <dt>Request</dt>
            <dd className="mono">{e.requestId}</dd>
          </div>
        )}
      </dl>
      {next && <p className="error-next">{next}</p>}
      {onRetry && (
        <Button icon="retry" onClick={onRetry}>
          Try again
        </Button>
      )}
    </div>
  )
}

export function Spinner({ label = 'Loading' }: { label?: string }) {
  return (
    <div className="loading" role="status" aria-live="polite">
      <span className="loading-bar" aria-hidden="true" />
      <span className="sr-only">{label}</span>
    </div>
  )
}

/** Inline description of an unsupported capability (never hidden silently). */
export function Unsupported({ what, reason }: { what: string; reason?: string | undefined }) {
  return (
    <p className="unsupported">
      <Icon name="ban" size={14} /> <span>{what}: not supported</span>
      {reason && <span className="mono muted"> ({reason})</span>}
    </p>
  )
}
