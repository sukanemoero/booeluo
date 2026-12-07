# booeluo 語意 Booru 交接報告（2026-12-07）

本報告對應 kit `booeluo-claude-kit-2026-12-07` 的 S1–S7。

所有工作都在 sandbox clone（`/tmp/claude/booeluo-runs/r1/repo`）的 `feat/semantic-booru` 分支上完成，從 dev `374a733` 開始共 71 個 commit。

> **後續：** 第二輪 live 後端驗收（Qwen3 ZDR reranker、多圖比較 policy v2、逾時路徑的端到端驗證）見 [`2026-12-07-live-acceptance-round2.zh-TW.md`](2026-12-07-live-acceptance-round2.zh-TW.md)。

## 1. 結論

- **S1–S7 都已實作。** 後端、AI、檢索、區域偵測、多圖比較、回寫、生命週期和完整 UI 都有。
- **用真實圖片跑過 live 驗證。** 透過 OpenRouter 跑了上傳 → 安全檢查 → 儲存 → 屬性 → vision → embedding → 索引 → 搜尋 / rerank，以及區域偵測和多圖比較。第一輪最後一次 live 搜尋用的是 `d4ed740` 建的 binary，不含後來的 `0c8a615`（見第 3.1 節）。含所有修正的版本在第二輪才跑過 live，結果見第二輪報告。
- **預算：**

  | 項目 | 數值 |
  |---|---|
  | 已用嘗試次數 | 29 / 30 |
  | 實際費用 | **$0.002967** |
  | 費用未知的預留 | 2 筆，都是免費 rerank 逾時，所以實際費用為 $0 |

- **部分達成的項目**（細節見第 5 節）：
  - 備份還原演練和拓撲矩陣沒有重跑
  - 沒有 Grafana dashboard
  - 回寫的 Moebooru 防護 patch 還在等你決定
  - ONNX 偵測器延後

## 2. 各階段成果

| 階段 | 內容 | 狀態 |
|---|---|---|
| S1 | 版本化契約（plan、failure、content、vector、evidence），遷移 0001–0014 | 完成 |
| S2 | 選用相依的 runtime、fan-out/fan-in、多組 NATS 後端；上傳安全閘（結構檢查、ClamAV、imagebox 隔離解碼、安全預覽）；影像屬性；provider adapter 和預算帳本；檢索、rerank、融合、graph、Atlas | 完成 |
| S3 / C1 | 真實 vision（qwen4，Featherless，ZDR）、圖片 embedding（gemini-embedding-2，AI Studio）、純文字 rerank（nemotron，免費）、API 可觀測 | 完成，live 驗證通過 |
| S4 | 區域偵測（VLM）、ACG 多圖比較（同角色和同作品分開判斷，允許 inconclusive）、外部傳輸核准 | 完成，live 驗證通過 |
| S5 | 標籤回寫帳本（預設關閉）、生命週期監控（單次 404 不改任何東西，找不到只標 `unknown`）、讀取路徑的隔離檢查 | 完成 |
| S6 | 後端整體驗收（見第 4 節） | 大部分完成 |
| S7a | 給 UI 用的 API：cookie 登入和 CSRF、Booru 操作、有權限檢查的圖片路徑、資產詳情、上傳收據、管理員系統檢視 | 完成 |
| S7b | React/TS UI（`web/`）：Library、Upload、Explore、Processing、System | 完成 |

## 3. live 證據

只用了 5 張核准圖片中的 4 張：fx2、fx3、fx4、fx5。其他 15 張只在本機使用。

| 測試 | 結果 |
|---|---|
| C1：3 張圖跑完整流程 | 通過（job ff3b8698、6fc6088c、f3b5b37e） |
| C2：文字搜尋 + rerank | 通過 |
| S4：fx4、fx5 區域偵測 | 各偵測到 2 個角色區域 |
| S4：fx5 ↔ fx4 比較 | 角色：很可能相同（0.95，未校準）。作品：模型說相同，但缺乏作品層面的證據，判為 inconclusive |
| S4：fx2（沒有核准外傳） | 拒絕，0 次送出 |
| 最終輪：fx3 完整流程 | 處理流程通過（job 8742b799）。第一次文字搜尋 503（request ebef9e32，舊 binary）；換上 `d4ed740` 的 binary 後重查（沒有重新上傳）通過：這張圖排第 1，rerank 被限時後退回檢索排序。當時紀錄的錯誤碼是 `canceled`，不是 `timeout`，因為那個 binary 不含 `0c8a615` |

**live 期間發現並修好的 bug：**
- vision 的 enum 不受上游約束：改成容錯正規化，並記錄來源。
- 比較的 640 token 被截斷：上限改成 1536，設定檔升為新版 `or-qwen4-compare-v2`。
- 比較證據會重複同一條：去重，每個判斷面向最多保留 6 條。
- 慢速 rerank 把整個搜尋拖成 503：rerank 改用獨立時限，失敗時退回原本的檢索排序。

**費用明細：** `/tmp/claude/booeluo-budget/ledger.jsonl`。這個帳本是 append-only，每次呼叫都有預留和結算紀錄。

### 3.1 文字搜尋逾時的根因分析（request ebef9e32）

| 時間（+08） | 事件 |
|---|---|
| 13:00:43.052 | 查詢 embedding 成功，631 ms |
| 13:00:43.730 | pgvector 檢索完成，candidate set `d0fad9b3` 已寫入（4 筆） |
| 13:00:43.770 | 開始呼叫免費 reranker |
| 13:01:03.055 | 到 API 的 20 秒時限，reranker 還沒回應；帳本記為 unknown（另開 context，寫入成功） |
| 13:01:03.057 | `SaveRerankRun` 用的是已過期的請求 context，寫入失敗，回 503。`d0fad9b3` 沒有 rerank_runs 紀錄 |

- **根因：** 選用的 rerank 呼叫用的是整個請求的 context，沒有另外的時限。reranker 不回應時會用光 20 秒，之後連退回排序的紀錄都寫不進去。text embedding、pgvector、candidate set 寫入和帳本結算都沒問題。
- **修正：** `d4ed740` 讓 rerank 最多只能用到請求時限前 4 秒。`0c8a615` 把呼叫端時限用完歸類為 `timeout`。
- **重查（13:02:15–13:02:30）：** binary 在 13:02:12 建置，包含 `d4ed740`，不含 `0c8a615`。rerank 在 15.1 秒被截斷，退回排序的紀錄有寫入，API 在 16.0 秒回 200。紀錄的錯誤碼是 `canceled`。
- **之後發現的問題：** 沒拿到回應就失敗的 provider 請求，`duration_ms` 會記成 0，兩筆 rerank 都是這樣。已在 client 和 budget gate 修正。
- **regression test：** 都用 mock，沒有呼叫外部服務。
  - `TestSearchSurvivesHungOptionalReranker`：在 `ea4eab2` 上會重現 `context deadline exceeded`。
  - `TestCallerDeadlineIsTimeoutWithDuration`：在 `d4ed740` 上會重現 `canceled`。
  - `TestDecideKeepsDurationOfFailedCall`：在 `d4ed740` 上會重現 duration 0。
- **剩餘風險（未修）：**
  - 如果 embedding 加檢索就超過約 15 秒，rerank 只剩 1 秒的下限，還是可能逾時。
  - provider 的 `request_timeout`（60 秒）比 API 的 20 秒長。
  - 每次 live 文字搜尋加 rerank 會用掉 2 次嘗試額度。

## 4. 測試矩陣（最終版本）

| 類別 | 結果 |
|---|---|
| Go build / vet / gofmt | 通過 |
| Go 單元測試和 race 測試 | 74–75 個套件通過（`internal/infrastructure/budget` 會執行 campaign ledger 腳本，最終這輪跳過） |
| 整合測試（臨時資料庫 + NATS A/B） | 20 個套件通過（S6、S7a） |
| E2E（NATS A、B） | 通過 |
| G1 安全（真實 clamd + Moebooru） | 通過 |
| 儲存故障矩陣（含 clamd） | 29/29 |
| 程序級故障 | 14/14 |
| TLS 和驗證失敗路徑 | 11/11 |
| 資料庫權限 | 通過 |
| 回寫（對打過 patch 的 Booru） | 通過，0 筆遺失更新 |
| Web 單元測試（Vitest） | 54/54 |
| Web E2E（Playwright，對 mock stack） | 38 通過，5 個截圖 spec 依設計跳過 |
| live 流程 | 見第 3 節 |

**沒跑的：**
- 備份還原演練
- 拓撲矩陣
- Compose 驗收（要建容器映像，`/tmp` 空間不夠）

## 5. 需要你決定或注意的事

1. **Moebooru 回寫：** 固定版本 `fc5b4e2` 沒有 CAS，所以會遺失更新。加上防護 patch（row lock + expected tags，衝突回 409）後證實 0 遺失，但要改上游 Moebooru。回寫目前預設關閉，正式環境也會拒絕送出。
2. **ONNX 區域偵測器延後：** 模型 606 MB，而且 Ultralytics 有 AGPL 授權問題，見 ADR 0001。目前用 VLM 偵測。
3. **Booru 隱私：** S7a 把「重複圖片隱私規則」延伸到 Booru 頁面。一般使用者只看得到自己上傳的 post 詳情，`md5:` 搜尋限 admin。這比原需求嚴格。共用 Booru 本身還是能被瀏覽，所以只能降低、無法完全杜絕這類洩漏。
4. **Moebooru API key 放在 query string，可能出現在 Rails log。** 另外 `/history` 匿名也看得到。這兩件是上游行為，還沒處理。
5. **ClamAV 病毒碼建於 2026-12-06。** 大約 12-09 會超過 72 小時的有效期限，之後掃描會開始卡住，要定期更新。
6. **compose 容器裡沒有 python3**，campaign ledger 只能在 host 上跑。compose 的 semantic profile 也沒有實際建置和執行過。
7. **Session 存在 API 程序記憶體裡**，重啟就全部登出，多個 replica 之間也不共用。
8. **UI 的已知缺口：**
   - 查詢圖片只能選已上傳的圖。
   - mock 沒有區域空間，所以區域搜尋在 mock 上永遠是空的。
   - 審核佇列在 mock 是空的，approve、reject、merge、split 沒有跑過端到端。
   - Vite 有一個 chunk 超過 500 kB。

## 6. 怎麼跑

```bash
# mock stack + 種子資料（不呼叫任何外部服務）
cd /tmp/claude/booeluo-runs/r1
C1_REGION_MODE=always env/c1-stack.sh up --mock
env/c1-seed-mock.sh 4 seed-x
# UI 開發伺服器（/v1 proxy 到 :55760）
cd repo/web && pnpm install && pnpm dev   # http://127.0.0.1:5173
# 登入：貼上 env/c1/secrets/api_client_token（或 api_admin_token）的內容
env/c1-stack.sh down                     # 跑 Go 測試前一定要關，它們共用 NATS
```

更多說明在 `docs/ui-development.md`、`docs/security.md` 和 `api/openapi.yaml`（`0.2.0-s7a`）。

## 7. 清理

sandbox 全部在 `/tmp/claude/booeluo-runs/r1`，tmpfs 上大約 8 GB：

```bash
/tmp/claude/booeluo-runs/r1/env/c1-stack.sh down
/tmp/claude/booeluo-runs/r1/env/down.sh          # 停掉 r1 隔離 podman 的容器
rm -rf /tmp/claude/booeluo-runs /tmp/claude/booeluo-budget   # 確定不再需要後再刪
```

- **報告：** 報告和截圖另外打包在 `~/booeluo-r1-reports-2026-12-07.tar.gz`。
- **live 資料庫備份：** `r1/tmp/booeluo_c1-pre0022.dump` 和 `booeluo_c1-pre-final.dump`。
- **OpenRouter key：** `/tmp/claude/booeluo/openrouter.secret`（mode 0600）沒有被複製到任何地方。建議你在 OpenRouter 上輪換或刪除這把 key。
