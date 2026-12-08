// Explore search model (pure): explicit modes, what a space allows, the
// exact request each mode sends, and the rerank state shown with every
// result set. No request is ever built implicitly from navigation.
import type { CandidateSet, Candidate, RerankRequest, RerankRun, SearchCatalog, SearchSpace } from '../../core/api/types'

export type Mode = 'text' | 'image' | 'region' | 'hybrid'
export const MODES: ReadonlyArray<{ id: Mode; label: string; hint: string }> = [
  { id: 'text', label: 'Text', hint: 'Describe what you are looking for.' },
  { id: 'image', label: 'Image', hint: 'Start from one of your stored images (its stored vector is the query).' },
  { id: 'region', label: 'Region', hint: 'Match against region crops only (region-scope vectors).' },
  { id: 'hybrid', label: 'Hybrid', hint: 'Text and an origin image, fused by rank (RRF).' },
]

export interface Form {
  mode: Mode
  spaceId: string
  profileId: string
  text: string
  originAssetId: string
  regionOrigin: 'text' | 'image'
  topK: number
  rerank: 'none' | 'text_query' | 'caption_assisted'
  rerankProfile: string
  rerankQuery: string
  rerankRequired: boolean
}

export function queryProfiles(sp: SearchSpace | undefined, scope: string) {
  return (sp?.members ?? []).filter((m) => (m.role === 'query' || m.role === 'both') && m.input_scopes.includes(scope as never))
}

/** Profiles that can embed a text query in this space. */
export function textProfiles(sp: SearchSpace | undefined) {
  return queryProfiles(sp, 'text')
}

export function spaceHasScope(sp: SearchSpace | undefined, scope: 'full' | 'region' | 'text' | 'enriched'): boolean {
  return (sp?.members ?? []).some((m) => m.input_scopes.includes(scope))
}

export interface Availability {
  ok: boolean
  reasons: string[]
  warnings: string[]
}

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

export function availability(f: Form, cat: SearchCatalog | undefined): Availability {
  const reasons: string[] = []
  const warnings: string[] = []
  const sp = cat?.spaces.find((s) => s.id === f.spaceId)
  if (!sp) reasons.push('Choose a vector space.')
  const needsText = f.mode === 'text' || f.mode === 'hybrid' || (f.mode === 'region' && f.regionOrigin === 'text')
  const needsOrigin = f.mode === 'image' || f.mode === 'hybrid' || (f.mode === 'region' && f.regionOrigin === 'image')
  if (needsText) {
    if (!f.text.trim()) reasons.push('Enter search text.')
    if (f.text.length > 2048) reasons.push('Search text is limited to 2048 characters.')
    if (sp && !textProfiles(sp).some((m) => m.profile_id === f.profileId)) reasons.push('This space has no text query profile with that ID.')
  }
  if (needsOrigin) {
    if (!UUID.test(f.originAssetId)) reasons.push('Choose an origin image.')
    if (sp && !sp.members.some((m) => m.role === 'both')) reasons.push('Image-origin search needs a profile with role "both" in this space.')
  }
  if (f.mode === 'region' && sp && !spaceHasScope(sp, 'region')) {
    warnings.push(`No profile of space ${sp.id} embeds regions (input scopes: ${[...new Set(sp.members.flatMap((m) => m.input_scopes))].join(', ')}). A region search here finds nothing.`)
  }
  if (f.rerank !== 'none') {
    if (!f.rerankProfile) reasons.push('Choose a rerank profile.')
    if (f.rerank === 'caption_assisted' && !needsOrigin) reasons.push('Caption-assisted rerank needs an origin image.')
    if (f.rerank === 'text_query' && !needsText && !f.rerankQuery.trim()) reasons.push('Text rerank of an image search needs a rerank query.')
  }
  if (!(f.topK >= 1 && f.topK <= 100)) reasons.push('Results must be between 1 and 100.')
  return { ok: reasons.length === 0, reasons, warnings }
}

type RerankBody = Pick<RerankRequest, 'strategy' | 'profile_id'> & Partial<Pick<RerankRequest, 'query' | 'required'>>

function rerankBody(f: Form): RerankBody | undefined {
  if (f.rerank === 'none') return undefined
  const r: RerankBody = { strategy: f.rerank, profile_id: f.rerankProfile }
  if (f.rerank === 'text_query' && f.rerankQuery.trim()) r.query = f.rerankQuery.trim()
  if (f.rerankRequired) r.required = true
  return r
}

export function buildRequest(f: Form): { path: string; body: Record<string, unknown> } {
  const rerank = rerankBody(f)
  const text = { space_id: f.spaceId, query_profile_id: f.profileId, text: f.text.trim(), top_k: f.topK }
  const image = { space_id: f.spaceId, asset_id: f.originAssetId.toLowerCase(), top_k: f.topK }
  switch (f.mode) {
    case 'text':
      return { path: '/v1/search/text', body: { ...text, ...(rerank ? { rerank } : {}) } }
    case 'image':
      return { path: '/v1/search/image', body: { ...image, ...(rerank ? { rerank } : {}) } }
    case 'region':
      return f.regionOrigin === 'text'
        ? { path: '/v1/search/text', body: { ...text, scopes: ['region'], ...(rerank ? { rerank } : {}) } }
        : { path: '/v1/search/image', body: { ...image, scopes: ['region'], ...(rerank ? { rerank } : {}) } }
    case 'hybrid':
      return { path: '/v1/search/hybrid', body: { text, image, top_k: f.topK, ...(rerank ? { rerank } : {}) } }
  }
}

export type RerankState =
  | { kind: 'skipped'; label: string }
  | { kind: 'applied'; label: string; run: RerankRun }
  | { kind: 'unavailable'; label: string; run?: RerankRun }

/** The rerank state of a candidate set: applied, skipped or unavailable. */
export function rerankState(set: CandidateSet): RerankState {
  const runs = set.reranks ?? []
  const latest = runs[runs.length - 1]
  if (!latest) return { kind: 'skipped', label: 'Rerank skipped: not requested; retrieval order' }
  if (latest.status === 'succeeded' && (set.ranking_source ?? '').startsWith('rerank:'))
    return { kind: 'applied', label: `Rerank applied: ${latest.strategy?.replace(/_/g, ' ')} with ${latest.profile_id}`, run: latest }
  const why = latest.error_code ? ` (${latest.error_code})` : ''
  return {
    kind: 'unavailable',
    label: `Rerank unavailable${why}: ${latest.status === 'fallback' ? 'fell back to retrieval order (degraded)' : 'failed; retrieval order'}`,
    run: latest,
  }
}

/** Candidates in the set's ranking order (rerank order when applied). */
export function orderedCandidates(set: CandidateSet): Candidate[] {
  const all = set.candidates ?? []
  const byId = new Map(all.map((c) => [c.candidate_id, c]))
  const ranked = (set.ranking ?? []).map((id) => byId.get(id)).filter((c): c is Candidate => !!c)
  const rest = all.filter((c) => !(set.ranking ?? []).includes(c.candidate_id ?? '')).sort((a, b) => (a.ordinal ?? 0) - (b.ordinal ?? 0))
  return [...ranked, ...rest]
}

export function rerankScore(set: CandidateSet, candidateId: string | undefined): number | null {
  const st = rerankState(set)
  if (st.kind !== 'applied') return null
  const s = st.run.scores?.find((x) => x.candidate_id === candidateId)
  return s?.score ?? null
}

export function spaceSummary(set: CandidateSet): string {
  return (set.spaces ?? []).map((s) => `${s.origin}: ${s.space_id}${s.query_profile_id ? ` via ${s.query_profile_id}` : ''} (${s.metric})`).join(' · ')
}
