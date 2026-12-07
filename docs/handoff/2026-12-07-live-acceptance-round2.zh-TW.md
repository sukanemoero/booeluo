# booeluo Backend Live Acceptance: Round Two (Afternoon, 2026-12-07)

The owner authorized this round of real-provider testing through OpenRouter. Its scope was the backend API only.

> **Historical record:** this is an English translation retaining the original filename and conditions of the run. For the current deployment path and its verification status, see [Acceptance](../acceptance.md).

**Budget changes:**

- Total cap increased to $10, matching the monthly limit of the OpenRouter key.
- Attempt limit increased from 30 to 300.
- The smoke-phase cap remained $1.
- The ledger and historical records were retained, not reset; free-model calls were still recorded.

**Method:**

- Reuse uploaded images, vectors and analysis results whenever possible. Only one previously unuploaded approved image (fx1) went through the full pipeline.
- Image-transfer approval and privacy rules were unchanged: send only approved images; send text only to the reranker. fx2 deliberately remained unapproved as a negative test.

## 1. Conclusions

| Item | Result |
|---|---|
| Root cause of the previous text-search timeout | Confirmed (section 2). The fix began at `d4ed740`, with an additional duration fix in this round |
| Latency by stage | Measured (section 3). Normal text search took approximately 1.1–1.6 seconds |
| Retrieval fallback when reranking times out | Passed mock end-to-end verification: optional reranking returned 200 with retrieval order; required reranking returned 502 |
| Other rerankers | Three tested, each achieving 4/4 hits. Added reviewed ZDR profile `or-qwen3-rerank-8b-zdr-v1`, used by the live API at the time |
| Full AI pipeline, text, image, hybrid, regions and comparison | All passed live |
| Newly discovered bugs | Two, both fixed with regression tests (section 5) |
| Cost | 68 calls costing $0.014475 this round; cumulative 97/300 attempts, $0.017442 / $10 |

## 2. Root cause of the previous timeout (request ebef9e32)

See section 3.1 of the main handoff for the detailed timeline.

- **Failed attempt:**
  - Binary predating `d4ed740`.
  - Embedding took 631 ms; pgvector retrieval and persistence about 40 ms, both normal.
  - The free Nemotron reranker did not respond and exhausted the 20-second request deadline.
  - The subsequent rerank record write used the expired request context, resulting in 503.
- **Successful retry:**
  - Binary at `d4ed740`, without `0c8a615`.
  - Reranking cut off at 15.1 seconds; response 200.
  - Error recorded as `canceled` and duration as zero.
- **Regression tests:** both cases were reproduced with mocks only, without calling external services.

| Test | Old version `ea4eab2` | `d4ed740` | Final version |
|---|---|---|---|
| `TestSearchSurvivesHungOptionalReranker` | Reproduced `context deadline exceeded` | Passed | Passed |
| `TestCallerDeadlineIsTimeoutWithDuration` | — | Reproduced `canceled` | Passed |
| `TestDecideKeepsDurationOfFailedCall` | — | Reproduced duration zero | Passed |

## 3. Provider and stage latency (live, this round)

Stage timings came from `provider_requests`, `retrieval_candidate_sets`, `rerank_runs` and API logs. The query script was `/tmp/claude/booeluo-rca/stages.sh`.

| Stage / call | n | min | p50 | max |
|---|---|---|---|---|
| Text-query embedding (gemini-embedding-2) | 13 | 516 ms | 600 ms | 1044 ms |
| pgvector retrieval and candidate-set persistence | 14 | 2 ms | 5 ms | 8 ms |
| Image search (stored vectors, no provider call) | 1 | — | 10 ms (whole request) | — |
| Rerank: Nemotron (free, through API) | 3 | 333 ms | 395 ms | 546 ms |
| Rerank: Qwen3-8B ZDR (through API) | 7 | 605 ms | 623 ms | 643 ms |
| Image embedding | 1 | — | 1223 ms | — |
| Vision (qwen4-35b) | 1 | — | 2359 ms | — |
| Region detection (qwen4-35b) | 3 | 1660 ms | 1769 ms | 2115 ms |
| Two-image comparison (qwen4-35b) | 8 | 2297 ms | 2516 ms | 3627 ms |
| Complete text search with reranking (client timing) | 8 | 1.11 s | 1.35 s | 1.61 s |

**Direct reranker comparison:**

- Method: direct `provider-probe` calls with text only. Documents were the adopted captions and tags of four images in the live database, with four queries having known correct answers.
- Costs: actual costs of this round (38 combined Nemotron and Qwen3 calls, four Cohere calls).
- Sample size: four Cohere calls, 12 for each of the other two rerankers.

| Reranker | ZDR | Upstream | n | Top-1 hits | p50 | max | Cost per call |
|---|---|---|---|---|---|---|---|
| `nvidia/nemotron-3.5-rerank-8b:free` | No | Nvidia | 12 | 12/12 | 359 ms | 1023 ms | $0 |
| `qwen/qwen3-reranker-8b` | Yes | PrimeIntellect (or Fireworks) | 12 | 12/12 | 514 ms | 735 ms | Approx. $0.00012 |
| `cohere/rerank-4-fast` | Yes | Azure EU | 4 | 4/4 | 1033 ms | 1449 ms | $0.0022 |

**Nemotron did not exhibit the long tail again in this round.** However, OpenRouter metadata recorded a p99 of approximately 13.4 seconds, and the previous round encountered an actual delay exceeding 19 seconds. Stability was therefore not guaranteed.

**Recommendation at the time:**

- Default to Qwen3 ZDR for its more stable latency and ZDR, at approximately $0.12 per 1,000 searches.
- Retain Nemotron as the free option.

Both profiles were registered; selecting one required changing configuration.

## 4. Live functional acceptance

| Check | Result |
|---|---|
| Full AI pipeline on fx1 (never previously uploaded) | Passed (job `a48178ca`, asset `6e3575bc`). All eight steps succeeded; 55 SSE events |
| Text search with Qwen reranking, four known-answer queries | Top-1 hits 4/4. Vector-only retrieval scored 3/4; reranking moved T4 from second to first |
| Image search | 200, self excluded, 10 ms |
| Image search with caption_assisted reranking | 200, reranking succeeded |
| Hybrid (text and image) | 200 both with and without reranking; reranking succeeded |
| Registered rerank profile not currently used by the API | 200, retrieval-order fallback (`profile_unsupported`) |
| Same case, with reranking required | 502 `rerank_failed`, including the reranking error code |
| Unregistered profile | 400 `invalid_argument`, no calls dispatched |
| Region detection and image comparison | Three successful refreshes: fx3 twice, fx1 once |
| fx2 (external transfer not approved) | Every comparison refused (`transfer_not_approved`), zero dispatches |

**Region detection:**

- fx1: two regions detected (character and face).
- fx3: one region on the first run and two on the second. VLM results are not deterministic.

**Image comparison:**

- Character: all classified `likely_different` (0.95–0.99), consistent with visual inspection.
- Work: see bug 2 in section 5.

**Timeout path (mock-stack end-to-end):**

- Configuration: `C1_MOCK_RERANK_DELAY=30s` caused every reranking call to stall for 30 seconds.
- Full path: HTTP, retrieval, aiwire, budget gate, provider client and mock endpoint.

| Scenario | Result |
|---|---|
| Optional rerank | 200 in 16.0 s, `ranking_source=retrieval`, rerank_runs recorded `fallback` / `timeout` / `transient` |
| Required rerank | 502 in 16.0 s, rerank_runs recorded `failed` / `timeout` |
| provider_requests | `unknown` / `timeout`, duration_ms 15927 |
| No rerank | 59 ms |

## 5. Bugs discovered and fixed

1. **Provider failures without a response recorded duration zero** (`ccd47d5`).
   - Symptom: timed-out rerank calls had `duration_ms` equal to zero.
   - Two causes: the provider client did not record elapsed time for this failure, and the budget gate did not use the duration carried by the error.
   - Regression tests: `TestCallerDeadlineIsTimeoutWithDuration` and `TestDecideKeepsDurationOfFailedCall`.
2. **Image comparison: character differences incorrectly implied a different work** (`e57d672`, policy updated to `acg-compare-policy.v2`).
   - Symptom: comparing fx3 with fx4 and fx5 produced `likely_different` for the work (0.9), although all evidence was about hair color, eyes and hair accessories.
   - The model was itself inconsistent: other rounds classified the same pairs as `likely_same` (0.85–0.95).
   - Policy v2 requires conflicting work-specific evidence (`text_or_logo` or `franchise_marker`) to classify works as different. Otherwise the result is downgraded to inconclusive (`no_work_specific_conflict`). This is symmetric with the existing rule for `likely_same`.
   - Verification: after repeating the live run, both same-work and different-work model judgments correctly became inconclusive when unsupported. Character judgments were unaffected.
   - Regression test: `TestWorkLikelyDifferentNeedsWorkSpecificConflict`.

**Additional improvements** (`8833269`):

- **Reranking cost estimates:** replaced a hard-coded zero with an estimate based on configured prices. The Qwen estimate was about twice the actual cost, conservatively.
- **Configurable profile ID:** the rerank profile ID could be selected in configuration; added reviewed ZDR profile `or-qwen3-rerank-8b-zdr-v1`.
- **API startup check:** at the time, the API refused an unreviewed reranker or a changed definition under an existing ID, for example removing ZDR.

**Test tooling** (`5702c13`): provider-mock gained `-rerank-delay`, enabled in c1-stack by `C1_MOCK_RERANK_DELAY`.

## 6. Test results

| Category | Result |
|---|---|
| gofmt, go vet, go build | Passed |
| Go unit tests (`go test ./...`) | All 98 packages and 1429 tests passed |
| Integration (`make test-integration`, temporary database and NATS A/B, race detector) | All 20 packages passed |
| Mock end-to-end smoke (default Nemotron, no delay) | Passed |
| Live (sections 3 and 4) | All passed |
| Mock timeout end-to-end | Passed |

### 6.1 Integration tests

- **Initial failure:** every test failed within 0.01 seconds because the temporary database `booeluo_it_s6` had been removed during the previous round's cleanup. This was an environment failure, not a code defect.
- **Retry:** created temporary database `booeluo_it_r2`. All 20 packages passed, with no FAIL or SKIP. The database was removed after the run.

## 7. Costs

**This round (ledger line 59 onward):** 68 calls, $0.014475, all `ok`, with no new unknown-cost records.

| Capability | Model | Calls | Cost |
|---|---|---|---|
| Comparison | qwen4-35b-a3b | 8 | $0.002261 |
| Detection | qwen4-35b-a3b | 3 | $0.000350 |
| Embedding | gemini-embedding-2 | 14 | $0.000132 |
| Vision | qwen4-35b-a3b | 1 | $0.000134 |
| Rerank | qwen3-reranker-8b | 23 | $0.002798 |
| Rerank | cohere/rerank-4-fast | 4 | $0.008800 |
| Rerank | Nemotron (free) | 15 | $0 |

**Cumulative:** 97/300 attempts, $0.017442 / $10, with $9.982558 remaining. The two unknown-cost records from the previous round were free Nemotron timeouts, costing $0 in practice.

## 8. Remaining issues and recommendations at the time

1. **Unresponsive reranker:** optional reranking could consume about 16 seconds (20-second limit minus the reserved four seconds). The live reranker p50 was below one second. Consider a 3–5 second limit to speed up degraded responses; this remained a product decision.
2. **One active reranker per API:** requesting a registered but inactive profile fell back to retrieval order (`profile_unsupported`). Switching required a configuration change and restart.
3. **Work identification:** the model rarely supplied work-specific evidence, so work decisions were usually inconclusive. Meaningful work identification would require a changed prompt or another source of work information, such as native Booru copyright tags.
4. **Nondeterministic regions:** the same image produced one region and then two. This is a characteristic of VLM inference; result stabilization was not implemented.
5. **Sandbox ledger concurrency:** only one paid reservation could be active at a time. Concurrent searches using a paid reranker could be refused by the campaign ledger and fall back to retrieval order. This was a sandbox campaign-ledger limitation, requiring a separate production design at the time.
6. **Changes to sandbox files outside the repository:**
   - `env/c1/providers.live.yaml` selected Qwen ZDR. The original Nemotron configuration was backed up at `/tmp/claude/booeluo-rca/providers.live.yaml.nemotron`.
   - `env/c1-stack.sh` gained `C1_MOCK_RERANK_DELAY`.
   - `env/c1-smoke.sh` gained `C1_RERANK_PROFILE`.
7. **Still outstanding from the previous round:** backup/restore drill, topology matrix and Compose acceptance.
