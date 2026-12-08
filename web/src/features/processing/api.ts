// Processing data access. Job truth lives in TanStack Query under
// qk.jobs.*; live updates only invalidate those keys (no second store).
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../core/api/client'
import type {
  FailureList,
  JobList,
  JobSnapshot,
  JobSummary,
  ReviewDecision,
  ReviewItemList,
  EntityChange,
  SystemProviders,
  TransferApproval,
  TransferApprovalResults,
  WritebackIncident,
  WritebackIncidentList,
  WritebackProposal,
  WritebackProposalPage,
} from '../../core/api/types'
import { qk } from '../../core/query/keys'

export const JOB_STATES = ['pending', 'queued', 'running', 'retry_wait', 'cancel_requested', 'succeeded', 'failed', 'canceled', 'superseded'] as const

export function newIdempotencyKey(prefix: string): string {
  const r = crypto.getRandomValues(new Uint8Array(12))
  return `ui-${prefix}-${Array.from(r, (b) => b.toString(16).padStart(2, '0')).join('')}`
}

export function useJobs(p: { state: string; cursor: string; limit: number }) {
  return useQuery({
    queryKey: qk.jobs.list(p),
    queryFn: ({ signal }) => api.get<JobList>('/v1/jobs', { query: { state: p.state || undefined, cursor: p.cursor || undefined, limit: p.limit }, signal }),
    placeholderData: keepPreviousData,
  })
}

export function useJob(id: string) {
  return useQuery({ queryKey: qk.jobs.detail(id), queryFn: ({ signal }) => api.get<JobSnapshot>(`/v1/jobs/${id}`, { signal }), enabled: /^[0-9a-f-]{36}$/i.test(id) })
}

export function useJobFailures(id: string, enabled: boolean) {
  return useQuery({
    queryKey: qk.jobs.failures(id),
    queryFn: ({ signal }) => api.get<FailureList>(`/v1/jobs/${id}/failures`, { query: { limit: 200 }, signal }),
    enabled,
  })
}

export function useJobAction(id: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (action: 'retry' | 'cancel') => api.post<JobSummary>(`/v1/jobs/${id}/${action}`),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: qk.jobs.detail(id) })
      void qc.invalidateQueries({ queryKey: qk.jobs.failures(id) })
      void qc.invalidateQueries({ queryKey: ['jobs', 'list'] })
    },
  })
}

/** POST /v1/assets/{id}/analysis/refresh: an explicit, user-started reprocessing. */
export function useAnalysisRefresh() {
  return useMutation({
    mutationFn: (assetId: string) =>
      api.raw<JobSummary>('POST', `/v1/assets/${assetId}/analysis/refresh`, { headers: { 'Idempotency-Key': newIdempotencyKey('analysis') } }),
  })
}

// ---- review (admin)
export function useReviewItems(state: string) {
  return useQuery({ queryKey: qk.knowledge.review(state), queryFn: ({ signal }) => api.get<ReviewItemList>('/v1/review/items', { query: { state, limit: 100 }, signal }) })
}

export function useReviewDecision() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (p: { id: string; approve: boolean; note: string }) =>
      api.post<ReviewDecision>(`/v1/review/items/${p.id}/${p.approve ? 'approve' : 'reject'}`, { body: p.note ? { note: p.note } : {} }),
    onSettled: () => void qc.invalidateQueries({ queryKey: ['knowledge', 'review'] }),
  })
}

export function useMergeEntities() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (p: { from: string; into: string; note: string }) => api.post<EntityChange>('/v1/review/entities/merge', { body: p.note ? p : { from: p.from, into: p.into } }),
    onSettled: () => void qc.invalidateQueries({ queryKey: ['knowledge'] }),
  })
}

export function useSplitEntity() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (p: { id: string; display_name: string; edge_ids: string[]; note: string }) =>
      api.post<EntityChange>(`/v1/review/entities/${p.id}/split`, {
        body: { display_name: p.display_name, ...(p.edge_ids.length ? { edge_ids: p.edge_ids } : {}), ...(p.note ? { note: p.note } : {}) },
      }),
    onSettled: () => void qc.invalidateQueries({ queryKey: ['knowledge'] }),
  })
}

/** Human correction (admin): a tag, caption or entity observation; the snapshot is rebuilt without any model call. */
export function useCorrection(assetId: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (p: { kind: 'tag' | 'caption' | 'entity_candidate'; value: Record<string, string> }) =>
      api.raw<{ observation_id?: string; rebuild?: { changed?: boolean; snapshot?: { version?: number } } }>('POST', `/v1/assets/${assetId}/observations`, { body: p }),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: qk.knowledge.snapshot(assetId) })
      void qc.invalidateQueries({ queryKey: qk.knowledge.observations(assetId) })
      void qc.invalidateQueries({ queryKey: ['knowledge', 'graph'] })
    },
  })
}

// ---- writeback (admin)
export interface WritebackStatus {
  enabled?: boolean
  revision?: number
  effective_state?: "disabled" | "checking" | "blocked" | "enabled"
  blocked_reason?: string
  requests_by_state?: Record<string, number>
  updated_at?: string
  updated_by?: string
  mode?: string
  production?: boolean
  sending_allowed?: boolean
  requires_verified_cas?: boolean
  allow_unguarded_review_send?: boolean
  booru_instance?: string
  capability?: Record<string, unknown> | null
  open_incidents?: number
  suppressions?: number
  applied_origins?: number
  proposals_by_state?: Record<string, number>
  policy?: Record<string, unknown>
}

export function useWritebackStatus() {
  return useQuery({ queryKey: qk.writeback.status, queryFn: ({ signal }) => api.get<WritebackStatus>('/v1/writeback/status', { signal }) })
}

export function useWritebackSettings() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (enabled: boolean) => api.patch<{enabled: boolean; revision: number}>('/v1/writeback/settings', {body: {enabled}}),
    onSettled: () => qc.invalidateQueries({queryKey: qk.writeback.all}),
  })
}

export function useProposals(p: { state: string; after: string }) {
  return useQuery({
    queryKey: qk.writeback.proposals(p),
    queryFn: ({ signal }) => api.get<WritebackProposalPage>('/v1/writeback/proposals', { query: { state: p.state || undefined, after: p.after || undefined, limit: 50 }, signal }),
    placeholderData: keepPreviousData,
  })
}

export function useProposalDecision() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (p: { id: string; approve: boolean; note: string }) =>
      api.post<WritebackProposal>(`/v1/writeback/proposals/${p.id}/${p.approve ? 'approve' : 'reject'}`, { body: p.note ? { note: p.note } : {} }),
    onSettled: () => void qc.invalidateQueries({ queryKey: qk.writeback.all }),
  })
}

export function useWritebackPlan() {
  return useMutation({
    mutationFn: (assetId: string) => api.post<Record<string, unknown>>(`/v1/assets/${assetId}/writeback/plan`),
  })
}

export function useIncidents(open: boolean) {
  return useQuery({ queryKey: qk.writeback.incidents(open), queryFn: ({ signal }) => api.get<WritebackIncidentList>('/v1/writeback/incidents', { query: { open, limit: 100 }, signal }) })
}

export function useResolveIncident() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (p: { id: string; note: string }) => api.post<WritebackIncident>(`/v1/writeback/incidents/${p.id}/resolve`, { body: p.note ? { note: p.note } : {} }),
    onSettled: () => void qc.invalidateQueries({ queryKey: qk.writeback.all }),
  })
}

// ---- transfer approvals
export function useTransferApproval(assetId: string, enabled: boolean) {
  return useQuery({
    queryKey: qk.transfer(assetId),
    queryFn: ({ signal }) => api.get<TransferApproval>(`/v1/assets/${assetId}/transfer-approval`, { signal }),
    enabled: enabled && /^[0-9a-f-]{36}$/i.test(assetId),
    retry: false,
  })
}

export function useApproveTransfers() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (p: { asset_ids: string[]; note: string }) =>
      api.post<TransferApprovalResults>('/v1/admin/transfer-approvals', { body: p.note ? p : { asset_ids: p.asset_ids } }),
    onSettled: () => void qc.invalidateQueries({ queryKey: ['transfer'] }),
  })
}

// ---- usage (admin; from the provider usage ledger)
export function useProviders(window: string) {
  return useQuery({ queryKey: qk.system.providers(window), queryFn: ({ signal }) => api.get<SystemProviders>('/v1/system/providers', { query: { window }, signal }) })
}
