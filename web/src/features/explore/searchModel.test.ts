import { describe, expect, it } from 'vitest'
import type { CandidateSet, SearchCatalog } from '../../core/api/types'
import { availability, buildRequest, orderedCandidates, rerankScore, rerankState, type Form } from './searchModel'

const cat: SearchCatalog = {
  spaces: [{ id: 'vis', dimension: 4, metric: 'cosine', description: '', members: [{ profile_id: 'emb', role: 'both', input_scopes: ['full', 'text'] }] }],
  rerank_profiles: [{ id: 'rr', capability: 'rerank' }],
}
const A = '11111111-2222-4333-8444-555555555555'
const f = (p: Partial<Form>): Form => ({
  mode: 'text', spaceId: 'vis', profileId: 'emb', text: 'red', originAssetId: '', regionOrigin: 'text', topK: 20,
  rerank: 'none', rerankProfile: 'rr', rerankQuery: '', rerankRequired: false, ...p,
})

describe('search requests per mode', () => {
  it('text', () => {
    expect(buildRequest(f({}))).toEqual({ path: '/v1/search/text', body: { space_id: 'vis', query_profile_id: 'emb', text: 'red', top_k: 20 } })
  })
  it('image: stored origin only, no bytes', () => {
    expect(buildRequest(f({ mode: 'image', originAssetId: A }))).toEqual({ path: '/v1/search/image', body: { space_id: 'vis', asset_id: A, top_k: 20 } })
  })
  it('region restricts scopes to region', () => {
    expect(buildRequest(f({ mode: 'region' })).body.scopes).toEqual(['region'])
    expect(buildRequest(f({ mode: 'region', regionOrigin: 'image', originAssetId: A })).path).toBe('/v1/search/image')
  })
  it('hybrid sends both parts and the rerank', () => {
    const r = buildRequest(f({ mode: 'hybrid', originAssetId: A, rerank: 'text_query', rerankRequired: true }))
    expect(r.path).toBe('/v1/search/hybrid')
    expect(r.body).toMatchObject({ text: { text: 'red' }, image: { asset_id: A }, rerank: { strategy: 'text_query', profile_id: 'rr', required: true } })
  })
})

describe('availability', () => {
  it('needs text, origin and a role-both member as the mode requires', () => {
    expect(availability(f({ text: ' ' }), cat).reasons).toContain('Enter search text.')
    expect(availability(f({ mode: 'image' }), cat).reasons).toContain('Choose an origin image.')
    expect(availability(f({ mode: 'image', originAssetId: A }), cat).ok).toBe(true)
  })
  it('warns explicitly when the space has no region scope', () => {
    const a = availability(f({ mode: 'region' }), cat)
    expect(a.ok).toBe(true)
    expect(a.warnings[0]).toMatch(/No profile of space vis embeds regions/)
  })
  it('caption rerank needs an origin; text rerank of an image search needs a query', () => {
    expect(availability(f({ rerank: 'caption_assisted' }), cat).ok).toBe(false)
    expect(availability(f({ mode: 'image', originAssetId: A, rerank: 'text_query' }), cat).ok).toBe(false)
    expect(availability(f({ mode: 'image', originAssetId: A, rerank: 'text_query', rerankQuery: 'cat' }), cat).ok).toBe(true)
  })
})

describe('rerank state', () => {
  const base: CandidateSet = {
    id: 's',
    candidates: [
      { candidate_id: 'a', ordinal: 0 },
      { candidate_id: 'b', ordinal: 1 },
    ],
    ranking: ['a', 'b'],
    ranking_source: 'retrieval',
    reranks: [],
  }
  it('skipped when not requested', () => {
    expect(rerankState(base).kind).toBe('skipped')
  })
  it('applied when the ranking comes from a succeeded run', () => {
    const s = { ...base, ranking: ['b', 'a'], ranking_source: 'rerank:r1', reranks: [{ id: 'r1', status: 'succeeded' as const, strategy: 'text_query' as const, profile_id: 'rr', scores: [{ candidate_id: 'b', score: 0.9 }] }] }
    expect(rerankState(s).kind).toBe('applied')
    expect(orderedCandidates(s).map((c) => c.candidate_id)).toEqual(['b', 'a'])
    expect(rerankScore(s, 'b')).toBe(0.9)
  })
  it('unavailable on fallback or failure, keeping retrieval order', () => {
    const s = { ...base, reranks: [{ id: 'r1', status: 'fallback' as const, degraded: true, error_code: 'provider_unavailable' }] }
    const st = rerankState(s)
    expect(st.kind).toBe('unavailable')
    expect(st.label).toBe('Rerank unavailable (provider_unavailable): fell back to retrieval order (degraded)')
    expect(rerankScore(s, 'a')).toBeNull()
  })
})
