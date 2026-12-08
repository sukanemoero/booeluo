# booeluo Semantic Booru Handoff Report (2026-12-07)

This report covers S1–S7 of the `booeluo-claude-kit-2026-12-07` kit.

All work was completed on the `feat/semantic-booru` branch in the sandbox clone at `/tmp/claude/booeluo-runs/r1/repo`: 71 commits starting from dev `374a733`.

> **Historical record:** this is an English translation of the original handoff, retaining its original filename and the conditions at the time of the run. For the second live backend acceptance round (Qwen3 ZDR reranker, comparison policy v2 and end-to-end timeout verification), see [2026-12-07-live-acceptance-round2.zh-TW.md](2026-12-07-live-acceptance-round2.zh-TW.md). For subsequent deployment changes, see [Acceptance](../acceptance.md).

## 1. Conclusions

- **S1–S7 were implemented.** The backend, AI, retrieval, region detection, image comparison, writeback, lifecycle handling and full UI were present.
- **Live verification used real images.** OpenRouter was used for upload, security inspection, storage, attributes, vision, embeddings, indexing, search/reranking, region detection and image comparison. The last live search in the first round used a binary built at `d4ed740`, without the later `0c8a615` fix (section 3.1). The second round tested the version containing all fixes.
- **Budget:**

  | Item | Value |
  |---|---|
  | Attempts used | 29 / 30 |
  | Actual cost | **$0.002967** |
  | Reservations with unknown cost | 2, both caused by free reranker timeouts; actual cost was $0 |

- **Partially completed items** (see section 5):
  - The backup/restore drill and topology matrix were not rerun.
  - No Grafana dashboard.
  - The Moebooru writeback guard patch awaited an owner decision.
  - The ONNX detector was deferred.

## 2. Milestone results

| Stage | Contents | Status |
|---|---|---|
| S1 | Versioned contracts (plan, failure, content, vector, evidence), migrations 0001–0014 | Complete |
| S2 | Runtime with optional dependencies, fan-out/fan-in, multiple NATS backends; upload security gate (structural checks, ClamAV, isolated imagebox decoding, safe previews); image attributes; provider adapters and budget ledger; retrieval, reranking, fusion, graph and Atlas | Complete |
| S3 / C1 | Real vision (Qwen4, Featherless, ZDR), image embeddings (gemini-embedding-2, AI Studio), text-only reranking (free Nemotron), API observability | Complete, live verification passed |
| S4 | Region detection (VLM), ACG image comparison (separate character and work decisions, allowing inconclusive results), external-transfer approval | Complete, live verification passed |
| S5 | Tag writeback ledger (off by default), lifecycle monitoring (a single 404 changes nothing; missing items are marked unknown), read-path isolation checks | Complete |
| S6 | Overall backend acceptance (section 4) | Mostly complete |
| S7a | APIs for the UI: cookie login and CSRF, Booru operations, authorized image paths, asset details, upload receipts and administrator system views | Complete |
| S7b | React/TypeScript UI (`web/`): Library, Upload, Explore, Processing and System | Complete |

## 3. Live evidence

Only four of the five approved images were used: fx2, fx3, fx4 and fx5. The other 15 images were used locally only.

| Check | Result |
|---|---|
| C1: full pipeline for three images | Passed (jobs ff3b8698, 6fc6088c, f3b5b37e) |
| C2: text search and reranking | Passed |
| S4: region detection on fx4 and fx5 | Two character regions detected on each image |
| S4: fx5 versus fx4 | Character: likely same (0.95, uncalibrated). Work: model indicated same, but the absence of work-specific evidence made the decision inconclusive |
| S4: fx2 (external transfer not approved) | Refused, zero dispatches |
| Final round: full pipeline on fx3 | Processing passed (job 8742b799). First text search returned 503 (request ebef9e32, old binary). A retry using the `d4ed740` binary, without reuploading, passed: the image ranked first, with retrieval-order fallback after the reranker time limit. The recorded error was `canceled`, not `timeout`, because the binary lacked `0c8a615` |

**Bugs found and fixed during live verification:**

- Upstream vision enum values were not constrained: normalize them tolerantly and record provenance.
- Comparison output was truncated at 640 tokens: increase the limit to 1536 and version the profile as `or-qwen4-compare-v2`.
- Repeated comparison evidence: deduplicate and retain at most six evidence items per decision dimension.
- Slow reranking caused the entire search to return 503: use a separate reranking deadline and fall back to the original retrieval order on failure.

**Cost details:** `/tmp/claude/booeluo-budget/ledger.jsonl`. The campaign ledger was append-only, recording reservation and settlement for each call.

### 3.1 Root cause analysis of the text-search timeout (request ebef9e32)

| Time (+08) | Event |
|---|---|
| 13:00:43.052 | Query embedding succeeded, 631 ms |
| 13:00:43.730 | pgvector retrieval completed; candidate set `d0fad9b3` saved (four entries) |
| 13:00:43.770 | Free reranker call began |
| 13:01:03.055 | API's 20-second deadline reached without a reranker response; ledger recorded unknown using a separate context |
| 13:01:03.057 | `SaveRerankRun` used the expired request context, failed to save, and returned 503. No rerank_runs record existed for `d0fad9b3` |

- **Root cause:** the optional reranker used the entire request context without a separate deadline. An unresponsive reranker exhausted the 20-second limit, leaving no time to persist the fallback result. Text embedding, pgvector, candidate-set persistence and ledger settlement worked correctly.
- **Fix:** `d4ed740` limits reranking to four seconds before the request deadline. `0c8a615` classifies exhaustion of the caller's deadline as `timeout`.
- **Retry (13:02:15–13:02:30):** the binary was built at 13:02:12 with `d4ed740` but without `0c8a615`. Reranking was cut off after 15.1 seconds, the fallback record was saved, and the API returned 200 in 16.0 seconds. The recorded error was `canceled`.
- **Later finding:** provider requests that failed without a response recorded `duration_ms` as zero. Both rerank calls exhibited this problem. Fixed in the client and budget gate.
- **Regression tests:** all used mocks; no external services were called.
  - `TestSearchSurvivesHungOptionalReranker` reproduced `context deadline exceeded` at `ea4eab2`.
  - `TestCallerDeadlineIsTimeoutWithDuration` reproduced `canceled` at `d4ed740`.
  - `TestDecideKeepsDurationOfFailedCall` reproduced duration zero at `d4ed740`.
- **Remaining risks at the time (not fixed):**
  - If embedding and retrieval took more than about 15 seconds, the reranker had only its one-second minimum remaining and could still time out.
  - The provider `request_timeout` (60 seconds) exceeded the API's 20 seconds.
  - Each live text search with reranking consumed two attempts.

## 4. Test matrix (final version of the first round)

| Category | Result |
|---|---|
| Go build / vet / gofmt | Passed |
| Go unit tests and race tests | 74–75 packages passed (`internal/infrastructure/budget` runs the campaign ledger script and was skipped in the final run) |
| Integration tests (temporary database and NATS A/B) | 20 packages passed (S6, S7a) |
| E2E (NATS A and B) | Passed |
| G1 security (real clamd and Moebooru) | Passed |
| Storage fault matrix (including clamd) | 29/29 |
| Process-level failures | 14/14 |
| TLS and authentication failure paths | 11/11 |
| Database privileges | Passed |
| Writeback (patched Booru) | Passed, zero lost updates |
| Web unit tests (Vitest) | 54/54 |
| Web E2E (Playwright, mock stack) | 38 passed; five screenshot specs intentionally skipped |
| Live pipeline | See section 3 |

**Not run:**

- Backup/restore drill.
- Topology matrix.
- Compose acceptance (container images needed to be built; insufficient space in `/tmp`).

## 5. Items requiring attention or a decision

1. **Moebooru writeback:** the pinned `fc5b4e2` version lacks CAS, so updates can be lost. The guard patch (row lock and expected tags, returning 409 on conflict) demonstrated zero lost updates, but modifies upstream Moebooru. At the time, writeback was off by default and production sends were refused.
2. **ONNX region detector deferred:** the model was 606 MB and Ultralytics raised AGPL licensing concerns; see ADR 0001. VLM detection was used instead.
3. **Booru privacy:** S7a extended duplicate-image privacy rules to Booru pages. Ordinary users could see post details only for their own uploads, and `md5:` search was admin-only. This was stricter than the original requirement. The shared Booru itself remained browsable, reducing but not eliminating such leaks.
4. **Moebooru API key in query strings:** the key could appear in Rails logs. In addition, anonymous users could view `/history`. These upstream behaviors were unresolved.
5. **ClamAV signatures:** built on 2026-12-06. Around 2026-12-09 they would exceed the 72-hour freshness limit, blocking scanning until updated. Regular updates are required.
6. **Campaign ledger in Compose:** the containers lacked python3, so the campaign ledger ran only on the host. The Compose semantic profile had not been built and run. This describes the historical campaign deployment; later native-ledger changes are documented in Acceptance.
7. **Sessions:** held in API process memory. Restarting logged everyone out; replicas did not share sessions.
8. **Known UI gaps:**
   - Image queries could select only previously uploaded images.
   - The mock had no region space, so region search in the mock was always empty.
   - The review queue was empty in the mock; approve, reject, merge and split lacked end-to-end coverage.
   - One Vite chunk exceeded 500 kB.

## 6. Historical run commands

These commands refer to the original external sandbox, not a new installation.

```bash
# Mock stack and seed data (no external service calls)
cd /tmp/claude/booeluo-runs/r1
C1_REGION_MODE=always env/c1-stack.sh up --mock
env/c1-seed-mock.sh 4 seed-x
# UI development server (/v1 proxy to :55760)
cd repo/web && pnpm install && pnpm dev   # http://127.0.0.1:5173
# Sign in using env/c1/secrets/api_client_token (or api_admin_token).
env/c1-stack.sh down                     # Stop before Go tests; they share NATS.
```

See `docs/ui-development.md`, `docs/security.md` and `api/openapi.yaml` (`0.2.0-s7a`) for additional details.

## 7. Historical cleanup

The sandbox was under `/tmp/claude/booeluo-runs/r1`, using approximately 8 GB of tmpfs.

```bash
/tmp/claude/booeluo-runs/r1/env/c1-stack.sh down
/tmp/claude/booeluo-runs/r1/env/down.sh          # Stop isolated r1 Podman containers.
rm -rf /tmp/claude/booeluo-runs /tmp/claude/booeluo-budget   # Only after confirming they are no longer needed.
```

- **Reports:** reports and screenshots were archived separately at `~/booeluo-r1-reports-2026-12-07.tar.gz`.
- **Live database backups:** `r1/tmp/booeluo_c1-pre0022.dump` and `booeluo_c1-pre-final.dump`.
- **OpenRouter key:** `/tmp/claude/booeluo/openrouter.secret` (mode 0600) was not copied elsewhere. The original report recommended rotating or deleting this key on OpenRouter.
