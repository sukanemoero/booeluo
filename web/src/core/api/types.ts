// Named aliases for the generated OpenAPI schema (src/core/api/schema.d.ts,
// regenerate with `pnpm gen:api`). Feature modules import from here, never
// from the generated file directly, so a regenerated contract surfaces as
// type errors in one place.
import type { components, paths } from './schema'

export type Schemas = components['schemas']
export type Paths = paths

export type Session = Schemas['Session']
export type JobState = Schemas['State']
export type JobSummary = Schemas['JobSummary']
export type JobSnapshot = Schemas['JobSnapshot']
export type JobEvent = Schemas['JobEvent']
export type StreamReset = Schemas['StreamReset']
export type StreamEnd = Schemas['StreamEnd']
export type UploadResponse = Schemas['UploadResponse']
export type UploadReceipt = Schemas['UploadReceipt']
export type UploadReceiptList = Schemas['UploadReceiptList']
export type BooruCapabilities = Schemas['BooruCapabilities']
export type BooruOperation = Schemas['BooruOperation']
export type BooruPost = Schemas['BooruPost']
export type BooruPostPage = Schemas['BooruPostPage']
export type BooruPostDetail = Schemas['BooruPostDetail']
export type BooruPostEdit = Schemas['BooruPostEdit']
export type BooruTag = Schemas['BooruTag']
export type BooruPool = Schemas['BooruPool']
export type AssetDetail = Schemas['AssetDetail']
export type RegionSet = Schemas['RegionSet']
export type Region = Schemas['Region']
export type ComparisonRun = Schemas['ComparisonRun']
export type ComparisonPair = Schemas['ComparisonPair']

export type BooruSort = NonNullable<NonNullable<paths['/v1/booru/posts']['get']['parameters']['query']>['sort']>
export type UploadPlan = NonNullable<NonNullable<paths['/v1/uploads']['post']['parameters']['query']>['plan']>
export type MediaVariant = 'original' | 'sample' | 'preview'

export type BooruFavorites =
  paths['/v1/booru/posts/{post_id}/favorites']['get']['responses']['200']['content']['application/json']
export type BooruTagList = paths['/v1/booru/tags']['get']['responses']['200']['content']['application/json']
export type BooruPoolList = paths['/v1/booru/pools']['get']['responses']['200']['content']['application/json']
export type BooruPoolDetail =
  paths['/v1/booru/pools/{pool_id}']['get']['responses']['200']['content']['application/json']
export type RegionSetList = paths['/v1/assets/{id}/regions']['get']['responses']['200']['content']['application/json']
export type ComparisonList =
  paths['/v1/assets/{id}/comparisons']['get']['responses']['200']['content']['application/json']
