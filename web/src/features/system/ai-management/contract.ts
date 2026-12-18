// Managed AI control-plane contract, pinned to backend 090e7147d4cd8ab445f4c2da981de72dfebd605476e055168750164e2bf71ed4.
// OpenAPI snapshot: web/contracts/managed-ai.openapi.yaml. Inspection,
// usage and client-count objects follow airegistry/inspection.go,
// api/ai_runtime_views.go and core/views; those OpenAPI schemas are opaque.
import type { AIBudgetAccount, AIStatus } from '../../../core/api/types'

export const backendContract = '090e7147d4cd8ab445f4c2da981de72dfebd605476e055168750164e2bf71ed4'
export const kinds = ['connections', 'models', 'profiles', 'strategies'] as const
export type Kind = typeof kinds[number]
export const bindings = ['vision', 'content_rating', 'regions', 'compare', 'embedding', 'semantic', 'affective', 'subject', 'region_embedding', 'enriched', 'rerank'] as const
export type Binding = typeof bindings[number]
export const embeddingBindings: readonly Binding[] = ['embedding', 'semantic', 'affective', 'subject', 'region_embedding', 'enriched']
export interface Ref { id: string; revision: number }
export interface Connection {
  dialect: 'openrouter' | 'openai_compatible'
  target: 'openrouter' | 'groq' | 'litellm' | 'ollama' | 'vllm' | 'openai' | 'custom'
  base_url: string
  auth: 'api_key' | 'none'
  billing: 'reported' | 'estimated' | 'free'
  budget_account_id: string
}
export interface Model { connection: Ref; model_name: string; model_revision: string; bindings: Binding[] }
export interface Prices { snapshot: string; prompt_per_m?: string; completion_per_m?: string; image_per_m?: string; request_usd?: string }
export interface Profile {
  model: Ref; binding: Binding; routing_only?: string[]; prices?: Prices
  vector_space_id?: string; dimensions?: number; temperature?: number; max_output_tokens?: number; top_n?: number
}
export interface Strategy { binding: Binding; primary_profile: Ref }
export interface Definition { connection?: Connection; model?: Model; profile?: Profile; strategy?: Strategy }
export interface Draft extends Ref { kind: Kind; definition: Definition; updated_at: string }
export interface DraftPage { items: Draft[]; next_after?: string }
export interface BeforePage<T> { items: T[]; next_before?: number }
export interface DependencyReport {
  kind: Kind; id: string; head_revision: number; referenced: boolean; registered: boolean
  credential_configured: boolean; deletable: boolean; references: { kind: Kind; ref: Ref }[]; truncated: boolean
}
export interface Credential { connection: Ref; generation: number; configured: boolean; revoked: boolean; updated_at?: string }
export interface ConfigurationProfile { profile: Ref; priority: number }
export interface ConfigurationBinding { capability: Binding; default_profile?: Ref; default_strategy?: Ref; auto_first_eligible: boolean }
export interface Configuration { revision: number; profiles: ConfigurationProfile[]; strategies: Ref[]; bindings: ConfigurationBinding[]; actor?: string; created_at?: string }
export interface Validation { revision: number; valid: boolean; execution_profiles: string[]; runtime_verified: boolean }
export interface Requirement { capability: Binding; contract: string; space?: string; scope?: string; role?: 'query' | 'document' }
export interface Selection { profile?: Ref; strategy?: Ref }
export interface Resolution { release: number; profile: Ref; execution_profile_id: string; strategy: Ref; source: 'explicit' | 'default' | 'strategy' | 'first_eligible' }
export interface Publication { revision: number; source_revision: number; previous_revision: number; action: 'activate' | 'rollback'; runtime_verified: boolean }
export interface Observation { role?: string; instance_id?: string; observed_revision?: number; seen_at?: string; clients?: Record<string, number> }
export interface Active { configuration: Configuration; draft_revision: number; observations: Observation[]; runtime_verified: boolean }
export interface ClientCounts { active_revision: number; items: Observation[] }
export interface UsagePage { items: AIBudgetAccount[]; next_after?: string }
export type Readiness = AIStatus
export type TestMode = 'validate' | 'probe' | 'inference'
export interface TestRequest { expected_revision: number; mode: TestMode; allow_external: boolean; fixture_id?: string; allow_billable?: boolean; test_profile?: Ref }
export interface TestRecord {
  test_id: number; actor: string; resource_type: Kind; resource: Ref; connection: Ref
  credential_generation: number; mode: TestMode; allow_external: boolean; discovery: boolean
  status: 'queued' | 'running' | 'passed' | 'failed' | 'inconclusive' | 'canceled'; stale: boolean
  created_at: string; started_at?: string; finished_at?: string; code?: string; models?: string[]
  fixture_id?: string; allow_billable?: boolean; test_profile?: Ref
  provider_record_id?: string; reservation_id?: string; estimated_usd?: string; cost_usd?: string
  cost_status?: string; settlement?: string; observed_model?: string; duration_ms?: number
}

export function validID(kind: Kind, id: string): boolean {
  return (kind === 'connections' ? /^[a-z][a-z0-9_-]{0,62}$/ : /^[a-z0-9][a-z0-9._-]{0,63}$/).test(id)
}
export function validRef(ref: Ref): boolean {
  return /^[a-z0-9][a-z0-9._-]{0,63}$/.test(ref.id) && Number.isSafeInteger(ref.revision) && ref.revision > 0
}
export function sameRef(a: Ref | undefined, b: Ref | undefined): boolean {
  return !!a && !!b && a.id === b.id && a.revision === b.revision
}
export function refLabel(ref: Ref): string { return ref.id + ' @ ' + ref.revision }
export function toRef(ref: Ref): Ref { return { id: ref.id, revision: ref.revision } }
export function running(t: TestRecord): boolean { return t.status === 'queued' || t.status === 'running' }
