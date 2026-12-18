// Reuse the authenticated same-origin client and its CSRF/session machinery.
import { api, type Query } from '../../../core/api/client'
import { ApiError } from '../../../core/api/errors'
import { validID, sameRef, bindings, kinds, type Active, type BeforePage, type ClientCounts, type Configuration, type ConfigurationBinding, type ConfigurationProfile, type Credential, type Definition, type DependencyReport, type Draft, type DraftPage, type Kind, type Publication, type Readiness, type Ref, type Requirement, type Resolution, type Selection, type TestRecord, type TestRequest, type UsagePage, type Validation } from './contract'

const root = '/v1/ai/'
export const managedKey = ['managed-ai'] as const
const object = (v: unknown): v is Record<string, unknown> => !!v && typeof v === 'object' && !Array.isArray(v)
const integer = (v: unknown): v is number => typeof v === 'number' && Number.isSafeInteger(v) && v >= 0
const invalid = () => new ApiError({status: 0, code: 'managed_contract_unknown', kind: 'parse', message: 'The server did not return the expected managed AI contract.'})
function path(kind: Kind, id?: string): string {
  if (id !== undefined && !validID(kind, id)) throw invalid()
  return root + kind + (id === undefined ? '' : '/' + encodeURIComponent(id))
}
function check<T>(v: unknown, predicate: (v: Record<string, unknown>) => boolean): T {
  if (!object(v) || !predicate(v)) throw invalid()
  return v as T
}
const isRef = (x: unknown): boolean => object(x) && typeof x.id === 'string' && /^[a-z0-9][a-z0-9._-]{0,63}$/.test(x.id) && integer(x.revision) && x.revision > 0
const isDraft = (x: unknown): x is Draft => object(x) && typeof x.id === 'string' && integer(x.revision) && x.revision > 0 &&
  ['connections', 'models', 'profiles', 'strategies'].includes(String(x.kind)) && object(x.definition) && typeof x.updated_at === 'string' &&
  object(x.definition[{connections:'connection', models:'model', profiles:'profile', strategies:'strategy'}[x.kind as Kind]])
const isConfig = (x: unknown): boolean => object(x) && integer(x.revision) && Array.isArray(x.profiles) && x.profiles.every(p => object(p) && isRef(p.profile) && integer(p.priority)) && Array.isArray(x.strategies) && x.strategies.every(isRef) && Array.isArray(x.bindings) && x.bindings.every(b => object(b) && bindings.includes(b.capability as typeof bindings[number]) && typeof b.auto_first_eligible === 'boolean' && (b.default_profile===undefined || isRef(b.default_profile)) && (b.default_strategy===undefined || isRef(b.default_strategy)))
const isTest = (x: unknown): x is TestRecord => object(x) && integer(x.test_id) && x.test_id > 0 && isRef(x.resource) && isRef(x.connection) && kinds.includes(x.resource_type as Kind) && typeof x.actor === 'string' && typeof x.created_at === 'string' && integer(x.credential_generation) && typeof x.stale === 'boolean' && ['validate','probe','inference'].includes(String(x.mode)) &&
  ['queued','running','passed','failed','inconclusive','canceled'].includes(String(x.status))
const isPage = (x: Record<string, unknown>) => Array.isArray(x.items)
const isBudget = (x: unknown): boolean => object(x) && typeof x.account==='string' && typeof x.available==='boolean' && ['cap_usd','settled_usd','reserved_usd','unresolved_usd','remaining_usd','blocked_reason'].every(k=>typeof x[k]==='string') && ['attempts','max_attempts','open_reservations','unknown_reservations'].every(k=>integer(x[k]))
const get = (p: string, query?: Query, signal?: AbortSignal) => api.get<unknown>(p, {query, signal})
async function credential(ref: Ref, signal?: AbortSignal): Promise<Credential> {
  const x = check<Credential>(await get(path('connections', ref.id) + '/credential', {revision: ref.revision}, signal),
    v => isRef(v.connection) && integer(v.generation) && typeof v.configured === 'boolean' && typeof v.revoked === 'boolean')
  if (!sameRef(x.connection, ref)) throw invalid()
  // Explicit projection: never put arbitrary credential response fields in a query cache.
  return { connection: {id: x.connection.id, revision: x.connection.revision}, generation: x.generation, configured: x.configured, revoked: x.revoked, updated_at: typeof x.updated_at === 'string' ? x.updated_at : undefined }
}

export const managed = {
  async list(kind: Kind, after?: string, signal?: AbortSignal) {
    return check<DraftPage>(await get(path(kind), {after, limit: 20}, signal), v => Array.isArray(v.items) && v.items.every(x => isDraft(x) && x.kind === kind))
  },
  async draft(kind: Kind, ref: Ref, signal?: AbortSignal) {
    return check<Draft>(await get(path(kind, ref.id), {revision: ref.revision}, signal), v => isDraft(v) && v.kind === kind && sameRef(v as unknown as Ref, ref))
  },
  async head(kind: Kind, id: string, signal?: AbortSignal) {
    return check<Draft>(await get(path(kind, id), undefined, signal), v => isDraft(v) && v.kind === kind && v.id === id)
  },
  create: (kind: Kind, id: string, definition: Definition) => api.post<Draft>(path(kind), {body: {id, definition}}),
  revise: (kind: Kind, ref: Ref, definition: Definition) => api.patch<Draft>(path(kind, ref.id), {body: {expected_revision: ref.revision, definition}}),
  remove: (kind: Kind, ref: Ref) => api.del<void>(path(kind, ref.id), {query: {expected_revision: ref.revision}}),
  async revisions(kind: Kind, id: string, before?: number, signal?: AbortSignal) {
    return check<BeforePage<Draft>>(await get(path(kind, id) + '/revisions', {before, limit: 20}, signal), v => Array.isArray(v.items) && v.items.every(x => isDraft(x) && x.kind === kind && x.id === id))
  },
  async dependencies(kind: Kind, id: string, signal?: AbortSignal) {
    return check<DependencyReport>(await get(path(kind, id) + '/dependencies', {limit: 20}, signal),
      v => v.kind === kind && v.id === id && integer(v.head_revision) && typeof v.deletable === 'boolean' && typeof v.truncated === 'boolean')
  },
  credential,
  // Do NOT use TanStack mutations for credentials: their variables retain secrets.
  // Discard the write response, then perform a separate, projected metadata read.
  setCredential: async (ref: Ref, expected_generation: number, api_key: string) => {
    await api.raw<unknown>('PUT', path('connections', ref.id) + '/credential', {body: {revision: ref.revision, expected_generation, api_key}})
  },
  revokeCredential: async (ref: Ref, expected_generation: number) => {
    await api.del<unknown>(path('connections', ref.id) + '/credential', {query: {revision: ref.revision, expected_generation}})
  },
  async tests(before?: number, signal?: AbortSignal) {
    return check<BeforePage<TestRecord>>(await get(root + 'tests', {before, limit: 20}, signal), v => Array.isArray(v.items) && v.items.every(isTest))
  },
  async test(id: number, signal?: AbortSignal) {
    return check<TestRecord>(await get(root + 'tests/' + id, undefined, signal), v => isTest(v) && v.test_id === id)
  },
  async enqueue(kind: Kind, id: string, body: TestRequest, key: string, discover = false) {
    if (discover && (kind !== 'connections' || body.mode !== 'probe')) throw invalid()
    return check<TestRecord>(await api.post<unknown>(path(kind, id) + (discover ? '/discover' : '/test'), {body, headers: {'Idempotency-Key': key}}), isTest)
  },
  cancelTest: (id: number) => api.post<TestRecord>(root + 'tests/' + id + '/cancel'),
  async configuration(defaults = false, signal?: AbortSignal) {
    return check<Configuration>(await get(root + (defaults ? 'defaults' : 'bindings'), undefined, signal), isConfig)
  },
  saveConfiguration: (expected_revision: number, profiles: ConfigurationProfile[], strategies: Ref[], bindings: ConfigurationBinding[]) =>
    api.patch<Configuration>(root + 'bindings', {body: {expected_revision, profiles, strategies, bindings}}),
  saveDefaults: (expected_revision: number, bindings: ConfigurationBinding[]) =>
    api.patch<Configuration>(root + 'defaults', {body: {expected_revision, bindings}}),
  validate: (draft_revision: number) => api.post<Validation>(root + 'configurations/validate', {body: {draft_revision}}),
  resolve: (revision: number, requirement: Requirement, requested: Selection) => api.post<Resolution>(root + 'resolve', {body: {revision, requirement, requested}}),
  async history(before?: number, signal?: AbortSignal) {
    return check<BeforePage<Configuration>>(await get(root + 'configurations/history', {before, limit: 10}, signal), v => Array.isArray(v.items) && v.items.every(isConfig))
  },
  async active(signal?: AbortSignal, runtime = false) {
    return check<Active>(await get(root + (runtime ? 'runtime' : 'configurations/active'), undefined, signal),
      v => isConfig(v.configuration) && integer(v.draft_revision) && Array.isArray(v.observations) && typeof v.runtime_verified === 'boolean')
  },
  publish: (action: 'activate' | 'rollback', source_revision: number, expected_active_revision: number) =>
    api.post<Publication>(root + 'configurations/' + action, {body: {source_revision, expected_active_revision}}),
  async readiness(signal?: AbortSignal) {
    return check<Readiness>(await get(root + 'readiness', undefined, signal), v => typeof v.enabled === 'boolean' && Array.isArray(v.capabilities) && Array.isArray(v.plans) && Array.isArray(v.budget))
  },
  async clients(signal?: AbortSignal) {
    return check<ClientCounts>(await get(root + 'runtime/clients', undefined, signal), v => integer(v.active_revision) && isPage(v))
  },
  async usage(after?: string, signal?: AbortSignal) {
    return check<UsagePage>(await get(root + 'usage', {after, limit: 20}, signal), v=>Array.isArray(v.items)&&v.items.every(isBudget))
  },
}

// Never surface arbitrary server messages for management operations, especially
// credential writes. The shared ApiError supplies a bounded safe code/status.
export function managedError(error: unknown, mutation = false): string {
  if (!(error instanceof ApiError)) return 'Unexpected result. Reload before attempting another operation.'
  const code = /^[a-z0-9_]{1,64}$/.test(error.code) ? error.code : 'unknown'
  if (error.status === 409) return 'Revision conflict or resource in use (' + code + '). Reload and review current state; no automatic overwrite.'
  if (error.status === 401 || error.status === 403) return 'Session or permission unavailable (' + code + ').'
  if (error.status === 404 || error.status === 405 || code === 'not_enabled') return 'Operation unavailable on this server (' + code + ').'
  if (mutation && (error.status === 0 || error.status >= 500 || error.kind === 'parse')) return 'Outcome may be unknown (' + code + '). Read back server state before retrying.'
  return 'Request unavailable or rejected (' + code + ').'
}
