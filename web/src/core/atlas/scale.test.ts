import { describe, expect, it } from 'vitest'
import type { Projection } from '../api/types'
import { atlasState, coverageText, scalePoints } from './scale'

describe('atlas', () => {
  it('is an explicit insufficient state below min_points, never a plot', () => {
    const pr: Projection = { status: 'insufficient_data', input_count: 4, min_points: 5, points: [], note: 'insufficient data' }
    expect(atlasState(pr)).toEqual({ kind: 'insufficient', have: 4, need: 5, note: 'insufficient data' })
  })
  it('flags a small N and reports coverage with hidden points', () => {
    const pts = Array.from({ length: 6 }, (_, i) => ({ embedding_id: `e${i}`, x: i, y: -i }))
    const pr: Projection = { status: 'ready', points: pts, hidden_points: 2, input_count: 8 }
    expect(atlasState(pr)).toEqual({ kind: 'few', shown: 6 })
    expect(coverageText(pr)).toBe('6 points shown · 8 vectors in the projection input · 2 hidden (not visible to you)')
    expect(atlasState({ status: 'ready', points: [], hidden_points: 3 })).toEqual({ kind: 'empty', hidden: 3 })
    const many = Array.from({ length: 40 }, (_, i) => ({ embedding_id: `e${i}`, x: i, y: i }))
    expect(atlasState({ status: 'ready', points: many }).kind).toBe('ready')
  })
  it('scales both axes with one factor inside the padding', () => {
    const s = scalePoints(
      [
        { x: 0, y: 0 },
        { x: 10, y: 5 },
      ],
      120,
      10,
    )
    expect(s[0]).toMatchObject({ x: 10, y: 110 })
    expect(s[1]).toMatchObject({ x: 110, y: 60 })
  })
})
