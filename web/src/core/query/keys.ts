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
    all: ['jobs'] as const,
    detail: (id: string) => ['jobs', id] as const,
    list: (p: { state: string; cursor: string; limit: number }) => ['jobs', 'list', p] as const,
    failures: (id: string) => ['jobs', id, 'failures'] as const,
  },
  // Part 2 (Explore, Processing, System)
  knowledge: {
    catalog: ['knowledge', 'catalog'] as const,
    set: (id: string) => ['knowledge', 'set', id] as const,
    neighborhood: (id: string, p: { hops: number; maxNodes: number; maxEdges: number; relations: string }) => ['knowledge', 'graph', id, p] as const,
    projection: (id: string) => ['knowledge', 'projection', id] as const,
    snapshot: (assetId: string) => ['knowledge', 'snapshot', assetId] as const,
    observations: (assetId: string) => ['knowledge', 'observations', assetId] as const,
    review: (state: string) => ['knowledge', 'review', state] as const,
  },
  transfer: (assetId: string) => ['transfer', assetId] as const,
  writeback: {
    all: ['writeback'] as const,
    status: ['writeback', 'status'] as const,
    proposals: (p: { state: string; after: string }) => ['writeback', 'proposals', p] as const,
    incidents: (open: boolean) => ['writeback', 'incidents', open] as const,
  },
  system: {
    health: ['system', 'health'] as const,
    workers: ['system', 'workers'] as const,
    providers: (window: string) => ['system', 'providers', window] as const,
    ai: ['system', 'ai'] as const,
    messaging: ['system', 'messaging'] as const,
    storage: ['system', 'storage'] as const,
    lifecycle: ['system', 'lifecycle'] as const,
    events: (limit: number) => ['system', 'events', limit] as const,
  },
  receipts: (limit: number) => ['uploads', 'receipts', limit] as const,
  uploads: {
    receipt: (key: string) => ['uploads', 'receipt', key] as const,
  },
}
