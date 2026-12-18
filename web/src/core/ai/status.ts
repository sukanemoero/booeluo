// AI capability awareness (GET /v1/system/ai): pure helpers shared by the
// Upload and System features. The server decides which plans can run; the
// UI never guesses an AI plan. While the status is unknown (loading, an
// older server without the endpoint, a failed request) only storage plans
// are selectable and AI plans are shown as unavailable.
import type { AIBlockedCode, AIBudgetAccount, AIStatus } from '../api/types'
import type { Tone } from '../ui/Status'

export interface PlanOption {
  version: string
  label: string
  ai: boolean
  available: boolean
  /** Why the plan cannot be selected; empty when available. */
  reason: string
}

/** Plans the UI has wording for, in display order. Others are shown by version. */
const KNOWN_PLANS: ReadonlyArray<{ version: string; label: string; ai: boolean }> = [
  { version: 'p2-semantic-v3', label: 'Store + full analysis (p2-semantic-v3)', ai: true },
  { version: 'p2-semantic-v2', label: 'Store + analysis (p2-semantic-v2)', ai: true },
  { version: 'p1-storage-v2', label: 'Store + source metadata, no AI (p1-storage-v2)', ai: false },
  { version: 'p1-storage-v1', label: 'Store only (p1-storage-v1)', ai: false },
]

/** Storage plans tried, in order, when the server's default cannot be used. */
export const STORAGE_FALLBACKS: readonly string[] = ['p1-storage-v2', 'p1-storage-v1']

export const AI_STATUS_UNKNOWN = 'AI status unknown'
const NOT_OFFERED = 'not offered by this server'

export function planLabel(version: string): string {
  return KNOWN_PLANS.find((k) => k.version === version)?.label ?? version
}

/**
 * The plan list for the selectors. With a status: the server's plans (known
 * versions first, in the UI's order). Without one: the plans the UI knows,
 * with every AI plan unavailable ("AI status unknown").
 */
export function planOptions(status: AIStatus | null | undefined): PlanOption[] {
  if (!status || !Array.isArray(status.plans) || status.plans.length === 0) {
    return KNOWN_PLANS.map((k) => ({ ...k, available: !k.ai, reason: k.ai ? AI_STATUS_UNKNOWN : '' }))
  }
  const rank = (v: string) => {
    const i = KNOWN_PLANS.findIndex((k) => k.version === v)
    return i < 0 ? KNOWN_PLANS.length : i
  }
  return status.plans
    .map((p, i) => ({
      i,
      o: {
        version: p.version,
        label: planLabel(p.version),
        ai: p.ai,
        available: p.available,
        reason: p.available ? '' : p.reason || 'not available on this server',
      },
    }))
    .sort((a, b) => rank(a.o.version) - rank(b.o.version) || a.i - b.i)
    .map((x) => x.o)
}

export function selectablePlans(options: readonly PlanOption[]): PlanOption[] {
  return options.filter((o) => o.available)
}

/** Why `version` cannot be sent now, or null when it can. */
export function planBlockReason(options: readonly PlanOption[], version: string): string | null {
  const o = options.find((x) => x.version === version)
  if (!o) return NOT_OFFERED
  return o.available ? null : o.reason
}

export function isAiPlan(options: readonly PlanOption[], version: string): boolean {
  return options.find((o) => o.version === version)?.ai ?? version.startsWith('p2')
}

/**
 * The plan to preselect: the server's `default_plan` when it is available,
 * else `p1-storage-v2`, then `p1-storage-v1`, then any available plan without
 * AI. Never an AI plan the server did not name as its default. Null when no
 * plan can run at all.
 */
export function effectiveDefaultPlan(options: readonly PlanOption[], serverDefault?: string | null): string | null {
  const ok = (v: string | null | undefined): v is string => !!v && options.some((o) => o.version === v && o.available)
  if (ok(serverDefault)) return serverDefault
  for (const v of STORAGE_FALLBACKS) if (ok(v)) return v
  return options.find((o) => o.available && !o.ai)?.version ?? null
}

export interface PlanChoice {
  /** The plan to use now; null when no plan can run. */
  plan: string | null
  /** Set when a remembered plan had to be replaced. */
  replaced: { from: string; reason: string } | null
}

/** Validates a remembered plan against the current options. */
export function resolvePlan(options: readonly PlanOption[], serverDefault: string | null | undefined, remembered: string | null | undefined): PlanChoice {
  if (remembered) {
    const why = planBlockReason(options, remembered)
    if (why === null) return { plan: remembered, replaced: null }
    return { plan: effectiveDefaultPlan(options, serverDefault), replaced: { from: remembered, reason: why } }
  }
  return { plan: effectiveDefaultPlan(options, serverDefault), replaced: null }
}

export type BlockKind = 'ready' | 'disabled' | 'provider_config' | 'budget' | 'worker' | 'unknown'

export interface BlockInfo {
  kind: BlockKind
  tone: Tone
  /** Short badge label. */
  label: string
  /** One sentence: what it means and who can change it. */
  explanation: string
}

/** Maps a capability's `blocked_code` to wording; disabled is not an error. */
export function blockedCodeInfo(code: AIBlockedCode | string | null | undefined): BlockInfo {
  switch (code ?? '') {
    case '':
      return { kind: 'ready', tone: 'ok', label: 'ready', explanation: '' }
    case 'ai_disabled':
      return { kind: 'disabled', tone: 'neutral', label: 'AI disabled', explanation: 'AI is switched off on this server. This is a setting, not a fault; an administrator can enable it.' }
    case 'not_configured':
      return { kind: 'provider_config', tone: 'warn', label: 'not configured', explanation: 'No provider profile is configured for this capability. Review the active managed configuration or legacy provider file.' }
    case 'provider_config':
      return { kind: 'provider_config', tone: 'error', label: 'provider configuration problem', explanation: 'The provider configuration is invalid or incomplete. Review managed configuration, legacy provider file and deployment settings.' }
    case 'budget_exhausted':
      return { kind: 'budget', tone: 'warn', label: 'budget cap reached', explanation: 'The AI budget cap or attempt limit is reached. An administrator must raise the cap.' }
    case 'budget_unavailable':
      return { kind: 'budget', tone: 'warn', label: 'budget unavailable', explanation: 'The AI budget cannot be used right now. An administrator must resolve open or unknown reservations.' }
    case 'worker_unavailable':
      return { kind: 'worker', tone: 'warn', label: 'worker unavailable', explanation: 'No ready worker serves this capability. Check the worker under System health.' }
    default:
      return { kind: 'unknown', tone: 'warn', label: `blocked (${String(code)})`, explanation: 'This capability is blocked for a reason this version of the UI does not know.' }
  }
}

/** Tone of a budget account: an unavailable account is a budget problem, never "failed". */
export function budgetTone(a: Pick<AIBudgetAccount, 'available' | 'unknown_reservations'>): Tone {
  if (!a.available) return 'warn'
  return a.unknown_reservations > 0 ? 'warn' : 'ok'
}
