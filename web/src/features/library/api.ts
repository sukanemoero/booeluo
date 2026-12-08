// Library data access (Booru BFF + asset detail). Hooks wrap TanStack Query
// with the shared keys; nothing here is global state.
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { api } from '../../core/api/client'
import type {
  AssetDetail,
  BooruCapabilities,
  BooruFavorites,
  BooruPoolDetail,
  BooruPoolList,
  BooruPostDetail,
  BooruPostEdit,
  BooruPostPage,
  BooruSort,
  BooruTagList,
  ComparisonList,
  RegionSetList,
} from '../../core/api/types'
import { qk } from '../../core/query/keys'
import { parseQuery, serializeQuery } from '../../core/tags/tagQuery'

export const SORTS: ReadonlyArray<{ value: BooruSort | ''; label: string }> = [
  { value: '', label: 'Newest (default)' },
  { value: 'id', label: 'Oldest' },
  { value: 'score', label: 'Score, high first' },
  { value: 'score_asc', label: 'Score, low first' },
  { value: 'mpixels', label: 'Largest' },
  { value: 'mpixels_asc', label: 'Smallest' },
  { value: 'landscape', label: 'Landscape' },
  { value: 'portrait', label: 'Portrait' },
  { value: 'change', label: 'Recently changed' },
  { value: 'random', label: 'Random' },
]

export function isSort(s: string | null): s is BooruSort {
  return !!s && SORTS.some((x) => x.value === s)
}

export const PAGE_SIZE = 40
export const MAX_PAGE = 1000

export function useBooruCapabilities() {
  return useQuery({ queryKey: qk.booru.capabilities, queryFn: () => api.get<BooruCapabilities>('/v1/booru'), staleTime: 300_000 })
}

export function usePosts(p: { tags: string; sort: BooruSort | ''; page: number }) {
  const key = { tags: p.tags, sort: p.sort, page: p.page, limit: PAGE_SIZE }
  return useQuery({
    queryKey: qk.booru.posts(key),
    queryFn: ({ signal }) =>
      api.get<BooruPostPage>('/v1/booru/posts', { query: { tags: p.tags, sort: p.sort || undefined, page: p.page, limit: PAGE_SIZE }, signal }),
    placeholderData: keepPreviousData,
  })
}

export function usePost(id: number) {
  return useQuery({
    queryKey: qk.booru.post(id),
    queryFn: ({ signal }) => api.get<BooruPostDetail>(`/v1/booru/posts/${id}`, { signal }),
    enabled: Number.isSafeInteger(id) && id > 0,
  })
}

/** Previous/next post in id order within the current tag query. */
export function fetchNeighbor(id: number, dir: 'prev' | 'next', tags: string): Promise<number | null> {
  const base = parseQuery(tags).filter((t) => t.meta !== 'order' && t.meta !== 'id' && t.meta !== 'limit')
  const q = serializeQuery(base)
  const extra = dir === 'next' ? `id:<${id}` : `id:>${id}`
  return api
    .get<BooruPostPage>('/v1/booru/posts', {
      query: { tags: q ? `${q} ${extra}` : extra, sort: dir === 'next' ? 'id_desc' : 'id', limit: 1, page: 1 },
    })
    .then((r) => r.posts[0]?.id ?? null)
}

export function useFavorites(id: number, enabled: boolean) {
  return useQuery({
    queryKey: qk.booru.favorites(id),
    queryFn: ({ signal }) => api.get<BooruFavorites>(`/v1/booru/posts/${id}/favorites`, { signal }),
    enabled,
  })
}

export function useTagSuggest(prefix: string) {
  const q = prefix.trim().toLowerCase()
  return useQuery({
    queryKey: qk.booru.tags(q),
    queryFn: ({ signal }) => api.get<BooruTagList>('/v1/booru/tags', { query: { q, limit: 10, order: 'count' }, signal }),
    enabled: q.length >= 1 && q.length <= 100 && !/[*?]/.test(q),
    staleTime: 60_000,
  })
}

export function usePools(q: string, page: number) {
  return useQuery({
    queryKey: qk.booru.pools(q, page),
    queryFn: ({ signal }) => api.get<BooruPoolList>('/v1/booru/pools', { query: { q, page }, signal }),
    placeholderData: keepPreviousData,
  })
}

export function usePool(id: number, page: number) {
  return useQuery({
    queryKey: qk.booru.pool(id, page),
    queryFn: ({ signal }) => api.get<BooruPoolDetail>(`/v1/booru/pools/${id}`, { query: { page }, signal }),
    placeholderData: keepPreviousData,
  })
}

export function useAsset(id: string | undefined) {
  return useQuery({
    queryKey: qk.assets.detail(id ?? ''),
    queryFn: ({ signal }) => api.get<AssetDetail>(`/v1/assets/${id}`, { signal }),
    enabled: !!id,
  })
}

export function useRegions(id: string | undefined, enabled: boolean) {
  return useQuery({
    queryKey: qk.assets.regions(id ?? ''),
    queryFn: ({ signal }) => api.get<RegionSetList>(`/v1/assets/${id}/regions`, { query: { limit: 5 }, signal }),
    enabled: !!id && enabled,
  })
}

export function useComparisons(id: string | undefined, enabled: boolean) {
  return useQuery({
    queryKey: qk.assets.comparisons(id ?? ''),
    queryFn: ({ signal }) => api.get<ComparisonList>(`/v1/assets/${id}/comparisons`, { query: { limit: 5 }, signal }),
    enabled: !!id && enabled,
  })
}

export function useEditPost(id: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (edit: BooruPostEdit) => api.patch<BooruPostDetail>(`/v1/booru/posts/${id}`, { body: edit }),
    onSuccess: (post) => {
      qc.setQueryData(qk.booru.post(id), post)
      void qc.invalidateQueries({ queryKey: ['booru', 'posts'] })
    },
  })
}

export function useDeletePost(id: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (reason: string) => api.del<BooruPostDetail>(`/v1/booru/posts/${id}`, { query: { reason } }),
    onSuccess: (post) => {
      qc.setQueryData(qk.booru.post(id), post)
      void qc.invalidateQueries({ queryKey: ['booru', 'posts'] })
    },
  })
}

/** Alt text from the post's tags (or "image <id>"). */
export function altText(p: { id: number; tags: string[] }): string {
  const t = p.tags.slice(0, 8).map((x) => x.replace(/_/g, ' '))
  return t.length ? `Post ${p.id}: ${t.join(', ')}` : `image ${p.id}`
}
