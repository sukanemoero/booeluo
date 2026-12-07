import { describe, expect, it } from 'vitest'
import type { Failure, Step } from '../api/types'
import { buildTimeline, jobActions, progressText } from './timeline'

const base = { profile_id: null, attempt: 1, max_attempts: 3, created_at: '', updated_at: '', started_at: null, finished_at: null, due_at: null, error: null }
const st = (name: string, deps: string[], extra: Partial<Step> = {}): Step => ({ ...base, name, state: 'succeeded', depends_on: deps, id: `id-${name}`, ...extra }) as Step

describe('buildTimeline', () => {
  it('groups parallel steps into levels and nests fan-out children', () => {
    const steps: Step[] = [
      st('ingestion', []),
      st('verify_stored', ['ingestion']),
      st('attributes', ['verify_stored']),
      st('vision', ['attributes'], { state: 'retry_wait', due_at: '2026-12-07T00:00:00Z' }),
      st('region_detect', ['attributes']),
      st('region_analyze', ['region_detect'], { id: 'c2', parent_step_id: 'id-region_detect', branch_key: 'r02', state: 'failed' }),
      st('region_analyze', ['region_detect'], { id: 'c1', parent_step_id: 'id-region_detect', branch_key: 'r01' }),
      st('index', ['embed_image'], { optional_depends_on: [] }),
      st('embed_image', ['attributes']),
    ]
    const failures = [{ id: 1, step_id: 'c2', code: 'x' } as Failure]
    const lv = buildTimeline(steps, [{ step_id: 'id-region_detect', step: 'region_detect', outcome: 'expanded', child_count: 2, children_optional: true }], failures)
    expect(lv.map((l) => l.steps.map((s) => s.step.name))).toEqual([
      ['ingestion'],
      ['verify_stored'],
      ['attributes'],
      ['embed_image', 'region_detect', 'vision'],
      ['index'],
    ])
    const rd = lv[3]!.steps.find((s) => s.step.name === 'region_detect')!
    expect(rd.children.map((c) => c.branch_key)).toEqual(['r01', 'r02'])
    expect(rd.childSummary).toEqual({ succeeded: 1, failed: 1 })
    expect(rd.branch?.child_count).toBe(2)
    expect(rd.failures).toHaveLength(1)
  })
  it('survives unknown dependencies and cycles', () => {
    const lv = buildTimeline([st('a', ['b']), st('b', ['a']), st('c', ['missing'])])
    expect(lv.flatMap((l) => l.steps).length).toBe(3)
  })
  it('states progress as counts without a percentage', () => {
    const t = progressText({ completed: 4, known: 6, expansion_final: false })
    expect(t).toBe('4 of 6 known steps finished (more steps may be added by fan-out)')
    expect(t).not.toMatch(/%/)
  })
  it('offers retry only for failed jobs and cancel only while running', () => {
    expect(jobActions('failed')).toEqual({ retry: true, cancel: false })
    expect(jobActions('running')).toEqual({ retry: false, cancel: true })
    expect(jobActions('retry_wait')).toEqual({ retry: false, cancel: true })
    expect(jobActions('cancel_requested')).toEqual({ retry: false, cancel: false })
    expect(jobActions('succeeded')).toEqual({ retry: false, cancel: false })
  })
})
