// Provider-configuration, budget and transfer-approval failures are not
// ordinary processing failures: nothing is wrong with the image, and a plain
// retry does not help until someone acts. This maps their stable codes
// (failure class `blocked_auth_payment_config`) to one explanation and one
// next step. Every other failure returns null and is rendered as before.
import type { Tone } from '../ui/Status'

export const BLOCKED_CLASS = 'blocked_auth_payment_config'

export type FailureKind = 'budget' | 'provider_config' | 'transfer'

export interface FailureHelp {
  kind: FailureKind
  tone: Tone
  /** Short badge label. */
  label: string
  explanation: string
  next: string
}

const RAISE_CAP = 'Ask the administrator to raise the budget cap or resolve open reservations, then retry.'
const RERUN_SETUP = 'The administrator must fix the provider file and re-run setup, then retry.'

const HELP: Record<string, FailureHelp> = {
  budget_refused: { kind: 'budget', tone: 'warn', label: 'AI budget cap reached', explanation: 'The AI budget cap is reached, so the request was not sent.', next: RAISE_CAP },
  budget_unavailable: {
    kind: 'budget',
    tone: 'warn',
    label: 'AI budget unavailable',
    explanation: 'The AI budget could not be checked, so the request was not sent.',
    next: 'Ask the administrator to check the budget account and resolve unknown reservations, then retry.',
  },
  budget_concurrency: {
    kind: 'budget',
    tone: 'warn',
    label: 'AI budget busy',
    explanation: 'Too many paid requests are open against the budget account at once.',
    next: 'Retry later; if it persists, ask the administrator to resolve open reservations.',
  },
  transfer_not_approved: {
    kind: 'transfer',
    tone: 'warn',
    label: 'external transfer not approved',
    explanation: 'This image is not approved for sending to the external AI provider, so nothing was sent.',
    next: 'Approve external transfer for the asset, then retry.',
  },
  profile_not_found: {
    kind: 'provider_config',
    tone: 'error',
    label: 'provider profile missing',
    explanation: 'The provider profile this job is bound to is not configured on this server.',
    next: RERUN_SETUP,
  },
  profile_mismatch: {
    kind: 'provider_config',
    tone: 'error',
    label: 'provider profile changed',
    explanation: 'The configured provider profile does not match the one this job is bound to.',
    next: RERUN_SETUP,
  },
}

/** Any other failure of the blocked class: still not an ordinary processing failure. */
const GENERIC_BLOCKED: FailureHelp = {
  kind: 'provider_config',
  tone: 'error',
  label: 'provider configuration problem',
  explanation: 'The AI provider refused or could not be reached because of its configuration, credentials or payment state.',
  next: 'The administrator must check the provider configuration; retrying alone does not help.',
}

// `budget_concurrency` is recorded as resource pressure (it clears by itself).
const ALSO_CLASS: Record<string, string> = { budget_concurrency: 'resource_pressure' }

/**
 * Specific help for a budget, provider-configuration or transfer-approval
 * failure; null for ordinary processing failures. Step errors may carry no
 * class (older records): the code alone then decides.
 */
export function failureHelp(f: { class?: string | null | undefined; code?: string | null | undefined } | null | undefined): FailureHelp | null {
  if (!f || !f.code) return null
  const known = Object.hasOwn(HELP, f.code) ? HELP[f.code]! : null
  if (f.class == null || f.class === '') return known
  if (f.class === BLOCKED_CLASS) return known ?? GENERIC_BLOCKED
  return known && ALSO_CLASS[f.code] === f.class ? known : null
}
