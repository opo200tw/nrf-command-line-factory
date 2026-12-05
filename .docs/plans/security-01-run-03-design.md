# security-01 與 run-03 設計方案：loopback 安全強化與 nrfutil 路徑持久化

公開版說明：這份文件放在公開 repo，尚未修正的項目只保留標題與狀態，省略了弱點細節、利用方式與相關的驗證步驟；完整版留在維護者本機。各項修正合併後再補回細節。

- 對應 ticket：`tickets/security-01-loopback-hardening.md`（GitHub issue #1）、`tickets/run-03-persist-nrfutil-path.md`（GitHub issue #9）
- 日期：2026-12-01
- 狀態：第一批已完成（各節標明）；每次啟動的連線金鑰已合併於 PR 58，Windows 上以另一個一般帳號的實測已在 2026-12-05 完成並通過（只有一個標準帳號，兩個標準帳號之間沒有測）；第二批的 D1 到 D6 已由產品負責人於 2026-12-02 決定（見文末「需要決定的事項」各節的狀態），D1、D2、D3 已合併於 PR 69，D4（不含內附雜湊）、D5 實作於 PR 74；內附雜湊（PR-I）已合併於 PR 84，Windows 實機驗證已於 2026-12-03 完成（見 tickets/security-01-loopback-hardening.md 的進度）；D6 由產品負責人於 2026-12-04 決定不需要綁定，不做

設計者寫設計時只讀了程式碼與文件，沒有改檔、沒有啟動程式，也沒有執行 nrfutil。設計依據的程式版本是 commit 9b5811e（當時的 `origin/main`）。文中標示「推測」的地方是設計者尚未查證的判斷。各節的「狀態」是之後依 main 與待合併分支的程式核對後補上的；已完成項目的實作細節可能與設計文字不同，以程式為準。

## 結論

- 第一批可以直接做的：
  - 拒絕非 loopback 的 `-addr`：已完成（PR #54，loopback 監聽與請求來源檢查）。
  - Host 與 Origin 驗證：已完成（PR #54）。
  - 不再搜尋工作目錄下的 `3rd/`：已完成（PR #48）。
  - CSP 補強：已完成（PR #49）。
  - 上傳工具改存私有的隨機目錄：已完成（PR #59）。
  - 每次啟動的連線金鑰：已合併於 PR 58。
- 第一批出貨後，跨站網頁、DNS rebinding 與對外網卡這幾類存取會被擋下。同機其他帳號對服務的存取控制仍未完成，要等連線金鑰或第二批。
- 第二批真正要決定的只有四件事：上傳功能留不留、developer mode 的形式、正式版的工具來源與 fail closed 的範圍、J-Link 綁定的形式（細項見文末 D1 到 D6）。
- 兩張 ticket 有三處互相衝突，已定案：第 1、2 處依 D4、D5 實作於 PR 74，第 3 處保留內附、雜湊驗證由 PR-I 實作、已合併於 PR 84（見文末「先在 ticket 上定案的三處衝突」）。

## 威脅模型

每一項列出部署情境下是否實際、處理狀態，以及已修項目的程式依據。

### A. 操作員一般瀏覽器裡的惡意網頁對 loopback 發請求（CSRF）

- 是否實際：實際。埠號方面，工廠固定的埠已寫在 README 的參數表；預設的隨機埠也可以被掃描。
- 原本的暴露：`routes()` 沒有任何驗證，跨站網頁可以對本機服務發出有副作用的請求；沒有 CORS 標頭只讓攻擊者讀不到回應，副作用照樣發生。
- 狀態：已完成（PR #54，loopback 監聽與請求來源檢查，`cmd/nrf-factory/guard.go` 的 `requestGuard`）。非 GET 請求必須帶有與實際監聽位址完全相同的 Origin，跨站請求在進到 handler 之前就被拒絕。

### B. DNS rebinding

- 是否實際：實際，比 A 多了「讀得到回應」。
- 原本的暴露：沒有 Host 檢查，rebinding 之後是同源，可以讀寫所有 API。
- 狀態：已完成（PR #54）。`requestGuard` 要求 Host 等於實際監聽的位址。

### C. 點擊劫持（clickjacking）

- 是否實際：中低。
- 原本的暴露：`handleIndex` 的 CSP 沒有 `frame-ancestors`，外部網頁可以把操作畫面嵌在 iframe 裡，誘使操作員點「清除計數」。
- 狀態：已完成（PR #49）。`handleIndex` 的 CSP 已含 `frame-ancestors 'none'`。

### D. 同機的其他帳號或行程

同一帳號的惡意程式不在範圍內，它本來就能做任何事。

- 本機其他帳號對服務的存取控制：對策是每次啟動的連線金鑰，已合併於 PR 58。Windows 上以另一個一般帳號的實測已在 2026-12-05 完成並通過：操作員是內建 Administrator 帳號，新建的標準本機帳號從檔案、行程、網路三方面都拿不到那次啟動的連線金鑰。限制：虛擬機只有一個標準帳號，兩個標準帳號之間沒有測；系統管理員看標準帳號本來就擋不住，不在範圍內。結果見 docs/TESTING.md 總表對應的一列。
- 上傳工具的暫存檔：原本用 `os.TempDir()` 下的固定檔名，開檔沒有 `O_EXCL`，會跟隨 symlink 並 chmod 目標。macOS 的 `TMPDIR` 與 Windows 的 `%TEMP%` 都是各帳號私有，實際上只剩同帳號能利用。狀態：已完成（PR #59），見 B1-6。
- 工作目錄下的 `3rd/`：`bundledNRFUtilDirs` 原本包含工作目錄下的 `3rd`，`prepareBundled` 還會 chmod 並移除 `com.apple.quarantine`，從下載資料夾或共用資料夾啟動就會執行那裡的 `3rd/nrfutil`。狀態：已完成（PR #48），見 B1-2。

### E. 對外網卡

- 是否實際：只要有人在 `-addr` 填 `0.0.0.0` 就成立。
- 原本的暴露：`main` 把 `-addr` 的值直接交給 `net.Listen`，沒有檢查。
- 狀態：已完成（PR #54，loopback 監聽與請求來源檢查）。`main` 在 Listen 之前呼叫 `validateListenAddr`，Listen 之後再以 `checkBoundAddr` 確認實際位址是 loopback。

### F. 惡意 .hex

- 是否實際：對主機影響低。
- 依據：`handleFlash` 用 `os.CreateTemp`（隨機檔名、`O_EXCL`、0600）；檔名只用於顯示（`safeFilename`），前端只用 `textContent`（`appendLog`）。風險在產品端（燒錯或燒到惡意韌體），屬於 flash-01 與 flash-02 的範圍。

### G. 惡意的 nrfutil（上傳或 `NRFUTIL_PATH`）

- 狀態：第二批，已決定（產品負責人 2026-12-02）。D1、D2、D3 已合併於 PR 69；D4（不含內附雜湊）、D5 實作於 PR 74；內附雜湊（PR-I）已合併於 PR 84，Windows 實機驗證已於 2026-12-03 完成。

### H. 接錯 J-Link

- 屬營運問題，不是攻擊。狀態：已決定：2026-12-02 v1.3.0 不做，2026-12-04 不需要綁定、不做（D6）。

### 不依賴的瀏覽器防護

推測，需要查證：Chrome 近期的 Local Network Access 會讓公開網站存取 loopback 時跳出權限提示。這能降低 A 的風險，但操作員的預設瀏覽器不一定是 Chrome，而且操作員可能直接按允許。本設計不依賴它。

## 第一批：不需要產品決策

### B1-1 拒絕非 loopback 的監聽位址（對應 ticket 背景的補充 1）

狀態：已完成（PR #54，loopback 監聽與請求來源檢查）。實作另外拒絕埠 80，並在 Listen 之後以 `checkBoundAddr` 再確認一次。

- 改哪裡：新增 `validateListenAddr`（接收位址字串，回傳錯誤），放在新檔 `cmd/nrf-factory/guard.go`。`main` 在 `net.Listen` 之前呼叫；可以順便移到 `preflight` 之前，run-02 也想要埠的錯誤先出現。
- 規則：
  - 用 `net.SplitHostPort` 拆出 host。
  - 接受 `localhost`，以及 `net.ParseIP` 解析後 `IsLoopback()` 成立的位址（`127.0.0.0/8`、`::1`）。
  - host 為空（`:17832`）、`0.0.0.0`、`::`、區網 IP、其他主機名稱一律拒絕。訊息用中文，程式以 exit 2 結束。
- 測試：表格測試，`127.0.0.1:0`、`[::1]:0`、`localhost:17832` 通過；`:17832`、`0.0.0.0:1`、`[::]:1`、`192.168.1.5:1`、`example.com:1` 被拒。
- 文件：README 參數表的 `-addr` 一列，以及 `docs/INSTALL-AND-RUN.md` 參數表的 `-addr` 一列，寫明「只接受 loopback」。

### B1-2 不再搜尋工作目錄下的 `3rd/`（補充 3）

狀態：已完成（PR #48）。

- 改哪裡：`bundledNRFUtilDirs` 移除 `os.Getwd()` 那一項，只保留執行檔目錄下的 `3rd` 與執行檔目錄上一層的 `3rd`。release 的 zip 結構是 `dist/nrf-factory*` 加 `3rd/`，走的是上一層的 `3rd`，不受影響。
- 對開發者的影響：
  - `go run ./cmd/nrf-factory` 找不到 `3rd/`，會退回 PATH；`make build` 的 `dist/nrf-factory` 不受影響。
  - Playwright 的 `tests/.bin/nrf-factory` 原本經工作目錄用到 repo 的 `3rd/`，之後改用 PATH 上的 nrfutil 或回報找不到；real-backend 測試本來就兩種都接受。
- 測試：
  - `resolve_nrfutil_test.go` 的 `TestResolveNRFUtilFallsBackToBundledCopy` 與 `TestResolveNRFUtilPrefersEnvironmentVariable` 都靠 `chdirForTest` 加工作目錄下的 `3rd` 建立測試資料，必須改寫。
  - 建議加一個測試用的接縫：套件層級變數 `executablePath`，預設為 `os.Executable`，讓測試指定 exe 的位置。
  - 新增 `TestResolveNRFUtilIgnoresWorkingDir3rd`。

### B1-3 Host 與 Origin 驗證（防 DNS rebinding 與跨站請求，對應 AC1 的前半與 AC2）

狀態：已完成（PR #54，loopback 監聽與請求來源檢查）。實作的規則以 `guard.go` 的 `requestGuard` 為準，與下表的細節不完全相同（例如 Host 比對與 HEAD 的處理）。

- 放在哪裡：在 `guard.go` 寫 `serverHandler`，回傳以 `requestGuard` 包住 `a.routes()` 的 handler。`main` 建立 `http.Server` 時的 Handler 改用它。
- 不要放進 `routes()`：`httptest.NewRequest` 的預設 Host 是 `example.com`，而 `concurrency_test.go`、`handlers_method_test.go`、`security_headers_test.go` 都直接打 `routes()`。guard 放在外層，這三個檔就不用改。
- authority：取 `listener.Addr().String()`，在 Listen 之後才算。這樣 `:0` 會變成實際埠，IPv6 會是 `[::1]:p`；`-addr localhost:…` 也會變成 `127.0.0.1:p`，與印出的網址一致。

設計時的規則：

| 請求 | Host | Origin | 對應 |
|---|---|---|---|
| 所有路徑 | 必須等於 authority（主機名不分大小寫）；空的、`localhost:p`、其他網域都拒絕 | 不適用 | AC2 |
| GET 或 HEAD（`/`、`/api/state`） | 同上 | 沒有 Origin 時放行（同源 GET 的 fetch 和導覽都不帶 Origin）；有的話必須完全等於 `http://` 加上 authority | 不適用 |
| 其他方法（所有 `/api/*` 的 POST，以及 OPTIONS） | 同上 | 必須存在，且完全等於 `http://` 加上 authority。`null`、其他埠、`https://`、缺少 Origin 一律拒絕 | AC1「精確 Origin、拒絕 cross-site 與 Origin: null」 |

- 拒絕時：回 403 JSON，內容是一個 `error` 欄位。在讀 body 之前就擋下，所以不會建立暫存檔，也不會進到 busy。
- 不加 CORS 標頭，也不檢查 `Sec-Fetch-Site`（見「不建議做的項目」）。
- 前端：這個 PR 不需要改前端。依 Fetch 規範，瀏覽器對同源的非 GET 請求也會帶 Origin；`fetch` 預設的 `credentials` 與 `mode` 已經符合。

Go 測試（新增 `guard_test.go`）：

- Host 表格；Origin 表格（含 `null`、缺少 Origin、`http://127.0.0.1:<另一埠>`、`https://…`）；GET `/api/state` 沒有 Origin 時通過。
- 被拒的變更型請求不會進到 handler：不寫檔、不進 busy、計數不變。
- `TestServerHandlerIsGuarded`：對 `serverHandler` 回傳的 handler 送 Host `example.com`，預期 403，證明正式的接線有包上 guard。
- `stop_process_unix_test.go`：其中送 POST 的 `http.Post` 呼叫要加上 `Origin` 標頭，值為 `app.url`。

### B1-4 每次啟動的連線金鑰（AC1 的 token 部分）

狀態：已合併於 PR 58（產品負責人先前決定不進 v1.2.0）。設計內容與驗證步驟省略。

### B1-5 CSP 與回應標頭（AC8）

狀態：已完成（PR #49）。

`handleIndex` 回應的 CSP 改成以下指令：

- `default-src`：`'self'`
- `script-src`：`'self'` 與 `'unsafe-inline'`
- `style-src`：`'self'` 與 `'unsafe-inline'`
- `connect-src`：`'self'`
- `img-src`：`'self'`
- `object-src`：`'none'`
- `base-uri`：`'none'`
- `frame-ancestors`：`'none'`
- `form-action`：`'none'`

說明與測試：

- `index.html` 沒有 `form`、`img` 元素，也沒有 `data:` 或外部資源（設計者已 grep），所以移除 `data:` 並加上 `form-action 'none'` 是安全的。
- 另加 `Referrer-Policy: no-referrer`。成本很低。
- 測試：更新 `security_headers_test.go` 期望的字串。real-backend 的 Playwright 測試監聽 console，斷言沒有 CSP 違規。

### B1-6 上傳工具改存私有目錄（AC4；AC3 的「不無條件 chmod」部分）

狀態：已完成（PR #59）。實作見 main 的 `storeUploadedTool`、`verifyToolFile`、`removeToolDir` 與 `tempfiles.go`；接受的檔頭清單以 `toolMagics` 為準。

把 `saveToolBinary` 改成 `app` 的方法 `storeUploadedTool`：接收上傳內容的 reader，回傳路徑、SHA-256 與錯誤。

- 目錄：第一次上傳時才以 `os.MkdirTemp` 建立私有目錄（Unix 為 0700；Windows 的 `%TEMP%` 本身就是該帳號私有），路徑存在 `a.toolDir`。
- 檔案：在該目錄用 `os.CreateTemp` 建立隨機檔名的檔案，保證 `O_EXCL`。副檔名固定：Windows 一律 `.exe`，其他平台為空。原本的程式沿用上傳檔的副檔名。
- 寫入：邊寫邊算 SHA-256。Unix 上只對這個 fd 做 `f.Chmod`，權限 0700，移除原本那行無條件把路徑 chmod 成 0755 的 `os.Chmod`。
- 格式檢查（低成本的縱深防護）：檢查開頭的 magic bytes，Windows 要 `MZ`，macOS 要 Mach-O，Linux 要 ELF。不符合時回 400「不是 nrfutil 執行檔」，不呼叫 probe。
- 執行前檢查 `verifyToolFile`（參數為路徑與雜湊）：
  - `Lstat` 確認是 regular file，不是 symlink。
  - Unix 上確認檔案擁有者等於目前的使用者，放在加了 build tag 的 `owner_unix.go`。Windows 版直接回傳 true，理由是 `%TEMP%` 的 ACL，寫在註解裡。
  - 重新計算雜湊並比對，通過後才呼叫 `a.probe`。
- 清理：
  - probe 被採用後，刪掉前一份上傳的檔案；驗證失敗時刪掉新檔。
  - `main` 在 `server.Shutdown` 之後呼叫 `application.removeToolDir()`。
  - 在 `tempfiles.go` 加入舊版固定檔名的清理（`Lstat` 確認是 regular file 才刪）。
- 已知限制：行程被強制結束時會留下這個私有目錄。第二批若把工具改存設定目錄，這個問題就消失。
- 新增測試：
  - 舊固定路徑上預先放的 symlink 不會被碰到。
  - 兩次上傳的檔名不同，舊檔被刪除。
  - 上傳腳本被拒，而且 probe 沒有被呼叫。
  - Unix 上檔案權限是 0700。
  - Windows 上副檔名被強制為 `.exe`。
  - `removeToolDir` 會清掉目錄。

## 驗收條件對照

S 開頭是 security-01 的驗收條件，R 開頭是 run-03 的驗收條件，依 ticket 上的順序編號。

| 條目 | 處理方式 | 目前狀態 |
|---|---|---|
| S1 token、精確 Origin、精確 Host | B1-3、B1-4 | 部分：Origin 與 Host 已完成（PR #54）；token 已合併於 PR 58 |
| S2 Host 等於 127.0.0.1:port | B1-3 | 已完成（PR #54；以實際監聽位址為準，含 `[::1]`） |
| S3 /api/tool 的執行條件 | D1 | 第二批，已決定（產品負責人 2026-12-02）：採建議，已合併於 PR 69 |
| S4 私有 0700 目錄、隨機檔名、O_EXCL、檢查 | B1-6 | 已完成（PR #59；Windows 的擁有者檢查以 TEMP 的 ACL 代替） |
| S5 NRFUTIL_PATH 與正式版工具來源 | D2、D3、D4 | 第二批，已決定（產品負責人 2026-12-02）：採建議；D2、D3 已合併於 PR 69，D4（不含內附雜湊）實作於 PR 74，內附雜湊（PR-I）已合併於 PR 84 |
| S6 J-Link allowlist 與 identity preflight | D6 | 已決定（產品負責人 2026-12-04）：不需要綁定，不做 |
| S7 三項補充 | B1-1、B1-3、B1-2 | 監聽位址與跨站表單已完成（PR #54）；工作目錄的 `3rd/` 已完成（PR #48） |
| S8 CSP 三項 | B1-5 | 已完成（PR #49） |
| S9 textContent | 已勾選 | 不適用 |
| R1 持久化到 UserConfigDir | D5 | 第二批 |
| R2 啟動時採用並跑 preflight、無效時回退 | D4、D5（只回退到已驗證的來源） | 第二批；ticket 文字要改 |
| R3 與 NRFUTIL_PATH 的優先順序 | D3、D5 | 第二批 |

## PR 切分與順序

依 AGENTS.md，需要接裝置的測試要在 PR 裡標明。

### 第一批

- PR-A `fix(server): reject non-loopback listen addresses`：B1-1。已完成（PR #54），與 PR-C 合在同一個改動（loopback 監聽與請求來源檢查）。
- PR-B `fix(nrfutil): stop searching 3rd in the working directory`：B1-2。已完成（PR #48）。
- PR-E `fix(server): tighten CSP`：B1-5。已完成（PR #49）。
- PR-C `feat(server): validate Host and Origin`：B1-3。已完成（PR #54）。
  - 風險：中；不帶 Origin 的腳本客戶端會被擋。
  - 實機或 VM 驗證：VM 上用 Edge 與 Chrome 的 app 視窗跑完整流程（偵測、燒 L、燒 R、清除計數）。退回一般分頁的瀏覽器（Firefox、Safari）同源 POST 是否帶 Origin，依規範會帶，但要實測。
- PR-D `feat(server): per-launch session token`：B1-4。已合併於 PR 58；驗證項目省略。
- PR-F `fix(tool): store uploaded nrfutil in a private random directory`：B1-6。已完成（PR #59）。

### 第二批

D1 到 D6 已由產品負責人於 2026-12-02 決定：PR-G 已合併於 PR 69；PR-H 實作於 PR 74；PR-I 採建議，已合併於 PR 84；PR-J（D6）v1.3.0 不做，2026-12-04 產品負責人決定不需要綁定，不做。

- PR-G `feat: developer mode gates NRFUTIL_PATH and tool upload`：D1、D2、D3。
- PR-H `feat(config): persist the pinned nrfutil path`：D4、D5，相依 PR-G。
- PR-I `build: embed bundled nrfutil SHA-256`：D4 的內附雜湊。原訂相依 release-03 定案；實作時直接對版控內的 `3rd/` 檔案計算雜湊，不依賴 release-03 的 manifest。
- PR-J `feat(flash): bind the station J-Link serial`：D6，相依 PR-H（共用設定檔）。不做，見 D6。

## 實作的關鍵檔案

設計者列出的關鍵檔案：

- `cmd/nrf-factory/main.go`
- `cmd/nrf-factory/web/index.html`
- `cmd/nrf-factory/stop_process_unix_test.go`
- `playwright.config.ts`
- `cmd/nrf-factory/resolve_nrfutil_test.go`

## 不建議做的項目

- loopback 上的 TLS 或 cookie session：沒有增加防護，反而增加 cookie 帶來的 CSRF 面。
- 除了 Origin 再檢查 `Sec-Fetch-Site`：精確 Origin 已經足夠，這是重複的防護。
- 用 nonce 或 hash 移除 `script-src` 的 `'unsafe-inline'`：目前沒有任何 HTML 注入點。如果之後要做，把 script 拆到內嵌的 `/app.js` 最簡單，但不必列入這次。
- 在 Go 裡驗證 Authenticode 或 codesign，或檢查 Windows ACL：這個 module 只用標準函式庫，必須自己呼叫 `WinVerifyTrust` 或 `GetNamedSecurityInfo`。釘選雜湊已經足夠。（推測：Windows 版的 nrfutil.exe 有 Nordic 的簽章，實測紀錄已確認；macOS 版沒有查過。）
- 防同帳號的惡意程式、加密或簽署設定檔：金鑰只能放在同一台機器、同一個帳號底下，沒有意義。
- 未設定 J-Link allowlist 時預設 fail closed：升級後所有工站都會停線，換到的防護是「接錯 probe」這種營運問題，不划算。

連線金鑰與工具雜湊範圍的取捨省略。

## 需要決定的事項

D1 到 D6 已於 2026-12-02 決定，各項的狀態寫在各節開頭。每一項列出選項、設計者的建議，以及採用建議時的實作規格。

### 先在 ticket 上定案的三處衝突

狀態：第 1、2 處依 D4、D5 的建議定案，實作於 PR 74。第 3 處：保留內附，內附的雜湊驗證由另一個 PR（PR-I）實作，已合併於 PR 84。

1. fail closed 和回退互相矛盾：security-01 AC5 要「找不到即 fail closed」，run-03 AC2 要「路徑無效則回退到預設路徑」。建議的解法見 D4：只回退到「另一個也經過驗證的來源」；雜湊不符一律 fail closed。
2. run-03 想存「路徑」，但瀏覽器拿不到路徑：檔案選取元件加上 `handleTool` 只拿得到檔案內容和檔名。要存真正的路徑，必須另開一個輸入管道（命令列，或 dev 模式下的文字欄位），否則只能存上傳的副本。見 D5。
3. release-03 可能讓 `3rd/` 退出 repo 或 zip（授權不允許重散布）。下面的建議兩種結果都成立：
   - 保留內附：正式版用「內附且經雜湊驗證」的工具。
   - 移除內附：正式版改由工程師執行一次 `-set-nrfutil` 設定。
   - 兩種情況下，上傳都只在 dev 模式開放。

另外兩處相依：

- run-02 的第二個實例：設計當時建議 run-02 選「明確拒絕並說明」，因為新實例不知道舊實例的連線金鑰。狀態：main 已改為拒絕第二個實例（PR #40）。
- package-01 若改成 GUI subsystem：`-no-browser` 的網址與 `-set-*` 的輸出都看不到，這兩條路徑需要從終端機執行，要寫進文件。

### D1 畫面上傳 nrfutil

狀態：已決定（產品負責人 2026-12-02）：採建議。已合併於 PR 69。

| 選項 | 操作員 | 架站工程師 |
|---|---|---|
| A 保留（只有第一批的強化） | 誤選檔案的風險還在 | 方便 |
| B 只在 `-dev` 開放（建議） | 正式畫面看不到這個選取項目，不會誤換工具 | 除錯時加 `-dev` 啟動 |
| C 保留，但只收 allowlist 裡的 SHA-256 | 只能選核准的版本 | allowlist 要跟著 Nordic 的版本更新；如果 allowlist 等於內附的版本，上傳就沒有意義 |
| D 移除 | 最單純 | 失去除錯手段 |

- 建議：B。操作員本來就不該換工具；正式工站的工具來源交給 D4 與 D5。dev 模式下仍要經過 B1-6 的格式與雜湊檢查。
- 實作：snapshot 加 `devMode`；前端依此隱藏 `.tool-setup` 裡的檔案選取；在 dev 模式以外，`handleTool` 回 403。

### D2 developer mode 的形式

狀態：已決定（產品負責人 2026-12-02）：採建議。已合併於 PR 69。

| 選項 | 影響 |
|---|---|
| 建置時決定（ldflags） | 最強，但工程師在工站上要換執行檔才能除錯 |
| 執行時旗標 `-dev`（建議） | 有人能改啟動參數，代表他已經是同一個帳號，不是新的威脅 |
| 環境變數 | 看不出來，容易忘了關 |

- 建議：執行時旗標 `-dev`。
- 畫面提示：dev 模式下常駐紅色橫幅「開發者模式：非生產設定」（AC5 的 UI 警告），主控台也印一行。燒錄仍允許。

### D3 `NRFUTIL_PATH`

狀態：已決定（產品負責人 2026-12-02）：採建議。已合併於 PR 69。

- 選項：不變、只在 dev 模式有效（AC5）、移除。
- 建議：只在 dev 模式有效。非 dev 模式下如果設了，啟動時印出「已忽略 NRFUTIL_PATH（需 -dev）」，畫面也顯示。
- 影響：
  - 改 `resolveNRFUtil`。
  - `stop_process_unix_test.go` 啟動程式時要加 `-dev`；`resolve_nrfutil_test.go` 要改。
  - README 與 `docs/INSTALL-AND-RUN.md` 參數表的 `NRFUTIL_PATH` 一列要更新。
  - 目前用 `NRFUTIL_PATH` 的工站要改用 D5，release note 要寫。

### D4 正式版的工具來源與 fail closed（AC5）

狀態：已決定（產品負責人 2026-12-02）：採建議。已實作於 PR 74（PR-H）；內附 3rd 的雜湊驗證（PR-I）已合併於 PR 84：`make dist` 為各平台嵌入內附 nrfutil 的雜湊，正式版不符或無法讀取時 fail closed、不回退到 PATH（含 `-dev`），開發版建置跳過；和釘選的一樣只在啟動時比對。Windows 實機驗證已於 2026-12-03 完成。

| 選項 | 影響 |
|---|---|
| a 嚴格依 AC：只接受經過驗證的來源，PATH 上的 nrfutil 只在 dev 模式採用 | 目前依賴 PATH 的工站升級後會顯示未就緒，需要工程師執行一次設定 |
| b 正式版也接受 PATH，但顯示「未鎖定版本」警告 | 升級不會中斷；但不符合 AC |

建議：a，但「找不到」與「不符」要分開處理。

- 正式版依序找：設定檔裡釘選的路徑（D5），再來是內附的 `3rd/`（雜湊在建置時由 Makefile 以 `-X main.bundledNRFUtilSHA256=` 嵌入）。
- 前一個來源不存在時，退到下一個驗證過的來源。這同時滿足 run-03 的「回退」。
- 雜湊不符一律 fail closed，不靜默回退。訊息：「nrfutil 已被更換（雜湊不符），請工程師重新設定」。
- 都找不到時，`toolReady` 為 false。
- 伺服器端也要擋：`handleFlash`、`handleDetect`、`handleInstallDevice` 在核心工具沒通過驗證時回 409。
- dev 建置（`bundledNRFUtilSHA256` 為空）跳過內附雜湊的檢查。

### D5 nrfutil 路徑持久化（run-03）

狀態：已決定（產品負責人 2026-12-02）：採建議。已實作於 PR 74（PR-H），另加 `-unset-nrfutil` 清除釘選；內附 3rd 的雜湊驗證（PR-I）已合併於 PR 84。

存什麼：

- (i) 上傳副本在暫存目錄的路徑：不行。暫存會被清掉，B1-6 也會在結束時刪除。
- (ii) app 自己保管的副本，放在設定目錄下的 `tools/<sha256>/`：可以配合瀏覽器上傳。但如果 D1 選 B，這只是 dev 模式的方便，不值得做。
- (iii) 工程師指定的絕對路徑，加上設定當下釘選的 SHA-256（建議）。輸入管道用 CLI：`nrf-factory -set-nrfutil <path>`。流程依序是 `EvalSymlinks`、確認是絕對路徑與 regular file、檢查 magic、計算雜湊、執行 `--version` 確認、寫入設定檔、結束。

存在哪裡：

| 位置 | 多帳號機器上的行為 | 竄改與提權考量 |
|---|---|---|
| `os.UserConfigDir()` 下的 `nrf-factory/config.json`（ticket 指定，建議） | 每個帳號一份；多個操作員帳號要各設一次 | 只有本人與系統管理員能寫。Windows 上是 Roaming 的 `%AppData%`（推測：網域漫遊時可能把只適用於某台機器的路徑帶到別台，雜湊不符時會被擋下） |
| 執行檔旁邊 | 整台機器共用 | 放在一般帳號可寫的資料夾時有提權疑慮；只用標準函式庫很難檢查 Windows ACL |
| `%ProgramData%` | 整台機器共用 | 需要另外設定權限 |

防護規格：

- Unix 上目錄 0700、檔案 0600。
- 讀檔大小上限沿用 `projectFileLimit` 的做法；只解析已知欄位。
- 沒有任何 HTTP API 能寫設定檔，所以瀏覽器永遠改不了要執行哪個檔案。
- 每次啟動時，在第一次執行前驗證雜湊。

優先順序：

- dev 模式：`NRFUTIL_PATH`、本次上傳、設定檔、內附、PATH，依序由高到低。
- 正式版：設定檔、內附（已驗證），都沒有時為未就緒。

要問工廠的事：工站是共用一個操作員帳號，還是每人一個帳號？如果是多帳號，再考慮加 `-config <path>` 指向由系統管理員保管的共用檔。

### D6 J-Link 序號 allowlist（AC6）

狀態：已決定：2026-12-02 v1.3.0 不做；2026-12-04 產品負責人決定不需要綁定，不做。以下的選項與規格保留作為當時的紀錄，沒有實作。

放在哪裡：

- 選項：命令列旗標、D5 的設定檔、`project.json`（顆粒度不對，probe 屬於工站而不是專案）。
- 建議：放在 D5 設定檔的 `jlinkSerials` 欄位，由 `-set-jlink-serial <sn>` 寫入。

沒有設定時的行為：

| 選項 | 影響 |
|---|---|
| fail closed | 完全符合 AC。但升級後每個工站都要先綁定才能燒 |
| 警告後放行（建議） | 常駐橫幅「本工站未綁定 J-Link」，行為和現在一樣 |
| 第一次使用時自動綁定 | 第一次就接錯的話，會把錯的那顆永久綁上 |

注意：建議的做法下，AC 的「不退回任選唯一裝置」只在已設定時成立。這是偏離 AC 的地方，要在 ticket 上註明。

有設定時的行為：

- 抽出 `pickProbe`（輸入列舉到的序號與 allowlist，回傳選定的序號或錯誤），`program` 的 `waitForOneJLink` 和 `handleDetect` 共用。
- 只考慮 allowlist 裡的序號：剛好一顆就使用，即使旁邊還接了其他 probe（燒錄有 `--serial-number` 釘住）。
- 一顆都沒有時：錯誤訊息列出「已接上但不在本工站清單的序號」；而且和零顆的情況一樣，先走 `jlinkSettleWait` 的等待流程。
- 超過一顆時報錯。
- 每次燒錄前重新列舉（目前的迴圈已經這樣做），這就是 identity preflight。
- snapshot 加 `jlinkBound`。
- 測試用編造的序號（AGENTS.md 規定）。
