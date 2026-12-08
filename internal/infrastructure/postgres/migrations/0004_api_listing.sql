-- 0004_api_listing: indexes for the API's job listing.
--
-- GET /v1/jobs pages newest first with a keyset cursor (created_at, id),
-- either for one principal (clients) or across principals (admins).

CREATE INDEX jobs_principal_created_idx ON jobs (principal, created_at DESC, id DESC);
CREATE INDEX jobs_created_idx ON jobs (created_at DESC, id DESC);
