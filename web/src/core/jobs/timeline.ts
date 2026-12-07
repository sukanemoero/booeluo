// Job step layout for the StepTimeline: top-level steps grouped into
// dependency levels (steps on one level can run in parallel and are drawn
// as lanes), fan-out children grouped under their parent. Counts only: no
// percentage or ETA is derived from them.
import type { Failure, JobSnapshot, Step } from '../api/types'

export interface TimelineStep {
  step: Step
  key: string
  children: Step[]
  childSummary: Record<string, number>
  branch?: NonNullable<JobSnapshot['branches']>[number]
  failures: Failure[]
}

export interface TimelineLevel {
  depth: number
  steps: TimelineStep[]
}

export function stepKey(s: Step): string {
  return s.id ?? (s.branch_key ? `${s.name}:${s.branch_key}` : s.name)
}

export function buildTimeline(steps: readonly Step[], branches: JobSnapshot['branches'] = [], failures: readonly Failure[] = []): TimelineLevel[] {
  const top = steps.filter((s) => !s.parent_step_id)
  const byName = new Map(top.map((s) => [s.name, s]))
  const depth = new Map<string, number>()
  const visiting = new Set<string>()
  const depthOf = (name: string): number => {
    const known = depth.get(name)
    if (known !== undefined) return known
    const s = byName.get(name)
    if (!s || visiting.has(name)) return 0 // unknown dependency or cycle: never loop
    visiting.add(name)
    const deps = [...(s.depends_on ?? []), ...(s.optional_depends_on ?? [])].filter((d) => byName.has(d))
    const d = deps.length ? 1 + Math.max(...deps.map(depthOf)) : 0
    visiting.delete(name)
    depth.set(name, d)
    return d
  }
  const childrenOf = new Map<string, Step[]>()
  for (const s of steps) {
    if (!s.parent_step_id) continue
    const list = childrenOf.get(s.parent_step_id) ?? []
    list.push(s)
    childrenOf.set(s.parent_step_id, list)
  }
  const failuresOf = new Map<string, Failure[]>()
  for (const f of failures) {
    const list = failuresOf.get(f.step_id) ?? []
    list.push(f)
    failuresOf.set(f.step_id, list)
  }
  const levels = new Map<number, TimelineStep[]>()
  for (const s of top) {
    const d = depthOf(s.name)
    const children = (s.id ? childrenOf.get(s.id) : undefined)?.slice().sort((a, b) => (a.branch_key ?? '').localeCompare(b.branch_key ?? '')) ?? []
    const childSummary: Record<string, number> = {}
    for (const c of children) childSummary[c.state] = (childSummary[c.state] ?? 0) + 1
    const branch = branches?.find((b) => b.step_id === s.id)
    const own = [...(s.id ? failuresOf.get(s.id) ?? [] : []), ...children.flatMap((c) => (c.id ? failuresOf.get(c.id) ?? [] : []))]
    const entry: TimelineStep = { step: s, key: stepKey(s), children, childSummary, failures: own }
    if (branch) entry.branch = branch
    const list = levels.get(d) ?? []
    list.push(entry)
    levels.set(d, list)
  }
  return [...levels.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([d, list]) => ({ depth: d, steps: list.sort((a, b) => a.step.name.localeCompare(b.step.name)) }))
}

const TERMINAL = new Set(['succeeded', 'failed', 'canceled', 'superseded'])

export function isTerminal(state: string): boolean {
  return TERMINAL.has(state)
}

/** Human summary of a job's progress without any percentage or ETA. */
export function progressText(p: JobSnapshot['progress']): string | null {
  if (!p) return null
  const tail = p.expansion_final ? 'all steps known' : 'more steps may be added by fan-out'
  return `${p.completed} of ${p.known} known steps finished (${tail})`
}

export const BLOCKED_LABEL: Record<string, string> = {
  waiting_for_dependency: 'waiting for a dependency',
  waiting_for_optional_dependency: 'waiting for an optional dependency',
  waiting_for_manifest: 'waiting for the fan-out manifest',
  waiting_for_children: 'waiting for fan-out children',
  ready_to_queue: 'ready to queue',
  retry_scheduled: 'retry scheduled',
  waiting_for_worker: 'waiting for a worker',
  cancel_requested: 'cancel requested',
}

/** Which job actions the API supports for a job in this state. */
export function jobActions(state: string): { retry: boolean; cancel: boolean } {
  return { retry: state === 'failed', cancel: !isTerminal(state) && state !== 'cancel_requested' }
}
