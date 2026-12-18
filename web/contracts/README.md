# Managed AI contract snapshot

Backend source: [090e7147d4cd8ab445f4c2da981de72dfebd605476e055168750164e2bf71ed4](https://github.com/sukanemoero/booeluo/commit/090e7147d4cd8ab445f4c2da981de72dfebd605476e055168750164e2bf71ed4), `api/openapi.yaml`, blob `db3fff5594e2497a7df211ed11188b18357ddb35de1cac9f75c9dddd77cb4aa5`. This exact snapshot is intentionally under web/, not a modification of the dev backend contract.

The managed AI frontend uses a separate typed adapter (system/ai-management/contract.ts and api.ts) mapped to the pinned schema and the Go inspection/runtime DTOs for opaque object responses. When the backend changes, compare this snapshot with its new pinned OpenAPI and update the adapter and tests together. The existing pnpm gen:api continues to use the integration branch's api/openapi.yaml. Do not replace that file on the UI branch. A snapshot is not deployment evidence.

A successful, shape-checked admin GET on the corresponding route family is used as read-only availability evidence. It is not a guarantee that every mutation or provider action will succeed; deployment gates, permissions and CAS are authoritative. Missing/failed reads disable actions. No mutation is sent to discover support.
