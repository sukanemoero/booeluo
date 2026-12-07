// Query keys for TanStack Query. One factory per area keeps invalidation
// targeted (e.g. qk.booru.post(id) after an edit) and avoids ad-hoc keys.
export const qk = {
  session: ['session'] as const,
  booru: {
    all: ['booru'] as const,
    capabilities: ['booru', 'capabilities'] as const,
    posts: (p: { tags: string; sort: string; page: number; limit: number }) => ['booru', 'posts', p] as const,
    post: (id: number) => ['booru', 'post', id] as const,
    neighbor: (id: number, dir: 'prev' | 'next', tags: string) => ['booru', 'neighbor', id, dir, tags] as const,
    favorites: (id: number) => ['booru', 'favorites', id] as const,
    tags: (q: string) => ['booru', 'tags', q] as const,
    pools: (q: string, page: number) => ['booru', 'pools', q, page] as const,
    pool: (id: number, page: number) => ['booru', 'pool', id, page] as const,
  },
  assets: {
    detail: (id: string) => ['assets', id] as const,
    regions: (id: string) => ['assets', id, 'regions'] as const,
    comparisons: (id: string) => ['assets', id, 'comparisons'] as const,
  },
  jobs: {
    detail: (id: string) => ['jobs', id] as const,
  },
  uploads: {
    receipt: (key: string) => ['uploads', 'receipt', key] as const,
  },
}
