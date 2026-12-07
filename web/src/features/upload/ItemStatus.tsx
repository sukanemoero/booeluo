// Per-item status: byte transfer (%) is shown separately from the server
// states (accepted, security, stored, AI). No percentage for server work.
import { Link } from 'react-router'
import { formatBytes } from '../../core/format'
import { failureHelp } from '../../core/jobs/failureHelp'
import { StatusBadge, Thumbnail, type Tone } from '../../core/ui'
import { PLAN_UNAVAILABLE, type QueueItem } from './queue'

/** `held`: why the item's plan cannot be sent now (from the AI status), if so. */
export function phaseBadge(it: QueueItem, held?: string | null): { tone: Tone; label: string } {
  switch (it.phase) {
    case 'hashing':
      return { tone: 'pending', label: 'reading' }
    case 'waiting':
      return held ? { tone: 'warn', label: 'held: plan unavailable' } : { tone: 'pending', label: 'waiting' }
    case 'checking':
      return { tone: 'pending', label: 'checking receipt' }
    case 'transferring':
      return { tone: 'info', label: 'sending' }
    case 'accepted':
      return { tone: 'ok', label: it.replayed ? 'already uploaded' : 'accepted' }
    case 'rejected':
      // Refused because the plan cannot run on this server: not a bad file.
      return it.error?.code === PLAN_UNAVAILABLE ? { tone: 'warn', label: 'plan unavailable' } : { tone: 'error', label: 'rejected' }
    case 'failed':
      return { tone: 'error', label: 'not sent' }
    case 'canceled':
      return { tone: 'neutral', label: 'canceled' }
    case 'duplicate':
      return { tone: 'warn', label: 'duplicate in queue' }
    case 'interrupted':
      return { tone: 'warn', label: 'interrupted' }
  }
}

export function TransferBar({ it }: { it: QueueItem }) {
  const pct = it.size > 0 ? Math.floor((it.sent / it.size) * 100) : 0
  const show = it.phase === 'transferring' || (it.phase === 'accepted' && !it.replayed)
  return (
    <div className="xfer">
      {show ? (
        <>
          <progress max={100} value={pct} aria-label={`${it.name}: bytes sent`} />
          <span className="num small">{pct}%</span>
        </>
      ) : (
        <span className="muted small num">{formatBytes(it.size)}</span>
      )}
    </div>
  )
}

function securityBadge(s: string | null): { tone: Tone; label: string } {
  if (!s || s === 'pending') return { tone: 'pending', label: 'security pending' }
  if (s === 'passed') return { tone: 'ok', label: 'security passed' }
  if (s.startsWith('blocked')) return { tone: 'warn', label: `security ${s.replace(/_/g, ' ')}` }
  if (s.startsWith('rejected')) return { tone: 'error', label: `security ${s.replace(/_/g, ' ')}` }
  return { tone: 'pending', label: `security ${s}` }
}

function storeBadge(ing: string | null, storage: string | null): { tone: Tone; label: string } {
  const s = ing ?? storage
  if (!s) return { tone: 'pending', label: 'storage pending' }
  if (s === 'stored') return { tone: 'ok', label: 'stored' }
  if (s === 'duplicate') return { tone: 'warn', label: 'duplicate of an existing post' }
  if (s === 'failed') return { tone: 'error', label: 'storage failed' }
  if (s === 'needs_reconciliation' || s === 'uncertain' || s === 'unresolved') return { tone: 'warn', label: `storage ${s.replace(/_/g, ' ')}` }
  if (s === 'canceled') return { tone: 'neutral', label: 'storage canceled' }
  return { tone: 'pending', label: `storage ${s.replace(/_/g, ' ')}` }
}

export function aiBadge(ai: string | null, notSent: boolean, blockedCode?: string | null): { tone: Tone; label: string; title?: string } {
  if (notSent) return { tone: 'warn', label: 'AI not sent (transfer not approved)' }
  const help = blockedCode ? failureHelp({ code: blockedCode }) : null
  if (help && ai !== 'succeeded') return { tone: help.tone, label: `AI blocked: ${help.label}`, title: `${help.explanation} ${help.next}` }
  if (!ai) return { tone: 'pending', label: 'AI pending' }
  if (ai === 'disabled') return { tone: 'neutral', label: 'AI disabled' }
  if (ai === 'succeeded') return { tone: 'ok', label: 'AI done' }
  if (ai === 'partial') return { tone: 'warn', label: 'AI partial' }
  if (ai === 'failed') return { tone: 'error', label: 'AI failed' }
  return { tone: 'pending', label: `AI ${ai}` }
}

export function ServerStates({ it, compact }: { it: QueueItem; compact?: boolean }) {
  if (it.phase !== 'accepted' || !it.server) return null
  const s = it.server
  const job = { tone: s.jobState === 'succeeded' ? 'ok' : s.jobState === 'failed' ? 'error' : s.jobState === 'canceled' ? 'neutral' : 'pending', label: `job ${s.jobState.replace(/_/g, ' ')}` } as const
  const hasDims = s.security !== null || s.ingestion !== null || s.ai !== null
  if (compact) {
    const b = s.jobState === 'succeeded' || s.jobState === 'failed' || s.jobState === 'canceled' ? job : hasDims ? storeBadge(s.ingestion, s.storageState) : job
    return <StatusBadge tone={b.tone} label={b.label} />
  }
  return (
    <ul className="srv" aria-label={`${it.name}: server states`}>
      <li>
        <StatusBadge tone={job.tone} label={job.label} />
      </li>
      {hasDims && (
        <>
          <li>
            <StatusBadge {...securityBadge(s.security)} title={s.securityCode ?? undefined} />
          </li>
          <li>
            <StatusBadge {...storeBadge(s.ingestion, s.storageState)} />
          </li>
          <li>
            <StatusBadge {...aiBadge(s.ai, s.aiNotSent, s.aiBlocked)} />
          </li>
        </>
      )}
      {s.follow === 'reconnecting' && (
        <li>
          <StatusBadge tone="pending" label="reconnecting" />
        </li>
      )}
    </ul>
  )
}

/** Placeholder until the server validated and stored the image; never a local decode. */
export function ItemPreview({ it }: { it: QueueItem }) {
  const ok = it.phase === 'accepted' && it.server?.previewAvailable && it.assetId
  return (
    <div className="qthumb">
      <Thumbnail src={ok ? `/v1/assets/${it.assetId}/media/preview` : undefined} alt={ok ? `Preview of ${it.name}` : `${it.name} (no preview before validation)`} />
    </div>
  )
}

export function PostLink({ it }: { it: QueueItem }) {
  if (!it.server?.postId) return null
  return (
    <Link to={`/posts/${it.server.postId}`} className="small">
      Post {it.server.postId}
    </Link>
  )
}
