// Explore data access. Searches are explicit POSTs (user action only); the
// result is then read back with GET /v1/search/sets/{id}, so revisiting or
// reloading a result never repeats an embedding or rerank request.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../core/api/client'
import type {
  AssetDetail,
  CandidateSet,
  ComparisonList,
  KnowledgeSearchResult,
  ObservationList,
  Projection,
  RegionSetList,
  RerankRun,
  SearchCatalog,
  Snapshot,
  Subgraph,
  UploadReceiptList,
} from '../../core/api/types'
import { qk } from '../../core/query/keys'

export function useCatalog(enabled = true) {
  return useQuery({ queryKey: qk.knowledge.catalog, queryFn: ({ signal }) => api.get<SearchCatalog>('/v1/search/spaces', { signal }), staleTime: 20_000, refetchInterval: 20_000, refetchOnWindowFocus: true, enabled })
}

export function useSearch() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (r: { path: string; body: Record<string, unknown> }) => api.post<KnowledgeSearchResult>(r.path, { body: r.body }),
    onSuccess: (res) => {
      if (res.candidate_set?.id) qc.setQueryData(qk.knowledge.set(res.candidate_set.id), res.candidate_set)
    },
  })
}

export function useCandidateSet(id: string) {
  return useQuery({
    queryKey: qk.knowledge.set(id),
    queryFn: ({ signal }) => api.get<CandidateSet>(`/v1/search/sets/${id}`, { signal }),
    enabled: /^[0-9a-f-]{36}$/i.test(id),
    staleTime: Infinity,
  })
}

export function useRerankSet(id: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: Record<string, unknown>) => api.post<{ rerank?: RerankRun }>(`/v1/search/sets/${id}/rerank`, { body }),
    onSettled: () => void qc.invalidateQueries({ queryKey: qk.knowledge.set(id) }),
  })
}

export function useNeighborhood(id: string, p: { hops: number; maxNodes: number; maxEdges: number; relations: string }) {
  return useQuery({
    queryKey: qk.knowledge.neighborhood(id, p),
    queryFn: ({ signal }) =>
      api.get<Subgraph>(`/v1/graph/nodes/${id}/neighborhood`, {
        query: { hops: p.hops, max_nodes: p.maxNodes, max_edges: p.maxEdges, relations: p.relations || undefined },
        signal,
      }),
    enabled: /^[0-9a-f-]{36}$/i.test(id),
  })
}

export function useProjection(id: string) {
  return useQuery({
    queryKey: qk.knowledge.projection(id),
    queryFn: ({ signal }) => api.get<Projection>(`/v1/atlas/projections/${id}`, { signal }),
    enabled: /^[0-9a-f-]{36}$/i.test(id),
  })
}

export function useCreateProjection() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (b: { space_id: string; scopes: string[] }) => api.post<Projection>('/v1/atlas/projections', { body: b }),
    onSuccess: (p) => {
      if (p.id) qc.setQueryData(qk.knowledge.projection(p.id), p)
    },
  })
}

export function useAsset(id: string) {
  return useQuery({ queryKey: qk.assets.detail(id), queryFn: ({ signal }) => api.get<AssetDetail>(`/v1/assets/${id}`, { signal }), enabled: !!id })
}

export function useRegions(id: string, enabled: boolean) {
  return useQuery({
    queryKey: qk.assets.regions(id),
    queryFn: ({ signal }) => api.get<RegionSetList>(`/v1/assets/${id}/regions`, { query: { limit: 5 }, signal }),
    enabled: !!id && enabled,
  })
}

export function useComparisons(id: string, enabled: boolean) {
  return useQuery({
    queryKey: qk.assets.comparisons(id),
    queryFn: ({ signal }) => api.get<ComparisonList>(`/v1/assets/${id}/comparisons`, { query: { limit: 5 }, signal }),
    enabled: !!id && enabled,
  })
}

export function useSnapshot(id: string, enabled: boolean) {
  return useQuery({
    queryKey: qk.knowledge.snapshot(id),
    queryFn: ({ signal }) => api.get<Snapshot>(`/v1/assets/${id}/snapshot`, { signal }),
    enabled: !!id && enabled,
    retry: false,
  })
}

export function useObservations(id: string, enabled: boolean) {
  return useQuery({
    queryKey: qk.knowledge.observations(id),
    queryFn: ({ signal }) => api.get<ObservationList>(`/v1/assets/${id}/observations`, { query: { limit: 100 }, signal }),
    enabled: !!id && enabled,
  })
}

/** The caller's own uploads, as starting points (origin images). */
export function useMyAssets() {
  return useQuery({
    queryKey: qk.receipts(50),
    queryFn: ({ signal }) => api.get<UploadReceiptList>('/v1/uploads', { query: { limit: 50 }, signal }),
    staleTime: 60_000,
  })
}

export function previewPath(assetId: string | undefined): string | undefined {
  return assetId && /^[0-9a-f-]{36}$/i.test(assetId) ? `/v1/assets/${assetId}/media/preview` : undefined
}
