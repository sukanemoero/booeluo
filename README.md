# booeluo

> 自架的個人插畫圖庫與 AI 影像處理系統。
>
> 本頁以 `dev` 目前的實作為準，提供從零開始的本機安裝教學。`main` 為穩定分支，可能沒有本頁描述的全部功能。專案仍在開發中，API、設定與資料庫可能變動。

booeluo 使用 [Moebooru](https://github.com/moebooru/moebooru) 保存原圖及正式標籤，Go 後端負責上傳驗證、背景工作、AI 分析、搜尋與衍生資料；React Web UI 提供操作介面。Processing 與 Moebooru 分別管理自己的資料，透過 HTTP API 整合，不直接修改 Moebooru 的資料庫或原圖目錄。

## 我應該從哪裡開始？

| 你想做什麼 | 請跟著做 |
|---|---|
| 第一次安裝，只想確定系統能跑 | 步驟 1–5（不需要 AI 金鑰） |
| 想真的保存圖片、使用原生圖庫 | 步驟 1–8（推薦先完成） |
| 想使用 booeluo 新版 Web UI | 先完成步驟 1–8，再做步驟 9 |
| 想使用真正的 AI 模型、語意搜尋 | 先完成上述基礎安裝，再閱讀進階設定 |
| 已經有舊版、外部資料庫或重要圖庫 | **不要照新裝教學重建。** 先閱讀[升級與備份](#升級與備份) |

以下假設一台 Linux 電腦、同一位使用者、同一個 Compose 專案、一個內建 PostgreSQL 及一個內建 NATS。資料庫與訊息服務由容器管理，不需要另外手動安裝。

**操作習慣：** 在 Bash 終端機逐步貼上指令。除非特別說明，所有指令都在 repository 根目錄執行；一個區塊成功才繼續下一個。不要為了排除錯誤而刪除資料卷或重新產生密碼。以下示範預設路徑與連接埠；既有設定請勿覆蓋。

## 步驟 1：準備電腦與必要工具

- Linux x86_64（Moebooru 的建置目標為 linux/amd64）。基礎服務的既有安裝文件建議至少 4 GB RAM；包含圖庫建議至少 8 GB，並保留足夠的映像、圖片及掃描暫存磁碟空間。
- Podman（預設）或 Docker，**擇一**，且須有 Docker Compose v2.20.2 或更新版本的相容 provider。不要把舊版 `docker-compose` 或 `podman-compose` 當成已驗證的替代品。
- Bash 4+、GNU make、Git、curl、jq。容器內會建置 Go 程式，基礎安裝不需要在主機另裝 Go、Node.js 或 Python。
- 預設需要本機連接埠 8080（API）、5432（PostgreSQL）、4222（NATS）；圖庫本機瀏覽另用 3000。

如果缺少工具，先用所屬 Linux 發行版的套件管理器安裝，或參照 [Podman 安裝指南](https://podman.io/docs/installation)、[Docker Engine 安裝指南](https://docs.docker.com/engine/install/)及 [Compose 安裝指南](https://docs.docker.com/compose/install/)。

檢查工具（Podman 使用者）：

~~~bash
git --version
make --version
curl --version
jq --version
podman --version
podman compose version
podman info
~~~

Docker 使用者改執行：

~~~bash
docker --version
docker compose version
docker info
export CONTAINER_ENGINE=docker
~~~

看到版本資訊且容器引擎可正常連線才繼續。如果使用 Docker，以後每次開啟新終端機、執行 `make` 前都要重新執行上述 `export`。Podman 使用 rootless 模式時，請用正常登入的 Linux 使用者，不要在同一套資料上混用 `sudo`；健康檢查需要 systemd user session（見[操作手冊](docs/operations.md#rootless-podman)）。

## 步驟 2：下載專案

~~~bash
git clone --branch dev --single-branch https://github.com/sukanemoero/booeluo.git
cd booeluo
git branch --show-current
git rev-parse --short HEAD
~~~

分支應顯示 `dev`。記住這個目錄，後面的 `make` 指令都在這裡執行。已有 checkout 不要再次 clone 到同一目錄；先檢查 `git status` 及備份，依升級流程處理。

可先確認本機連接埠是否已被占用：

~~~bash
ss -ltn
~~~

若 8080、5432、4222 已有其他服務使用，先閱讀 [安裝手冊的 Compose 選項](docs/installation.md#3-set-compose-options-optional)，在本機 `deploy/.env` 中選擇其他連接埠；之後使用對應 URL。不要關閉不認識的服務。本教學以下使用預設值。

## 步驟 3：產生密碼、初始化資料庫與訊息服務

~~~bash
make secrets-init
make bootstrap-plan
~~~

- `secrets-init` 只建立缺少的秘密檔案，不會覆蓋已有密碼。
- `bootstrap-plan` 只列出計畫；預設一個 PostgreSQL、一個 NATS。確認沒有 `REFUSED`，且拓撲正確，才執行：

~~~bash
make bootstrap
~~~

成功會顯示 `bootstrap complete. Next: make compose-up` 或相應的成功訊息。它會啟動內建服務、等待健康檢查並建立 Processing 的資料庫角色。拓撲記錄保存在 `deploy/.bootstrap-state`；一般重啟不需要刪除或重建它。

| 路徑 | 用途 |
|---|---|
| `deploy/secrets/api_client_token` | 一般使用者的 API token |
| `deploy/secrets/api_admin_token` | 管理 API token，權限較高 |
| `deploy/secrets/*password` | 資料庫、NATS 等服務密碼 |
| `deploy/.bootstrap-state` | 這套安裝的拓撲紀錄 |

Token 如同密碼，不要貼到群組、Issue、AI 聊天或 Git commit。

## 步驟 4：啟動 booeluo 後端

~~~bash
make compose-up
~~~

第一次需要下載及建置映像，可能耗時。這個指令會執行資料庫 migration、建立 JetStream streams，啟動 API、Coordinator、Outbox 與基礎 Embedding Worker，等待服務健康。

~~~bash
curl -fsS http://127.0.0.1:8080/health/ready
~~~

應回傳 `{"status":"ready"}`（或包含 ready 狀態的 JSON）。再檢查各元件：

~~~bash
ADMIN=$(cat deploy/secrets/api_admin_token)
curl -fsS http://127.0.0.1:8080/v1/system/health \
  -H "Authorization: Bearer $ADMIN" | jq .status
~~~

預期為 `"ok"`。若不是，不要先跑上傳，請到[故障排除](#故障排除)。

**注意：** 8080 此時是 HTTP API，不是預設就能登入的新版 Web UI。先確認 API 正常，再往下安裝圖庫。

## 步驟 5：用內建測試圖片跑第一個工作

這一步不需要自行準備圖片，也不會呼叫付費 AI。基礎 plan 使用確定性的 mock embedding，只用於驗證工作流程，不代表有語意理解能力。

~~~bash
TOKEN=$(cat deploy/secrets/api_client_token)
JOB=$(curl -fsS -X POST http://127.0.0.1:8080/v1/jobs \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: install-check-1' \
  -d '{"source_key":"images/gradient-4x4.ppm"}' | jq -er '.id')
printf 'Job ID: %s\n' "$JOB"
~~~

應得到非空的 Job ID。接著查詢：

~~~bash
curl -fsS "http://127.0.0.1:8080/v1/jobs/$JOB" \
  -H "Authorization: Bearer $TOKEN" | jq .state
~~~

可能先看到執行中狀態。稍後再執行查詢，直到 `"succeeded"`。若失敗，請將 `jq .state` 改為 `jq` 查看完整工作與各 step 的錯誤。

同一個 `Idempotency-Key` 搭配相同請求會取回原工作，不會因為網路回應遺失而重複建立；不同請求必須使用不同 key。

**到這裡，基礎 Processing 已經可以運作。** 如果只是要測試後端，可以停止於此；此時還沒有永久圖庫。

## 步驟 6：安裝 Moebooru（永久保存圖片）

這是個人圖庫使用者推薦的下一步。Moebooru 會使用自己的 database 與角色；預設共用同一個 PostgreSQL 伺服器，但不共用 Processing 的資料表或登入憑證。

~~~bash
make booru-plan
make booru-secrets-init
make booru-image
make booru-provision
~~~

逐一確認成功。`booru-image` 會建置固定 upstream 版本的映像；`booru-provision` 建立獨立的 Moebooru database 及角色，不需要自行進 PostgreSQL 輸入 SQL。

接下來啟動圖庫、上傳及 metadata worker：

~~~bash
export BOOELUO_MOEBOORU_HOST_PORT=3000
make booru-up
make booru-check
make ingestion-up
make metadata-up
~~~

- `booru-up` 執行原生 migrations、初始帳號設定並啟動 Moebooru。
- `ingestion-up` 同時啟動上傳安全掃描服務 ClamAV 與永久存圖 worker。
- `metadata-up` 啟動讀回標籤等原生資料的 worker。

第一次掃描服務可能需要下載病毒定義。掃描未就緒、定義過舊或驗證失敗時，不應略過安全閘門。

上述 `export` 讓 Moebooru 只在本機 127.0.0.1:3000 提供瀏覽；往後執行相關 `make` 前也要保留這個設定（若不需要原生頁面，可以不設定）。若要永久保留本機選擇，可在自己的 shell 設定中管理這些 export，或每次依本頁重新設定。

## 步驟 7：登入原生圖庫

在同一台電腦的瀏覽器開啟：

**<http://127.0.0.1:3000>**

預設初始管理員名稱是 `booeluo_admin`。在自己的終端機查看登入密碼：

~~~bash
cat deploy/secrets/moebooru_admin_password
~~~

將密碼貼進 Moebooru 的登入頁面，不要貼到其他地方。這是原生 Moebooru 帳號，不是 booeluo API token；另有獨立的 service account 供後端使用，勿以它作為日常登入帳號。

原生註冊目前被停用，初始帳號由部署程序建立。**Moebooru 的原圖路徑本身不具備完整存取控制，請勿將 3000 開放到 LAN、Internet 或公用反向代理。** 若希望在另一台電腦使用，先閱讀安全及 TLS 文件，而不是把 bind address 改成 0.0.0.0。

## 步驟 8：上傳第一張真正保存的圖片

初次驗收請走 booeluo 上傳 API（讓原圖先通過安全閘門），不要用原生 Moebooru 的上傳表單繞過 Processing。

準備一張自己有權使用、且不含敏感資料的 PNG 圖片，複製到 repository 根目錄並命名為 `my-image.png`。預設上限為 16 MiB、16,777,216 pixels。先測一張小圖，不需要 AI 金鑰。

~~~bash
ls -lh my-image.png
TOKEN=$(cat deploy/secrets/api_client_token)
STORE_JOB=$(curl -fsS -X POST \
  'http://127.0.0.1:8080/v1/uploads?plan=p1-storage-v2' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/png' \
  -H 'Idempotency-Key: first-storage-upload-1' \
  --data-binary @my-image.png | jq -er '.id')
printf 'Storage Job ID: %s\n' "$STORE_JOB"
~~~

這個 plan 會保存並驗證圖片，讀取原生 metadata，不呼叫外部 AI。查詢工作：

~~~bash
curl -fsS "http://127.0.0.1:8080/v1/jobs/$STORE_JOB" \
  -H "Authorization: Bearer $TOKEN" | jq '{state,storage,metadata}'
~~~

確認工作成功、storage 顯示已儲存或已驗證的重複圖片，且 metadata 可用；在 Moebooru 瀏覽頁重新整理，核對實際 Post。背景工作未完成時，先查詢狀態，不要反覆上傳或改用新的 idempotency key。不同圖片請改用新的 key。

至此，後端、永久圖庫及 metadata 的最小安裝驗收已完成。

## 步驟 9（選用）：開啟 booeluo 新版 Web UI

> **目前版本的限制：** React UI、Session、Booru BFF 及靜態 UI hosting 已實作，但預設 Compose 沒有啟用完整的瀏覽器配置。單獨執行 `pnpm dev` 不會自動讓後端具備登入或圖庫讀取功能。以下是根據現行設定契約整理的本機 HTTPS 配置範例，尚未完成整套新安裝的 Compose + UI live 驗收。基礎圖庫不依賴本節，遇到問題可以先使用前面已建立的 API 與原生圖庫。

建議初次安裝者先完成步驟 1–8。此例限定同一台 Linux 電腦的瀏覽器、預設秘密目錄與預設 8080 連接埠；不適用已有自訂配置、遠端主機或公開部署。

### 9.1 建置 Web UI

額外需要 Node.js 24、pnpm 10（目前 CI 的前端工具組合）。先依 [Node.js](https://nodejs.org/) 與 [pnpm](https://pnpm.io/installation) 的安裝說明安裝，再執行：

~~~bash
node --version
pnpm --version
make web-install
make web-build
ls -l web/dist/index.html
~~~

成功後 `web/dist/index.html` 應存在。`make web-install` 使用 lockfile，不要為了跳過依賴錯誤任意更新套件版本。

### 9.2 為本機 HTTPS 準備憑證

瀏覽器 Session 使用 Secure、HttpOnly Cookie。容器內 API 監聽 0.0.0.0，即使主機只對 loopback 發布，也不能把 `secure_cookie` 設成 false 來繞過驗證。以下使用 [mkcert](https://github.com/FiloSottile/mkcert#installation) 建立本機信任的憑證；先依其安裝說明裝好工具，再在實際使用瀏覽器的電腦執行：

~~~bash
mkcert -install
mkdir -p deploy/secrets/ui-tls
chmod 700 deploy/secrets
chmod 755 deploy/secrets/ui-tls
mkcert -cert-file deploy/secrets/ui-tls/tls.crt \
  -key-file deploy/secrets/ui-tls/tls.key \
  127.0.0.1 localhost
chmod 644 deploy/secrets/ui-tls/tls.crt deploy/secrets/ui-tls/tls.key
~~~

憑證與金鑰必須能被容器使用者讀取；外層 secrets 目錄維持 700，不要改為公用目錄，也不要把 mkcert 的 CA 私鑰分享給其他人。若瀏覽器尚未信任憑證，完成 mkcert 的信任安裝（可能需要重新啟動瀏覽器），不要忽略憑證警告或改用不安全 Cookie。

### 9.3 建立本機專用設定

這一步不修改版本控制中的預設 YAML。**如果你已經有 `deploy/.env`、`deploy/config/booeluo.local.yaml` 或 `deploy/compose.override.yaml`，不要覆蓋；請手動合併下列設定，或請維護者協助。** 以下區塊只供這份教學的全新預設安裝使用，會拒絕覆蓋這三個檔案。

~~~bash
(
  set -eu
  for f in deploy/.env deploy/config/booeluo.local.yaml deploy/compose.override.yaml; do
    if [ -e "$f" ]; then
      echo "STOP: $f already exists; merge manually, do not overwrite."
      exit 1
    fi
  done
  cp deploy/config/booeluo.compose.yaml deploy/config/booeluo.local.yaml
  sed -i '/^api:$/a\  session:\n    enabled: true\n    secure_cookie: true\n    allow_admin: false\n  booru:\n    enabled: true\n    edits: "off"\n  ui:\n    dir: /opt/booeluo-ui' deploy/config/booeluo.local.yaml
  printf '%s\n' 'BOOELUO_CONFIG_FILE=./config/booeluo.local.yaml' > deploy/.env
  cat > deploy/compose.override.yaml <<'YAML'
services:
  api:
    secrets:
      - moebooru_service_api_key
    volumes:
      - ../web/dist:/opt/booeluo-ui:ro
      - ./secrets/ui-tls:/run/booeluo-ui-tls:ro
    environment:
      BOOELUO_API_TLS_CERT_FILE: /run/booeluo-ui-tls/tls.crt
      BOOELUO_API_TLS_KEY_FILE: /run/booeluo-ui-tls/tls.key
YAML
)
~~~

這三個本機檔案的用途：啟用瀏覽器 Session、只讀 Booru BFF、靜態 UI，並讓 API 容器讀取其 service API key、前端 build 與 TLS 憑證。它們已被 Git 忽略。沒有將管理員的 Booru 密碼掛進 API；原生 Tag 編輯與 AI writeback 仍保持原來的安全限制。

### 9.4 啟動並確認 HTTPS

~~~bash
make bootstrap-plan
make compose-up
curl --cacert "$(mkcert -CAROOT)/rootCA.pem" -fsS \
  https://127.0.0.1:8080/health/ready
~~~

確認 `bootstrap-plan` 無拒絕訊息再執行 `compose-up`，且 HTTPS 回傳 ready。若失敗先看 API log（見故障排除），不要改成公開 HTTP。這一步之後 API 的 URL 是 `https://127.0.0.1:8080`，先前的 HTTP API 範例要使用 HTTPS，curl 可加上上述 `--cacert` 選項。

瀏覽器開啟 **<https://127.0.0.1:8080>**，看到 booeluo 登入畫面後，在自己的終端機查看一般 client token：

~~~bash
cat deploy/secrets/api_client_token
~~~

貼入 UI 登入欄位。登入後先進 Library 確認能看到前一步儲存的圖片；上傳時請明確選擇 `Store + source metadata, no AI (p1-storage-v2)`，不要使用預設的 full analysis plan，並保持 external AI transfer 不勾選。

若需要管理員 UI，僅在此本機 HTTPS 環境中，將 `deploy/config/booeluo.local.yaml` 的 `api.session.allow_admin` 改為 `true`，再用 `make compose-up` 及管理 token 登入。一般使用者不需要管理 token。API 重啟會清空記憶體中的 Session，需要重新登入。

開發 UI 的人也可以使用 Vite proxy；`web/vite.config.ts` 的預設目標是測試堆疊 55760，而不是一般安裝的 8080。請閱讀 [UI 開發手冊](docs/ui-development.md) 設定正確的 `BOOELUO_API` 與 Cookie/TLS，不要混用 localhost 和 127.0.0.1。

## 進階設定：AI、搜尋與新設定系統

先驗證基礎安裝。下列項目**不是**第一次安裝的必做步驟。

| Processing plan | 作用 |
|---|---|
| `p0-embedding-v1` | 暫存或 fixture 的 mock embedding 測試，不永久保存 |
| `p1-storage-v1` | 經安全驗證後永久保存原圖 |
| `p1-storage-v2` | 永久保存原圖並讀回 metadata，不呼叫外部 AI |
| `p2-semantic-v1` / `p2-semantic-v2` | Semantic 分析計畫，需要相應 workers、profiles；v2 綁定 provider profiles |
| `p2-semantic-v3` | v2 加上區域及多圖比較等分析分支 |

### 真實 AI 模型

已實作真實 Vision、Embedding、Reranking、Semantic Snapshot、區域分析、多圖比較、圖譜等能力，部分流程已有 live 驗收。這不等於預設 Compose 已將所有 provider 及預算元件配置完成。

1. 先選擇合適的 AI provider、核對隱私政策、支援的模型/profile、預算及圖片外傳核准。
2. 依 [設定參考](docs/configuration.md)、`deploy/config/booeluo.compose.yaml` 的 `providers` 說明及[語意系統交接](docs/handoff/2026-12-07-semantic-booru.zh-TW.md) 配置 provider 檔案、金鑰 secret、預算帳本與需要的 worker。
3. 先用非敏感測試圖與已審核的 provider 做隔離驗收，確認有成本上限和對帳，再使用自己的圖庫。

`make semantic-up` 是現有 semantic worker 啟動入口，但不是一鍵完成 provider 配置的安裝器。交接文件指出舊的 Python campaign ledger 無法直接在現有 scratch Compose 容器中執行；本次合併的 native budget ledger migration 僅是 schema checkpoint，**尚未替換 provider 執行路徑**。因此不要只填一個 API key、直接啟動付費工作或忽略外傳核准。沒有外傳核准的外部 AI 步驟不應送出。真實 AI 的整套 Compose 部署仍需驗證。

### Tag 回寫與帳號

目前已合併的 dev 仍使用既有 Writeback Ledger：`writeback.mode` 預設 off，production 模式拒絕實際 AI 回寫，既有 Guard Patch 尚非預設 Moebooru 映像。新的「預設自動 OR 追加、API 開關及單次 opt-out」完整功能尚未合併（之前的 writeback 分支只有 CI checkpoint）。請勿為了開啟功能而直接停用 production 防護。

完整 Moebooru 人員帳號整合、自訂 RBAC、個人收藏寫入等仍是後續工作。現有 booeluo 使用 client/admin Token 及可選的瀏覽器 Session，不能將它當成已完成的多使用者帳號系統。

### 新版 root config（預覽）

新版 `booeluoctl` 已提供 read-only 的設定、驗證與規劃功能。它尚未接管本教學的 Compose bootstrap，**不能用 v2 YAML 取代現有部署設定來直接安裝**。

有開發需求才試用（主機須安裝 `go.mod` 所指定的 Go 工具鏈）：

~~~bash
make booeluoctl
make validate CONFIG=configs/booeluo.v2.example.yaml
make plan CONFIG=configs/booeluo.v2.example.yaml
bin/booeluoctl config --config configs/booeluo.v2.example.yaml
~~~

以上指令只檢查及顯示計畫，不代表已啟動服務。詳見 [ADR 0002](docs/adr/0002-root-config-w1-slice.md)。

## 日常使用：停止與重新啟動

如果已完成圖庫安裝，正常停止的順序：

~~~bash
# 若使用過 semantic profile，先執行 make semantic-down
make metadata-down
make ingestion-down
make booru-down
make compose-down
~~~

若只完成步驟 1–5，執行 `make compose-down` 即可。這些停止指令保留資料卷、設定與秘密檔案。

下次從 repository 根目錄重新啟動：

~~~bash
# Docker 使用者：先 export CONTAINER_ENGINE=docker
make compose-up
# 安裝過 Moebooru 且需要原生本機 UI 時：
export BOOELUO_MOEBOORU_HOST_PORT=3000
make booru-up
make ingestion-up
make metadata-up
~~~

基礎安裝者只需第一個 make 指令。不要每次都跑 `booru-image`、重新註冊帳號、刪除 secrets 或重新 provision。若升級版本需要重建映像，應依升級文件操作。

### 升級與備份

**已有重要圖庫時，先備份才更新程式。** 不要把新安裝流程直接用在舊版安裝上，尤其是 P0 時期的資料庫。請閱讀 [Operations: Backup and restore](docs/operations.md#backup-and-restore) 及 [Upgrading from P0](docs/operations.md#upgrading-from-p0)。備份工具會協調暫停寫入、備份資料及圖片，再重啟原服務；恢復應在新的專案先做驗證。備份與 secrets bundle 須分開保存、加密保護。

若只想停止，不要執行 `compose down -v`、`volume rm`、`system prune --volumes` 或刪除 `deploy/.bootstrap-state`／secrets。這些操作可能永久刪除圖庫或令舊資料庫無法登入。

## 故障排除

從第一個出錯的步驟開始檢查。以下用 Bash 選出與 Makefile 相同的容器引擎：

~~~bash
ENGINE=$(printenv CONTAINER_ENGINE || printf podman)
"$ENGINE" compose -f deploy/compose.yaml ps -a
"$ENGINE" compose -f deploy/compose.yaml logs --tail 100 api migrate
~~~

若有本機 override，直接使用 compose 查詢時也要加上 `-f deploy/compose.override.yaml`。Moebooru 的日誌還需使用 `-f deploy/compose.booru.yaml`，例如：

~~~bash
"$ENGINE" compose -f deploy/compose.yaml -f deploy/compose.booru.yaml \
  logs --tail 100 moebooru worker-ingestion worker-metadata clamav
~~~

分享日誌前請移除 token、API key、密碼、私人圖片路徑等資訊。

| 現象 | 先檢查什麼 |
|---|---|
| 找不到 `compose` 或 `--wait`、`depends_on.required` 不支援 | 確認是支援的 Docker Compose v2 provider，而非舊版替代程式 |
| `address already in use` / port allocated | 用 `ss -ltnp` 找出衝突；在 `deploy/.env` 更改對應 host port |
| bootstrap 顯示 `REFUSED` | 以相同設定再跑 `make bootstrap-plan`，閱讀拒絕原因，不刪 state 或 volumes |
| migrate 失敗、Processing roles 未 provision | 先看 migrate log；新裝確認 bootstrap 完成，既有資料依升級／provision 文件操作 |
| Podman 啟動卡在 health check 或找不到服務名稱 | 確認正常登入的 systemd user session、`XDG_RUNTIME_DIR` 與容器 DNS |
| API 連不上或回 503 | 查 `/health/ready` 與 API/migrate log；檢查用的是 HTTP 還是步驟 9 的 HTTPS |
| 回傳 401 | 確認使用正確的 client/admin token，不是 Moebooru 管理密碼 |
| 回傳 403 | 檢查權限、CSRF、Session 或 Origin；不關閉安全檢查 |
| 圖庫仍空白、上傳未完成 | 查看 Job 的 storage、metadata 與 steps；檢查 ingestion、metadata、ClamAV 及 Moebooru |
| 輸入相同 idempotency key 回 409 | key 已屬於不同內容；先查原工作，只有新的請求才換 key |
| Web UI 沒有登入頁、圖庫不可用 | 確認步驟 9 的 UI build、Session/BFF、TLS、service API key 掛載及正確 URL |
| AI 或自動回寫沒有執行 | 先讀進階設定的實作與部署限制，不開啟不安全的回寫或任意啟用付費呼叫 |

更多細節：[完整安裝手冊](docs/installation.md)、[Operations](docs/operations.md)、[Security](docs/security.md)。

## 系統如何運作？

~~~mermaid
flowchart LR
  Browser["Web UI / API client"] --> API["Go API"]
  API --> PG[("Processing PostgreSQL + pgvector")]
  API --> Staging["暫存與工作收據"]
  PG --> Coordinator["Coordinator"]
  Coordinator --> PG
  PG --> Outbox["Outbox"]
  Outbox --> NATS[("NATS JetStream")]
  NATS --> Ingest["安全掃描 / ingestion"]
  NATS --> Metadata["metadata worker"]
  NATS --> AI["embedding / attributes / vision"]
  Staging --> Ingest
  Ingest -->|"HTTP upload + verify"| Booru["Moebooru"]
  Metadata -->|"HTTP read"| Booru
  Booru --> Store[("原圖 / Moebooru database")]
  Ingest --> PG
  Metadata --> PG
  AI --> PG
~~~

- PostgreSQL 是 Processing 工作狀態的權威：job、plan、step、lease、outbox、event、衍生結果與帳本。
- NATS JetStream 負責至少一次的訊息傳遞；worker 使用可重試且 fenced 的提交，避免舊執行覆蓋新結果。
- Moebooru 是原圖與正式 Booru Tag 的權威；原圖驗證成功才進入衍生分析。
- API 提供 REST、SSE、上傳收據及權限控管。網路、AI 或回寫出錯不應導致原圖被重新上傳或任意刪除。

## 專案目前的實作狀態

| 功能 | 現況 |
|---|---|
| P0/P1 工作流程、儲存、安全閘門、metadata | 已實作；既有驗收見 acceptance 與交接 |
| Semantic AI、搜尋、region、comparison、graph、Atlas | S1–S7 已實作，部分真實 provider 驗收已完成；整套 Compose 仍有缺口 |
| Web UI、Token / Session、Booru BFF、媒體與管理頁 | 已實作；預設 Compose 不自動打開完整 UI |
| Writeback Ledger / CAS 防護 | 原有實作，預設 off；新自動 OR 改造尚未合併 |
| Root config v2 / native budget ledger | read-only CLI 與 schema checkpoint；尚非完整 apply 或 native ledger 執行路徑 |
| 完整帳號、RBAC、自訂身分組與個人收藏整合 | 後續擴充，非目前基礎安裝必要功能 |

實作存在不代表每種部署方式都已驗收。請參考[第一輪交接](docs/handoff/2026-12-07-semantic-booru.zh-TW.md)及[第二輪 live 驗收](docs/handoff/2026-12-07-live-acceptance-round2.zh-TW.md)，其中包含仍未完成的整體 Compose、備份還原及拓撲等驗收項目。

## 開發與文件

一般使用者不需要執行測試。開發者請依 `go.mod` 使用指定 Go 版本，並在隔離環境執行：

~~~bash
make fmt-check vet test build
make test-race
make compose-config
make web-install
make web-test web-build
~~~

Integration、E2E、acceptance 需要獨立測試資料庫、broker 及 disposable Moebooru，**不可連到真實圖庫或共用正式 PostgreSQL/NATS**。詳見 [Testing](docs/testing.md)。

| 文件 | 用途 |
|---|---|
| [docs/installation.md](docs/installation.md) | 詳細安裝、內建或外部 PostgreSQL/NATS、儲存選項 |
| [docs/configuration.md](docs/configuration.md) | YAML、環境變數、secrets、Compose override |
| [docs/operations.md](docs/operations.md) | 啟動、bootstrap、健康檢查、TLS、備份與升級 |
| [docs/booru.md](docs/booru.md) | Moebooru 部署、上傳驗證、原生 metadata |
| [docs/ui-development.md](docs/ui-development.md) | React UI、Session、proxy、靜態 hosting |
| [docs/architecture.md](docs/architecture.md) | 工作生命週期及架構 |
| [docs/security.md](docs/security.md) | 威脅模型、安全限制及問題回報 |
| [docs/testing.md](docs/testing.md) / [docs/acceptance.md](docs/acceptance.md) | 測試方式與歷史驗收證據 |
| [api/openapi.yaml](api/openapi.yaml) | HTTP API 契約 |
| [deploy/backup/README.md](deploy/backup/README.md) | 備份、還原、完整性與信任模型 |

主要程式在 `cmd/`、`internal/core/`、`internal/modules/`、`internal/infrastructure/`、`internal/runtime/`；前端位於 `web/`；部署及設定範例在 `deploy/`、`configs/`。詳細架構與安全設計請閱讀上表文件。
