// StatusBadge: never colour-only. Icon + text label, colour is a third cue,
// and pending/unknown use a dashed outline.
import type { ReactNode } from 'react'
import { Icon, type IconName } from './Icon'

export type Tone = 'ok' | 'warn' | 'error' | 'info' | 'neutral' | 'pending'

const ICON: Record<Tone, IconName> = {
  ok: 'check',
  warn: 'alert',
  error: 'x',
  info: 'info',
  neutral: 'dash',
  pending: 'clock',
}

export function StatusBadge({ tone, label, icon, title }: { tone: Tone; label: ReactNode; icon?: IconName; title?: string }) {
  return (
    <span className={`badge badge-${tone}`} title={title}>
      <Icon name={icon ?? ICON[tone]} size={14} />
      <span>{label}</span>
    </span>
  )
}

/** Maps a job/step State (and a few derived states) to a tone + label. */
export function stateTone(state: string): Tone {
  switch (state) {
    case 'succeeded':
    case 'passed':
    case 'stored':
    case 'accepted':
    case 'active':
      return 'ok'
    case 'failed':
    case 'rejected':
    case 'unresolved':
    case 'error':
      return 'error'
    case 'partial':
    case 'retry_wait':
    case 'needs_reconciliation':
    case 'uncertain':
    case 'duplicate':
    case 'blocked':
    case 'refused':
    case 'flagged':
      return 'warn'
    case 'canceled':
    case 'superseded':
    case 'disabled':
    case 'missing':
    case 'skipped':
    case 'deleted':
    case 'not_applicable':
      return 'neutral'
    case 'running':
    case 'uploading':
      return 'info'
    default:
      return 'pending'
  }
}

export function StateBadge({ state, label }: { state: string; label?: ReactNode }) {
  return <StatusBadge tone={stateTone(state)} label={label ?? state.replace(/_/g, ' ')} />
}
