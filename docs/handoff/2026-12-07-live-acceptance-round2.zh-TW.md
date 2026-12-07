# booeluo 後端 live 驗收：第二輪（2026-12-07 下午）

這一輪由 owner 授權，用 OpenRouter 做真實環境測試，範圍只有後端 API。

**預算調整：**
- 總上限 $10，等於 OpenRouter key 的月上限。
- 嘗試次數 30 → 300。
- smoke 階段上限維持 $1。
- 帳本和歷史紀錄都保留，沒有重置；免費模型的呼叫照樣記錄。

**做法：**
- 能重用就重用：已上傳的圖、向量和分析結果。只有一張從沒上傳過的核准圖片（fx1）跑了完整流程。
- 圖片外傳核准和隱私規則都沒有改動：只送核准過的圖片，reranker 只送文字，fx2 刻意保持未核准，當作負面測試。

## 1. 結論

| 項目 | 結果 |
|---|---|
| 上一次文字搜尋 timeout 的真正原因 | 已確認（第 2 節）。修正從 `d4ed740` 開始，這一輪又補上 duration 的修正 |
| 各階段延遲 | 已量測（第 3 節）。正常情況下文字搜尋約 1.1–1.6 秒 |
| reranker 逾時時退回檢索結果 | mock 端到端驗證通過：選用 rerank 回 200 並沿用檢索排序；必要 rerank 回 502 |
| 其他 reranker | 測了 3 個，都是 4/4 命中。新增已審核的 ZDR profile `or-qwen3-rerank-8b-zdr-v1`，live API 目前用它 |
| 完整 AI 流程、文字、圖片、Hybrid、區域、多圖比較 | 都在 live 上通過 |
| 新發現的 bug | 2 個，都已修正並補上 regression test（第 5 節） |
| 費用 | 本輪 68 次呼叫，$0.014475。累計 97/300 次，$0.017442 / $10 |

## 2. 上一次 timeout 的根因（request ebef9e32）

詳細時間線見主交接報告第 3.1 節，以下是重點：

- **失敗的那次：**
  - 是 `d4ed740` 之前的 binary。
  - embedding 631 ms，pgvector 檢索加寫入約 40 ms，都正常。
  - 免費 Nemotron reranker 沒有回應，用光了 20 秒的請求時限。
  - 接著寫入 rerank 紀錄時，請求的 context 已經過期，所以回 503。
- **重查通過的那次：**
  - 用的是 `d4ed740` 的 binary，但不含 `0c8a615`。
  - rerank 在 15.1 秒被截斷，回 200。
  - 紀錄的錯誤碼是 `canceled`，duration 是 0。
- **regression test：** 這兩種狀況都已經能重現（見下表），而且只用 mock，沒有呼叫外部服務。

| 測試 | 舊版 `ea4eab2` | `d4ed740` | 現在 |
|---|---|---|---|
| `TestSearchSurvivesHungOptionalReranker` | 重現 `context deadline exceeded` | 通過 | 通過 |
| `TestCallerDeadlineIsTimeoutWithDuration` | — | 重現 `canceled` | 通過 |
| `TestDecideKeepsDurationOfFailedCall` | — | 重現 duration 0 | 通過 |

## 3. Provider 和各階段延遲（live，本輪）

各階段的耗時來自 `provider_requests`、`retrieval_candidate_sets`、`rerank_runs` 和 API log，查詢腳本在 `/tmp/claude/booeluo-rca/stages.sh`。

| 階段／呼叫 | n | min | p50 | max |
|---|---|---|---|---|
| 文字查詢 embedding（gemini-embedding-2） | 13 | 516 ms | 600 ms | 1044 ms |
| pgvector 檢索 + candidate set 寫入 | 14 | 2 ms | 5 ms | 8 ms |
| 以圖搜圖（存好的向量，不呼叫 provider） | 1 | — | 10 ms（整個請求） | — |
| rerank：Nemotron（免費，經 API） | 3 | 333 ms | 395 ms | 546 ms |
| rerank：Qwen3-8B ZDR（經 API） | 7 | 605 ms | 623 ms | 643 ms |
| 圖片 embedding | 1 | — | 1223 ms | — |
| vision（qwen4-35b） | 1 | — | 2359 ms | — |
| 區域偵測（qwen4-35b） | 3 | 1660 ms | 1769 ms | 2115 ms |
| 兩張圖比較（qwen4-35b） | 8 | 2297 ms | 2516 ms | 3627 ms |
| 整個文字搜尋加 rerank（client 端量測） | 8 | 1.11 s | 1.35 s | 1.61 s |

**Reranker 直接比較：**
- 方法：用 `provider-probe` 直接呼叫，只送文字。文件是 live DB 裡 4 張圖實際採用的 caption 和標籤，搭配 4 個各有標準答案的查詢。
- 費用：本輪實際費用（Nemotron 和 Qwen3 合計 38 次呼叫，Cohere 4 次）。
- 樣本數：Cohere 只抽了 4 次，其他各 12 次。

| Reranker | ZDR | 上游 | n | top-1 命中 | p50 | max | 每次費用 |
|---|---|---|---|---|---|---|---|
| `nvidia/nemotron-3.5-rerank-8b:free` | 否 | Nvidia | 12 | 12/12 | 359 ms | 1023 ms | $0 |
| `qwen/qwen3-reranker-8b` | 是 | PrimeIntellect（或 Fireworks） | 12 | 12/12 | 514 ms | 735 ms | 約 $0.00012 |
| `cohere/rerank-4-fast` | 是 | Azure EU | 4 | 4/4 | 1033 ms | 1449 ms | $0.0022 |

**這一輪 Nemotron 沒有再出現長尾。** 不過 OpenRouter metadata 記錄的 p99 約 13.4 秒，上一輪也實際碰到超過 19 秒的情況，所以它的穩定性不能保證。

**建議：**
- 預設改用 Qwen3 ZDR。它比較穩定，有 ZDR，費用每 1000 次搜尋約 $0.12。
- Nemotron 保留為免費選項。

profile 目前都已經登記好，要換哪一個，只要改設定檔就可以。

## 4. live 功能驗收

| 測試 | 結果 |
|---|---|
| 完整 AI 流程，用 fx1（之前從沒上傳過） | 通過（job `a48178ca`，asset `6e3575bc`）。8 個步驟都成功，SSE 55 個事件 |
| 文字搜尋加 Qwen rerank，4 個有標準答案的查詢 | top-1 命中 4/4。只用向量檢索是 3/4，rerank 把 T4 從第 2 名拉到第 1 名 |
| 以圖搜圖 | 200，排除自己，10 ms |
| 以圖搜圖加 caption_assisted rerank | 200，rerank 成功 |
| Hybrid（文字＋圖片） | 有 rerank、沒 rerank 都是 200，rerank 成功 |
| rerank profile 已登記，但 API 目前沒在用 | 200，退回檢索排序（`profile_unsupported`） |
| 同上，但設成 `required` | 502 `rerank_failed`，回應裡帶 rerank 錯誤碼 |
| 沒登記過的 profile | 400 `invalid_argument`，不送出任何呼叫 |
| 區域偵測和多圖比較 | 3 次 refresh 都成功：fx3 兩次、fx1 一次 |
| fx2（沒有核准外傳） | 每次比較都被拒絕（`transfer_not_approved`），0 次送出 |

**區域偵測：**
- fx1 偵測到 2 個區域（character、face）。
- fx3 第一次偵測到 1 個，第二次 2 個。VLM 的結果本來就不固定。

**多圖比較：**
- 角色：都判成 `likely_different`（0.95–0.99）。從圖上看，這是正確的。
- 作品：見第 5 節的 bug 2。

**逾時路徑（mock stack 端到端）：**
- 設定：`C1_MOCK_RERANK_DELAY=30s`，讓每次 rerank 都卡 30 秒。
- 走的完整路徑：HTTP → retrieval → aiwire → budget gate → provider client → mock。

| 情境 | 結果 |
|---|---|
| 選用 rerank | 16.0 秒回 200，`ranking_source=retrieval`，rerank_runs 記為 `fallback` / `timeout` / `transient` |
| 必要 rerank | 16.0 秒回 502，rerank_runs 記為 `failed` / `timeout` |
| provider_requests | `unknown` / `timeout`，duration_ms 15927 |
| 不加 rerank | 59 ms |

## 5. 發現並修正的 bug

1. **provider 請求沒拿到回應就失敗時，耗時記成 0**（`ccd47d5`）
   - 現象：逾時的 rerank，`duration_ms` 是 0。
   - 原因有兩處：provider client 在這種失敗時沒有記下耗時；budget gate 在請求失敗時，也沒有改用錯誤裡帶的耗時。
   - regression test：`TestCallerDeadlineIsTimeoutWithDuration`、`TestDecideKeepsDurationOfFailedCall`。
2. **多圖比較：只有角色上的差異，作品卻被判成不同**（`e57d672`，policy 升為 `acg-compare-policy.v2`）
   - 現象：fx3 和 fx4、fx5 比較時，模型把作品判成 `likely_different`（0.9），但所有證據都是髮色、眼睛、髮飾。
   - 模型本身也不穩定：同樣的組合在其他輪被判成 `likely_same`（0.85–0.95）。
   - v2 的修正：判作品不同，必須有作品層面的衝突證據（`text_or_logo`、`franchise_marker`），否則一律降成 inconclusive（`no_work_specific_conflict`）。這和判 `likely_same` 時原本就有的規則對稱。
   - 驗證：重跑 live 後，作品判斷不論模型說同或不同，都正確地降成 inconclusive；角色判斷不受影響。
   - regression test：`TestWorkLikelyDifferentNeedsWorkSpecificConflict`。

**另外補上的改進**（`8833269`）：
- **rerank 的費用預估：** 原本寫死 0，現在依設定的價格計算。對 Qwen 的預估約為實際費用的 2 倍，偏保守。
- **profile id 可設定：** rerank profile 的 id 可以從設定檔指定，並新增已審核的 ZDR profile `or-qwen3-rerank-8b-zdr-v1`。
- **API 啟動檢查：** 設定的 reranker 不是已審核的 profile，或同一個 id 的定義被改過時，API 會拒絕啟動，例如把 ZDR 拿掉。

**測試工具**（`5702c13`）：provider-mock 加了 `-rerank-delay` 選項，c1-stack 用 `C1_MOCK_RERANK_DELAY` 環境變數開啟。

## 6. 測試結果

| 類別 | 結果 |
|---|---|
| gofmt、go vet、go build | 通過 |
| Go 單元測試（`go test ./...`） | 98 個套件、1429 個測試全部通過 |
| 整合測試（`make test-integration`，臨時 DB + NATS A/B，race） | 20 個套件全部通過 |
| mock 端到端 smoke（預設 Nemotron，不加延遲） | 通過 |
| live（第 3、4 節） | 全部通過 |
| mock 逾時端到端 | 通過 |

### 6.1 整合測試

- **第一次失敗：** 每個測試都在 0.01 秒內失敗，原因是上一輪收尾時刪掉了臨時資料庫 `booeluo_it_s6`，屬於環境問題，不是程式錯誤。
- **重跑：** 另外建了臨時資料庫 `booeluo_it_r2` 再跑一次，20 個套件全部通過，沒有 FAIL，也沒有 SKIP。跑完後已刪除 `booeluo_it_r2`。

## 7. 費用

**本輪（帳本第 59 行以後）：** 68 次呼叫，$0.014475，全部 `ok`，沒有新的「費用未知」紀錄。

| 能力 | 模型 | 次數 | 費用 |
|---|---|---|---|
| 比較 | qwen4-35b-a3b | 8 | $0.002261 |
| 偵測 | qwen4-35b-a3b | 3 | $0.000350 |
| embedding | gemini-embedding-2 | 14 | $0.000132 |
| vision | qwen4-35b-a3b | 1 | $0.000134 |
| rerank | qwen3-reranker-8b | 23 | $0.002798 |
| rerank | cohere/rerank-4-fast | 4 | $0.008800 |
| rerank | nemotron（免費） | 15 | $0 |

**累計：** 97/300 次嘗試，$0.017442 / $10，剩 $9.982558。上一輪留下的 2 筆「費用未知」是免費 Nemotron 逾時造成的，實際費用 $0。

## 8. 剩餘問題和建議

1. **reranker 卡住時，選用 rerank 最多會用掉約 16 秒**（20 秒時限減掉保留的 4 秒）。live 上 rerank 的 p50 不到 1 秒，可以考慮把上限設在 3–5 秒，讓降級時的回應更快。這是產品取捨，等你決定。
2. **API 一次只能用一個 reranker。** 指定一個已登記、但 API 沒在用的 profile 時，會退回原始排序（`profile_unsupported`）。要換 reranker 得改設定並重啟。
3. **作品判斷：** 模型很少給出作品層面的證據，所以實際上作品判斷幾乎都是 inconclusive。要讓作品判斷有意義，得改 prompt 或改用作品資訊的來源（例如 Booru 的 copyright 標籤）。
4. **區域偵測的結果不固定：** 同一張圖兩次分別偵測到 1 個和 2 個區域。這是 VLM 的特性，目前沒有做結果穩定化。
5. **sandbox 帳本限制同時只能有一筆付費預留：** 使用付費 reranker 時，同時進來的搜尋請求會被帳本拒絕，然後退回原始排序。這只影響 sandbox 的 campaign 帳本，正式環境要另外設計。
6. **改了 repo 以外的 sandbox 環境檔：**
   - `env/c1/providers.live.yaml`：現在用 Qwen ZDR。原本的 Nemotron 設定備份在 `/tmp/claude/booeluo-rca/providers.live.yaml.nemotron`。
   - `env/c1-stack.sh`：加了 `C1_MOCK_RERANK_DELAY`。
   - `env/c1-smoke.sh`：加了 `C1_RERANK_PROFILE`。
7. **上一輪留下沒做的：** 備份還原演練、拓撲矩陣、Compose 驗收。
