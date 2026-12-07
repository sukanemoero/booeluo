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

// ---- Part 2 (Explore, Processing, System) aliases
export type Step = Schemas['Step']
export type JobList = Schemas['JobList']
export type FailureList = Schemas['FailureList']
export type Failure = FailureList['items'][number]
export type SearchCatalog = Schemas['SearchCatalog']
export type SearchSpace = SearchCatalog['spaces'][number]
export type KnowledgeSearchResult = Schemas['KnowledgeSearchResult']
export type TextSearchRequest = Schemas['TextSearchRequest']
export type ImageSearchRequest = Schemas['ImageSearchRequest']
export type RerankRequest = Schemas['RerankRequest']
export type CandidateSet = Schemas['CandidateSet']
export type Candidate = NonNullable<CandidateSet['candidates']>[number]
export type RerankRun = Schemas['RerankRun']
export type Subgraph = Schemas['Subgraph']
export type GraphNode = NonNullable<Subgraph['nodes']>[number]
export type GraphEdge = NonNullable<Subgraph['edges']>[number]
export type Projection = Schemas['Projection']
export type ProjectionPoint = NonNullable<Projection['points']>[number]
export type Snapshot = Schemas['Snapshot']
export type Observation = Schemas['Observation']
export type ReviewItem = Schemas['ReviewItem']
export type EntityChange = Schemas['EntityChange']
export type TransferApproval = Schemas['TransferApproval']
export type WritebackProposal = Schemas['WritebackProposal']
export type WritebackIncident = Schemas['WritebackIncident']
export type UsageTotals = Schemas['UsageTotals']
export type SystemProviders = Schemas['SystemProviders']
export type AIStatus = Schemas['AIStatus']
export type AICapability = Schemas['AICapability']
export type AIPlan = Schemas['AIPlan']
export type AIBudgetAccount = Schemas['AIBudgetAccount']
export type AIBlockedCode = AICapability['blocked_code']
export type SystemMessaging = Schemas['SystemMessaging']
export type SystemStorage = Schemas['SystemStorage']
export type SystemEvents = Schemas['SystemEvents']
export type SystemHealth = Schemas['SystemHealth']
export type Workers = Schemas['Workers']
export type Instance = Schemas['Instance']
export type ObservationList = paths['/v1/assets/{id}/observations']['get']['responses']['200']['content']['application/json']
export type ReviewItemList = paths['/v1/review/items']['get']['responses']['200']['content']['application/json']
export type ReviewDecision = paths['/v1/review/items/{id}/approve']['post']['responses']['200']['content']['application/json']
export type TransferApprovalResults =
  paths['/v1/admin/transfer-approvals']['post']['responses']['200']['content']['application/json']
export type WritebackProposalPage = paths['/v1/writeback/proposals']['get']['responses']['200']['content']['application/json']
export type WritebackIncidentList = paths['/v1/writeback/incidents']['get']['responses']['200']['content']['application/json']
