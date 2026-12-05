# 設計：nRF Util 固定版本與程式專屬的安裝目錄（issue 92，run-08）

- 對應 ticket：`tickets/run-08-pin-core-version.md`（GitHub issue #92）
- 狀態：實作中。已合併 PR 1（#108）、PR 2（內附套件檔）、PR 3（#107）、PR 4（#109，確認與安裝流程）與 PR 5（#117，接進入口，2026-12-05 合併），其餘見第 8 節。第 2 節是產品負責人已定案的事；文中標「C」加編號的是這份設計的決定，經架構審查後彙整在第 10 節；仍未決的事只列在第 11 節

這份設計的安裝流程除了啟動器與 tarball 的指令層級實測（第 3 節），已由 PR 109 的真啟動器測試（7.2）以程式跑過：它以 3rd 裡真的啟動器與本平台的套件檔走確認與安裝流程，2026-12-03 在加入套件檔的分支上於 macOS arm64 本機通過。以 tarball 安裝的 device 命令 2026-12-04 已在斷開網路卡的 Windows 11 虛擬機燒錄通過（7.3 第 1 項）。會擋住 PR 的實機確認見第 11 節。

## 1. 背景與範圍

- 現況：release zip 只內附 nrfutil 啟動器（launcher）。啟動器在 nrfutil 預設的安裝目錄（使用者家目錄下、所有 nRF Util 使用者共用）裡找不到 core 時，連網取得當下最新的 core；device 命令由畫面的「安裝 device 命令」從套件索引安裝固定的 2.19.4。
- 問題：新工站的 core 版本取決於安裝當天（2026-12-03 拿到 9.0.0，實機驗證過的工站是 8.2.0）；沒有網路的新工站完全無法使用，畫面顯示「nrfutil 無法執行」。
- 範圍：release zip 改為同時內附 core 與 device 命令的 tarball；程式把它們裝進程式專屬的安裝目錄，並在每次啟動時確認版本。
- 不在範圍：J-Link 軟體的安裝與版本（仍由工站自行安裝）、啟動器本身的升版、BLE 或任何連線檢查。

## 2. 已定案的決定（產品負責人 2026-12-03，不再議）

1. release zip 內附 Nordic 的 nRF Util core 與 device 命令的 tarball。授權風險與內附啟動器相同，由產品負責人承擔；3rd/NOTICE 與決定紀錄要據實延伸到這兩個檔。
2. 固定版本的 nRF Util 裝在程式專屬的安裝目錄，不再使用共用安裝目錄。既有工站升級後第一次啟動自動裝一份；共用安裝目錄裡原有的那份不使用也不刪除。
3. 固定的版本：core 8.2.0、device 2.19.4。兩者是實機燒錄通過的組合：Windows 11 工站是 core 8.2.0 加 device 2.19.4；Mac 是 core 8.2.0 加 device 2.19.1，另有一輪 core 9.0.0 加 device 2.19.4 也通過。
4. 原則沿用 run-06：盡量指定版本，不追最新。

## 3. 事實

### 3.1 啟動器與 tarball 的實測

macOS arm64（本機隔離目錄）與 Windows Server x64（GitHub 代管 runner，2026-12-03）都實測過，啟動器是內附的 nrfutil 1.4.0：

- 安裝目錄由環境變數 `NRFUTIL_HOME` 決定。目錄裡沒有 core 時啟動器才做 bootstrap。
- 設 `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 指向 core 的 tarball，空目錄第一次執行（例如 `--version`）就裝成該版本；Windows 上 0.4 秒。
- `nrfutil install --tarball` 加 device 的 tarball 安裝成功，Windows 上 0.2 到 0.3 秒；之後 `nrfutil device --version` 回報 2.19.4。
- Windows 那一輪所說的「不需要網路」，是以指向不存在之代理伺服器的環境變數切斷啟動器的網路來量測；同樣條件下的對照組（空目錄、沒有 tarball）失敗。沒有在拔掉網路的機器上量過，真正的離線使用留給第三層（7.3）。
- 切斷網路時，`nrfutil install device=2.19.4`（從套件索引）即使已安裝也會失敗（結束碼 1，Failed to query for package）。改走 tarball 之後不能再呼叫索引式的安裝。
- 安裝目錄與 tarball 的路徑含空白與中文時，bootstrap 與 `install --tarball` 在 Windows 上都成功。
- 實測過 locked 檔，決定不採用：程式從不呼叫升級指令，每次啟動的版本比對已涵蓋。
- 已有較新 core（9.0.0）的目錄可用 `nrfutil self-upgrade --from-tarball` 加 8.2.0 的 tarball 換成 8.2.0（Windows 0.2 秒）。
- core 不會自行升級，只會在某些指令後印出有新版的提示。
- `nrfutil prepare-offline` 不可用：它只取最新版，而且會改動執行它的那個安裝目錄（macOS 上觀察到 device 被換成最新版）。
- core 9.0.0 的變更紀錄有一條破壞性變更：同一次 install 不能混用套件索引與 tarball。
- Windows 的 tarball 在 Nordic 檔案伺服器（files.nordicsemi.com）的 swtools/external/nrfutil/packages 之下，下載後的雜湊與套件索引記載的相同：

| 元件 | 檔名 | 大小（位元組） | SHA-256 |
|------|------|------|------|
| core 8.2.0 | nrfutil-x86_64-pc-windows-msvc-8.2.0.tar.gz | 3109081 | a0284c4f9f7cd58185c9b6cb184f9456c6de701c27cc63c89a8260b4c649bcce |
| device 2.19.4 | nrfutil-device-x86_64-pc-windows-msvc-2.19.4.tar.gz | 9441928 | c652971efe0235eca4214191afad10454cfc3ce4e91953f1b71a10d71607b8dd |
| core 8.2.0（macOS arm64） | nrfutil-aarch64-apple-darwin-8.2.0.tar.gz | 2815231 | 994d34c4814bd9da7fd05e02320a92e127137ff485e12c95b3816b11352180b6 |
| device 2.19.4（macOS arm64） | nrfutil-device-aarch64-apple-darwin-2.19.4.tar.gz | 8660259 | 82053d55ac98999de98722bbd089cc5b172ab91e30f430a5974a3ddd5ee4d287 |

- macOS arm64 的兩個套件檔已記錄檔名、大小與雜湊（上表後兩列）。這兩列取自本機下載的副本，已與套件索引比對相符：四個套件檔的 SHA-256 都等於 Nordic 套件索引裡對應版本的 cksum（查詢日期 2026-12-03）。
- 從兩個套件檔安裝後的安裝目錄結構（Windows，2026-12-03 的 windows-test 一輪）：根部有 bin、bootstrap、installed、lib、logs、share；bin 內是 nrfutil 與 nrfutil-device 的執行檔（帶 .exe）。
- 經網路 bootstrap 再裝 device 的那一輪（第 3.2 節的做法），根部另有 tmp：bin、bootstrap、installed、lib、logs、share、tmp。
- macOS 上 device 2.19.4 的燒錄紀錄：run-06 的進度記載以內附啟動器的副本、新建的隔離安裝目錄（從套件索引安裝 device）執行 `-check` 並燒 R、L 各一次，都通過。那個安裝目錄是新建的，core 是當天經網路取得的 9.0.0；core 8.2.0 加 device 2.19.4 的組合在 macOS 上還沒有燒錄過，也不是從 tarball 安裝。

2026-12-03 在 macOS arm64 另做的一輪（內附啟動器 1.4.0、隔離的安裝目錄、以指向不存在之代理伺服器的環境變數切斷啟動器的網路）：

- 空的安裝目錄、`NRFUTIL_BOOTSTRAP_TARBALL_PATH` 指向不存在的路徑：失敗（結束碼 1，訊息是無法解開 bootstrap tarball），沒有退回網路，並在安裝目錄留下 bootstrap 子目錄。
- 已裝好的安裝目錄、同一個變數指向不存在的路徑：`--version` 與 `device --version` 照常（變數被忽略）。
- 已裝好的安裝目錄改名後在新路徑使用：`--version`、`device --version` 與列出已安裝命令的 `list` 都正常。
- 已裝好的安裝目錄刪掉 core 執行檔、變數指向有效的 tarball：啟動器重新 bootstrap 成功，device 命令仍在。
- 從兩個 tarball 安裝後的安裝目錄約 25 MB。第 3.2 節 Windows 以網路 bootstrap 再裝 device 的結果約 44 MB，兩者的組成不同，不能直接比較。
- 上面前四項（bootstrap 變數指向不存在的路徑的兩種情況、改名後使用、刪掉 core 後重新 bootstrap）已在 2026-12-03 於 GitHub 代管的 Windows x64 runner 重做，結果與 macOS 一致。
- 已裝好的安裝目錄刪掉 core 執行檔、變數指向不存在的路徑：失敗，沒有連網（macOS 與 Windows）。
- 沒有 device 命令時，`device --version` 的結束碼是 1，訊息第一行以「Error: nrfutil command `device` not found.」開頭（macOS 與 Windows 相同）。
- Windows 從兩個套件檔安裝後的安裝目錄約 40 MB：2026-12-04 在 Windows 11 虛擬機實測 39.6 MB，22 個檔；2026-12-03 量到約 32 MB。

### 3.2 Windows 11 虛擬機上現行做法的第一次執行

互動桌面、main cbd8393 的建置、GUI 版、全新的空安裝目錄、有外網：

- 內附啟動器第一次執行自己取得 core 約 9.3 秒（取到 9.0.0）；GUI 版從啟動到頁面可操作 16.0 秒。
- 這一次工具檢查被判成「nrfutil 無法執行」，但 core 其實已經裝好。探測逾時是 10 秒，這次落在邊緣。原本的解析只在輸出全空或執行出錯時才判為失敗，所以那一次比較可能是逾時或結束碼不是 0；多印的內容造成的是把提示當成版本顯示（已由 #108 修正）。
- 按「安裝 device 命令」仍可完成（安裝子行程約 12 秒，裝到 2.19.4），重新啟動後就緒，燒錄成功。這是 core 9.0.0 加 device 2.19.4 在 Windows 上第一次實機燒錄通過。
- 裝好後安裝目錄約 44 MB：bin 19.5 MB、lib 12.1 MB、bootstrap 10.7 MB。

結論：現行靠網路 bootstrap 的路徑，在網路慢的工站幾乎一定先顯示「nrfutil 無法執行」。改從 tarball 安裝之後這個情況應該消失，但安裝步驟要有自己的逾時，版本解析也要改（6.5）。

### 3.3 程式現況（讀自 main，含已合併的 PR 95、96）

- 執行 nrfutil 的地方，全部沒有設定子行程的環境變數，直接繼承程式自己的環境：
  - `execCommand`：燒錄、偵測、安裝 device 命令、`-check` 的列舉與連線。
  - `firstOutputLine`：`probeNRFUtilCore` 與 `probeNRFUtil` 的版本查詢；`-set-nrfutil` 經 `pinNRFUtil` 呼叫 `probeNRFUtilCore`；`-check` 經 `preflight`。
  - `testedJLinkVersion`，以及 `installedJLinkVersion` 裡的兩次呼叫。這三次呼叫只隱藏主控台視窗，沒有經過 `isolateCommand`。
- `firstOutputLine` 取合併後的標準輸出與錯誤輸出中第一個非空行當版本。`pinNRFUtil` 以「這一行含 nrfutil」判定是不是 nrfutil。`probeNRFUtil` 把 `device --version` 的任何錯誤（含逾時）都當成缺少 device 命令。
- `probeTimeout` 是 10 秒；`installTimeout` 是 10 分鐘，`shutdownWaitLimit` 由它推得（安裝的上限加一分鐘）。
- 啟動順序：旗標 → `-set-nrfutil` 與 `-check` 等會直接結束的選項 → 開始監聽 → `startupApp` 同步執行工具檢查 → 開始服務、開 app 視窗 → `signal.Notify`。`-check` 與 `-set-nrfutil` 沒有接管任何停止訊號，執行中按 Ctrl+C 時，程式結束而子行程可能留下繼續執行。
- 會執行 nrfutil 的 handler（燒錄、偵測、安裝 device 命令）先看 `isBusy()`，再看 `toolBlockMessage()`，兩者都回 409；不看 `toolReady`。`blockToolLocked` 會清掉採用的 nrfutil，之後只有開發者模式的上傳能解除：`handleTool` 存好上傳的檔之後清掉 `toolBlock`，接著對它執行探測。
- 停止：`runStop` 與 `waitUntilIdle` 只以 `isBusy()` 判斷有沒有作業。第一次停止要求等作業完成（上限 `shutdownWaitLimit`），再按一次 Ctrl+C 強制中止；有系統期限的訊號（關閉主控台視窗、登出、關機）不等。PR 95 起 `runStop` 帶 GUI 版參數，GUI 版的等待訊息不含 Ctrl+C 提示。`stop_test.go` 以安裝 device 命令當長時間作業測試這段停止流程。
- PR 95 加的訊息與記錄：`nrfutilCannotRunText` 是「nrfutil 無法執行」加上新工站第一次執行需要網路的說明；按下「安裝 device 命令」且真正開始時，記錄檔寫「安裝 device 命令開始：」與「安裝 device 命令結果：」兩行。
- PR 96 的畫面忙碌顯示依作業種類：安裝 device 命令時燒錄按鈕顯示「正在安裝 device 命令」加秒數、狀態字為 INSTALLING；秒數提示的上限取 `/api/state` 的 `installTimeoutSeconds`。頁面每 3 秒輪詢 `/api/state`，分頁回到前景時也立即輪詢；擋下時以 `toolBlocked` 與 `toolMessage` 顯示。
- `-set-nrfutil` 目前只對要釘選的檔執行 `--version`（`probeNRFUtilCore` 的註解與 docs/INSTALL-AND-RUN.md 的 A.5 都這樣寫）。
- 沒有 `-dev` 而啟動真執行檔的行程層測試有：`pin_process_unix_test.go`、`startup_process_unix_test.go` 裡「已忽略 NRFUTIL_PATH」那一例，以及 `browser_test.go`。它們在 Linux 的 build-test 也會執行。
- 狀態目錄由 `stateDir` 決定：`NRF_FACTORY_STATE_DIR` 非空時用它（沒有檢查是否為絕對路徑），否則是使用者快取目錄下的 nrf-factory。設定目錄由 `stationConfigDir` 決定：`NRF_FACTORY_CONFIG_DIR`（必須是絕對路徑），否則是使用者設定目錄下的 nrf-factory；Windows 上是 Roaming。
- 內附檔的搜尋位置由 `bundledNRFUtilDirs` 決定：執行檔旁的 3rd，再來是上一層的 3rd。`go run` 的執行檔在暫存目錄，兩處都找不到。正式版的雜湊比對在 `useBundledNRFUtil`，雜湊來自 `make dist` 以 ldflags 寫入的 `bundledNRFUtilSHA256`；開發建置是空字串，不比對。
- `NRFUTIL_PATH` 的處理在 `resolveNRFUtil`：開發者模式直接採用；正式模式忽略並加一行警告「已忽略 NRFUTIL_PATH（需 -dev）」。
- 單一實例的檢查只在開 app 視窗時做；`-no-browser` 可以同時跑兩個行程，`-check` 也常在另一個實例執行中時使用。跨行程鎖的前例：Unix 用 flock（`inflight_unix.go`）；Windows 以檔案開啟方式判定（`inflight_windows.go`、`profile_windows.go`），呼叫 kernel32 的前例在 `dialog_windows.go`。repo 沒有 x/sys 相依。
- `-check` 在連線前以 `inflightActive` 判斷另一個實例是否正在燒錄或剛被結束。
- 測試裡的假 nrfutil 有三種手法：`preflight_test.go` 的 `writeFakeNRFUtil`（shell 腳本，Windows 上跳過）、`pin_process_unix_test.go` 的 `buildFakeNRFUtil`（編譯成真執行檔的 Go 假工具，所在的檔只在 Unix 編譯）、`config_test.go` 的 `fakeNRFUtilProbe`（注入探測函式）；行程層測試以 `startup_process_unix_test.go` 的 `appTestEnv` 隔離設定與狀態目錄；Playwright 的 global-setup 以 `-dev` 啟動後端並隔離狀態與設定目錄，沒有設 `NRFUTIL_PATH`，所以開發機上會採用找得到的真 nrfutil。假工具回報的版本是 0.0.0-fake 或 9.9.9-fake，未知參數一律以非零結束。

## 4. 名詞

這份設計引進的名詞定義在 CONTEXT.md：啟動器、nRF Util 安裝目錄、專屬安裝目錄、共用安裝目錄、套件檔、完成標記、安裝狀態。

既有文件的用詞差異：`device` 命令在文件裡混用「device 命令」「device 子命令」「device command」；啟動器混用「nrfutil 執行檔（launcher）」與「啟動器」。這份設計統一用「device 命令」與「啟動器」。

## 5. 不變條件

1. 正式模式下，在專屬安裝目錄確認裝好（有完成標記、兩個版本查詢都解析成固定版本）之前，程式不得對它執行任何 nrfutil 指令，確認與安裝流程本身的步驟除外。
2. 正式模式下，程式交給 nrfutil 的子行程環境永遠不讓啟動器連網 bootstrap：`NRFUTIL_BOOTSTRAP_TARBALL_PATH` 不是這次比對過的 core 套件檔，就是一個保證不存在的路徑（6.2）。

理由：啟動器在沒有 core 的安裝目錄上會自行 bootstrap。沒有 `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 時，它連網取當下最新的 core；有這個變數時，它從那個檔安裝，而程式還沒驗證過那個檔。

由此推得：

- 第 3.3 節列出的每一個執行點都會碰到專屬安裝目錄，所以正式模式的確認與安裝流程要在所有入口（正常啟動、`-check`、`-set-nrfutil`）的第一個 nrfutil 呼叫之前完成。正常啟動時工具檢查改在背景安裝結束後才執行（6.6）。
- 安裝狀態不是就緒時，會執行 nrfutil 的 handler（燒錄、偵測）一律回 409（6.6）。只把 `toolReady` 設為 false 不夠，因為 handler 不看它。
- 開發者模式不受這兩條約束（C6）：不設環境變數、不執行確認與安裝流程，也就沒有安裝狀態，照現在的行為使用共用安裝目錄或外部指定的 `NRFUTIL_HOME`。

## 6. 設計

### 6.1 專屬安裝目錄的位置與權限

- 位置：狀態目錄下的 `nrfutil-home` 裡，以兩個固定版本命名的子目錄（例如 core 8.2.0 加 device 2.19.4 的那一個）；目錄名由程式的版本常數組成（C4），格式是 core、版本、device、版本以連字號相接，例如 `core-8.2.0-device-2.19.4`。同一層另放三個程式自己的名稱：
  - 完成標記：與版本目錄同名、加上 `.ready` 的檔（C19）。內容是 JSON，欄位為 core 與 device 的版本，以及兩個套件檔的 SHA-256（corePackageSHA256、devicePackageSHA256）。
  - 鎖檔：`nrfutil-home` 裡唯一的一個鎖檔 `install.lock`，所有版本共用，從不刪除（6.3「鎖」）。
  - 保證不存在的路徑：`bootstrap-never-created.tar.gz`，程式從不建立；產生子行程環境時若它存在就先刪除，刪不掉就擋下為「nRF Util 安裝目錄仍在使用中」（6.2）。
  - 三者都在 `NRFUTIL_HOME` 指向的目錄之外，nrfutil 看不到也不會動到。
- 直接裝在最終位置、最後才寫完成標記；沒有完成標記的版本目錄視為裝到一半，刪掉重來（6.3）。沒有暫存目錄，也沒有改名的步驟。
- 輪流執行不同版本的程式時，各自使用自己固定版本的目錄，不會互相重裝。舊版本的目錄不自動刪除；每個約數十 MB，文件說明手動清理的方法：關閉所有 nRF Factory 之後，刪除不再使用的版本目錄與同名的 `.ready` 檔。只刪目錄、留下 `.ready` 時，下次啟動視同沒有安裝（6.3 第 2 步）。
- 為什麼放狀態目錄、不放設定目錄：
  - Windows 的設定目錄在 Roaming，網域環境下會隨漫遊設定檔同步，不適合放數十 MB 的執行檔；狀態目錄在 LocalAppData。
  - 內容可以隨時從內附的套件檔重建。狀態目錄在快取目錄下，被清理工具刪掉時，下次啟動自動重裝。flash-06 擔心快取目錄會遺失資料，對這裡不成立。
  - 測試已經把 `NRF_FACTORY_STATE_DIR` 指到各自的暫存目錄，專屬安裝目錄自動跟著隔離。
- 路徑：`stateDir` 本身把相對路徑轉成絕對路徑，所有使用狀態目錄的地方一起受益（C2）。取不到狀態目錄時不退回共用安裝目錄，擋下，訊息「無法取得 nRF Util 安裝目錄：」加原因（C3）。
- 權限：macOS 與 Linux 上，程式建立的目錄設成只有本人可讀寫，做法比照設定目錄。Windows 不另設 ACL，沿用 LocalAppData 繼承的權限。

### 6.2 環境變數與 nrfutil 來源

- 子行程環境（C5）：所有 nrfutil 呼叫經同一個輔助函式啟動，並套用 `isolateCommand` 與隱藏主控台視窗。正式模式下它以參數取得安裝目錄與這次已驗證的 core 套件檔路徑（可以沒有），自己組出子行程的環境：
  - `NRFUTIL_HOME` 一律設為傳入的安裝目錄。
  - `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 一律設定，不留空（C26）：這次啟動比對過 core 套件檔時指向它；套件檔不存在時，指向狀態目錄的 `nrfutil-home` 裡一個程式從不建立的固定名稱，萬一那個路徑存在就先刪除。外部設的值不傳下去。
  - 環境值必須是刻意建立的：只有確認與安裝流程產生的值（安裝目錄與 bootstrap 路徑都有），或開發者模式刻意建立的「原樣傳遞」值，才組得出子行程的環境；零值或只有安裝目錄而沒有 bootstrap 路徑的值會被拒絕，呼叫端拿不到可執行的指令。失敗的結果所帶的環境值因此不可用。
  - 開發者模式下這個函式不改這兩個變數，照程式自己的環境原樣傳下去（C6）。
  - 依據是 2026-12-03 的兩條實測（3.1）：已裝好的目錄忽略這個變數；空目錄加上不存在的路徑會失敗，而且沒有連網。所以 core 在執行期間損毀時，啟動器失敗而不是連網取最新版。這個行為在 macOS 與 Windows 兩個平台都已確認（2026-12-03）。套件檔加入 3rd 的 PR 合併後由 windows-test 持續驗證（7.2）；在那之前這個測試跳過，證據是 2026-12-03 的實測（3.1）。
  - 套件檔存在但雜湊不符時照舊擋下（6.3 第 1 步），不改指向不存在的路徑。
  - `testedJLinkVersion` 與 `installedJLinkVersion` 裡跳過 `isolateCommand` 的 nrfutil 呼叫一併改走這個函式。
- 行程環境只由 `main` 寫，而且只在正式模式寫 `NRFUTIL_HOME`（覆寫外部的值）；開發者模式不寫。這是日後新增的執行點漏接輔助函式時的保險。安裝與探測函式不讀也不寫行程環境，所以測試可以平行執行、不必改動全域環境。開 app 視窗的瀏覽器與 J-Link Commander 也會繼承這個值，兩者都不讀它。
- 與來源的關係：

| 情況 | 專屬安裝目錄 | 確認與安裝流程 |
|---|---|---|
| 正式模式，採用內附的 nrfutil | 用 | 執行 |
| 正式模式，採用設定的 nrfutil（`-set-nrfutil` 釘選的啟動器） | 用。釘選的是啟動器，安裝目錄仍是專屬安裝目錄 | 執行，以釘選的啟動器安裝；套件檔仍從 3rd 找 |
| 正式模式，外部設了 `NRFUTIL_HOME` | 用，外部的值被覆寫；主控台、記錄檔與燒錄軌跡加一行「已忽略 NRFUTIL_HOME（需 -dev）」，比照 `NRFUTIL_PATH` | 執行 |
| 開發者模式，沒有外部 `NRFUTIL_HOME`（來源可以是 `NRFUTIL_PATH`、上傳、PATH 或內附） | 不用。程式不設 `NRFUTIL_HOME` 也不設 bootstrap 變數，nrfutil 用預設的共用安裝目錄，可以照現在那樣經網路 bootstrap | 不執行，也不比對版本（C6） |
| 開發者模式，外部設了 `NRFUTIL_HOME` | 不用；用外部指定的目錄，不改寫 | 不執行，也不檢查套件檔；版本不是固定版本時只在 `-check` 印一行 `[INFO]`，正常啟動不提示，不擋（C6） |
| 正式模式沒有可採用的 nrfutil（被擋下或找不到） | 照樣設定 `NRFUTIL_HOME` | 不執行；維持現在的「找不到 nrfutil」等狀態與訊息，不算安裝失敗 |

- 開發者模式整段不受這份設計影響：不設環境變數、不執行確認與安裝流程、不比對版本，行為與現在相同；外部給了 `NRFUTIL_HOME` 就尊重，這點本來就成立（C6）。所以安裝狀態、安裝失敗與版本不符只會出現在正式模式；正式模式沒有上傳，兩者不需要另訂與上傳有關的條款。
- 開發者模式的上傳（`handleTool`）照現在的行為：探測上傳的那一份，成功就解除「找不到 nrfutil」，不安裝也不比對版本（C25 已刪除）。
- 自動測試的隔離由測試自己設定 `NRFUTIL_PATH` 與 `NRFUTIL_HOME`（7.1），不靠程式。
- 開發說明（README 的「開發指令」）照實寫明：`go run` 的執行檔在暫存目錄，找不到 3rd，所以正式模式找不到內附的 nrfutil 與套件檔，會顯示找不到 nrfutil；開發者模式照現在的來源規則與共用安裝目錄運作。要試正式模式的安裝，改用 `make build` 建出的執行檔（上一層就是 repo 的 3rd）。
- 釘選的啟動器版本不是 1.4.0 時（例如 Nordic 安裝程式放的那一份），是否同樣遵守這兩個變數沒有實測，列在第 11 節。釘選的若不是啟動器而是 core 本身的執行檔，原本列為行為未知；2026-12-05 以 Nordic 安裝程式附的 core 8.1.1 本體實測（7.3 第 12 項）：它同樣照兩個環境變數從內附的套件檔安裝，裝完的版本檢查不符，依 6.3 擋下，程式不會自己反覆重裝。版本不符時不寫完成標記，所以工程師每執行一次 `-set-nrfutil`，就會重新解包一次 device；留下的版本目錄在下次正常啟動時重裝成正確內容（7.3 第 12 項）。

### 6.3 確認與安裝流程

#### 觸發與時機

- 正式模式下每次正常啟動、每次 `-check`、每次 `-set-nrfutil`，在選定 nrfutil 來源之後、第一個 nrfutil 呼叫之前執行同一個流程（C7）。`-version` 與 `-unset-nrfutil` 不執行。
- 自動執行，不經畫面按鈕（決定 2）。
- 正常啟動時在背景執行，先開始服務與開 app 視窗（C8，見 6.6）；`-check` 與 `-set-nrfutil` 沒有畫面，同步執行。
- 整個流程有一個總期限 3 分鐘（C10），從開始等鎖算到寫完完成標記或擋下為止，包含等待其他行程、確認、安裝、驗證與接手重試。其中每次 nrfutil 呼叫另有自己的上限，以較早到者為準：
  - 確認階段的兩個版本查詢沿用 `probeTimeout`（10 秒）。這時目錄已經裝好，不會 bootstrap。
  - bootstrap 與 `install --tarball` 只受總期限限制。
  - 安裝後驗證的兩個版本查詢各 30 秒，不用 10 秒：那是新解出的執行檔第一次執行，防毒軟體可能掃描。

#### 鎖

- `nrfutil-home` 裡只有一個獨佔鎖，只在確認與安裝期間持有；就緒或擋下之後立刻放開，服務執行期間不持有（C11 改寫）。
- 以不阻塞的方式取鎖，取不到就約每半秒重試，直到總期限。第一次需要等待時，主控台與記錄檔先印一行「另一個 nRF Factory 正在檢查或安裝 nRF Util，等待它完成…」；正常啟動時這行也寫進燒錄軌跡。
- 等到總期限仍取不到：擋下，訊息「另一個 nRF Factory 正在安裝 nRF Util，請稍候重新啟動程式」。
- 取得鎖之後一律從第 1 步重新判定，重新讀完成標記。另一個行程裝好了，就直接確認版本；另一個行程失敗了（沒有完成標記），這個行程接手自己安裝一次，不回報「使用中」。
- 實作：Unix 用 flock 的獨佔模式加不阻塞旗標，前例在 `inflight_unix.go`；Windows 用 kernel32 的 LockFileEx 加立即失敗旗標，載入方式比照 `dialog_windows.go`，不引入 x/sys。
- 為什麼需要鎖：`-no-browser` 允許兩個實例，`-check` 常在另一個實例執行中時使用，操作員也可能連點兩次啟動。沒有鎖時，全新工站上兩個行程可能同時裝進同一個目錄。

#### 步驟

取得鎖之後：

1. 找內附的套件檔並比對雜湊（6.4），記下每個檔是存在且相符、存在但不符，還是不存在。任何一個存在但不符就擋下，即使已經裝好也一樣（C9）。
2. 判定是否已經裝好：完成標記存在、版本目錄存在，且標記內容相符。標記內容是裝進去的 core 與 device 版本，加上當時兩個套件檔的雜湊（C19）。版本要等於程式的固定版本常數；雜湊只比對這次找得到的套件檔。有標記但沒有版本目錄時刪掉標記，視同沒有安裝。不相符就到第 4 步。
3. 已經裝好時，執行 `nrfutil --version` 與 `nrfutil device --version`，依 6.5 分類。先查 core：core 解析出不符就直接到第 4 步、不再查 device；core 無法執行就擋下。這個階段內總期限到期也歸「nrfutil 無法執行」。
   - 兩者都解析成固定版本：就緒。這兩個結果交給之後的工具檢查沿用，避免同一個查詢執行兩次。core 套件檔相符時，之後的子行程環境的 `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 指向它；套件檔不存在時照樣就緒，記錄檔寫一行說明找不到內附的套件檔，這個變數改指向保證不存在的路徑（6.2）。
   - 解析出版本但不符，或 device 命令確定不存在：版本目錄損壞或被換掉，到第 4 步重裝。
   - 逾時、無法執行、輸出解析不出版本或其他錯誤：擋下，訊息「nrfutil 無法執行」（6.8 的新文字），不動目錄。
4. 需要安裝時，兩個套件檔都必須存在且相符，否則擋下。
5. 有既有的版本目錄要刪（裝到一半或版本不符）時，先以 `inflightActive` 確認沒有燒錄在進行或剛被結束（C27）；成立時擋下並提示稍候重新啟動。
6. 刪除完成標記與既有的版本目錄。Windows 上遇到使用中的檔（例如上一次被強制結束的 nrfutil 還開著）時，在幾秒內有限次重試（最多 10 次、間隔 300 毫秒，約 3 秒；各平台對任何刪除錯誤都重試）；仍然失敗就擋下，訊息「nRF Util 安裝目錄仍在使用中（可能有上一次沒有結束的 nrfutil），請稍候再重新啟動程式」，下次啟動再試。
7. 建立空的版本目錄並設定權限。
8. bootstrap：以帶 `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 的環境執行 `nrfutil --version`。
9. 安裝 device：執行 `nrfutil install --tarball` 加 device 套件檔，不加 `--force`（目錄是新的）。不與套件索引混用（core 9.0.0 的破壞性變更）。
10. 驗證：再執行一次兩個版本查詢（各 30 秒），依 6.5 分類。逾時、無法執行或解析不出版本時為安裝失敗，訊息「nrfutil 無法執行」。解析出的版本不符時安裝狀態為版本不符，訊息「nRF Util 版本不符（實際的 core 與 device 版本；應為固定版本），請聯絡工程人員」，版本字串由常數組成。驗證時 device 命令確定不存在（install 回報成功卻沒有裝上）歸安裝失敗，訊息「nRF Util 安裝失敗，請重新啟動程式；仍然如此請聯絡工程人員」。安裝階段（第 6 到 11 步）內總期限到期一律歸安裝失敗，記錄檔的結果行寫「逾時」；被停止要求取消則是中止，結果行寫「已中止」。同一次啟動內不再重試，避免反覆重裝。
11. 寫完成標記：寫之前先把版本目錄裡的每個檔（Unix 上連同目錄本身）同步到磁碟。同步失敗時重試，間隔 250 毫秒，最多 60 秒（上限以時間計，不以次數計）：2026-12-05 在 Windows 11 虛擬機（Defender 即時防護開著）以 GUI 版、全新狀態目錄實測，剛解壓的 nrfutil-device.exe 在第一次執行之前最長 9.0 秒、版本確認之後最長 6.6 秒無法以寫入方式開啟（5 次首次安裝的最大值），期間沒有任何 nrfutil 行程在執行；有一次第一次安裝因佔用超過原本約 10 秒的上限而失敗。每次嘗試都走過整個目錄，單次嘗試本身的耗時也不固定（15 次嘗試共 9.0 秒），以次數計的上限等的時間無法預期，所以改以時間計。該虛擬機上第一次安裝整體 13.1 到 52.7 秒，單一程式安裝時，整個檢查與安裝的上限 3 分鐘仍涵蓋得到；兩個實例同時首次啟動、先安裝的那個又等滿 60 秒才失敗時，後一個可能在自己的安裝中途逾時。見 #138。重試後仍失敗才歸安裝失敗、不寫標記；理由是標記在而執行檔內容沒落盤時，之後每次啟動都判成無法執行且不會重裝。標記本身以同目錄建暫存檔、寫入、同步到磁碟、改名，做法與設定檔的儲存相同。
12. 放開鎖。

同一次啟動最多安裝一次：接手另一個行程失敗的安裝算這一次，第 3 步判定損壞而重裝也算這一次。

#### 每一步失敗時

| 失敗 | 安裝狀態 | 畫面、`-check` 與主控台的訊息 | 下次啟動 |
|---|---|---|---|
| 取不到狀態目錄 | 安裝失敗 | 無法取得 nRF Util 安裝目錄：原因 | 同樣檢查 |
| 需要安裝而套件檔不存在（含 release 沒有提供的平台，例如 Linux） | 安裝失敗 | 找不到內附的 nRF Util 套件檔，請放上完整的 release 資料夾 | 同上 |
| 已裝好而套件檔不存在 | 就緒 | 無；記錄檔一行 | 同上 |
| 套件檔雜湊不符或無法讀取（不論是否已裝好） | 安裝失敗；記錄檔與 `-check` 另標出被拒的檔案路徑，比照「未採用：」 | 內附的 nRF Util 套件檔已被更換（雜湊不符），請重新解壓同一版的 release zip | 同上 |
| 等鎖到總期限 | 安裝失敗 | 另一個 nRF Factory 正在安裝 nRF Util，請稍候重新啟動程式 | 重新判定 |
| 要刪除既有目錄而有燒錄在進行或剛被結束 | 安裝失敗 | 另一個 nRF Factory 正在燒錄或剛被結束，暫不安裝 nRF Util；請等燒錄結束後重新啟動 | 重新判定 |
| 刪除既有目錄失敗 | 安裝失敗 | 見第 6 步 | 重來 |
| 已裝好時版本查詢逾時或無法執行 | 安裝失敗；目錄不動 | nrfutil 無法執行（6.8） | 重新判定 |
| bootstrap、install 失敗，或總期限已到 | 安裝失敗；沒有完成標記 | nRF Util 安裝失敗，請重新啟動程式；仍然如此請聯絡工程人員（失敗原因與 nrfutil 輸出只進記錄檔） | 重來 |
| 驗證時解析出的版本不符 | 版本不符；沒有完成標記 | 見第 10 步 | 重來 |
| 驗證時版本查詢逾時、無法執行或解析不出版本 | 安裝失敗；沒有完成標記 | nrfutil 無法執行（6.8） | 重來 |
| 寫完成標記失敗 | 安裝失敗 | nRF Util 安裝失敗，請重新啟動程式；仍然如此請聯絡工程人員 | 重來 |

安裝失敗與版本不符是兩個分開的擋下狀態（C28）：前者的補救是重新啟動，後者重新啟動多半無效、要聯絡工程人員。兩者只會出現在正式模式，與 `toolBlock` 分開記錄；會執行 nrfutil 的 handler（燒錄、偵測）照現有方式回 409。正式模式找不到可採用的 nrfutil 時不屬於這兩者，維持現在的狀態與訊息。

#### 中途被結束之後的收斂

- 判定只有一條：沒有完成標記、或標記與程式不符，就整個重裝。完成標記最後才寫。
- 三個入口都接管停止訊號（6.6）。安裝期間收到任何停止要求都立刻中止：結束 nrfutil 的整個行程樹，留下沒有完成標記的目錄，下次啟動當成半裝重來。
- 只有無法攔截的強制結束（taskkill /F、SIGKILL）會留下仍在寫入的 nrfutil 子行程。Windows 上下次的刪除會因檔案使用中而重試、擋下；Unix 上的殘留列為已知限制（第 11 節）。

### 6.4 套件檔的真實性

- 3rd/MANIFEST.json 新增四筆（每個平台各 core 與 device），欄位比照啟動器：檔名、平台、套件名（新增的 package 欄，值為 nrfutil 或 nrfutil-device，只有套件檔帶；以平台加套件名辨識是哪一個平台的 core 或 device）、元件、上游網址（帶版本的檔案）、版本、版本來源（雜湊與套件索引記載的相同）、大小、SHA-256、授權、授權說明、簽章驗證方式。tarball 本身沒有簽章時照實寫明，真實性只靠雜湊。manifest 格式版本維持 1。
- 分工與啟動器相同：
  - MANIFEST.json 負責來源可稽核，並讓 CI 比對 repo 裡的檔案。
  - 編進程式的雜湊負責工站上的執行期驗證。zip 裡的 MANIFEST.json 與套件檔一樣可以被改，所以執行期不讀 manifest。
- 程式內建：固定的 core 與 device 版本常數（device 沿用 `testedDeviceVersion`，另加 core 的常數）；檔名由平台名與版本組成。每個 GOOS 與 GOARCH 都推得出檔名，沒有特別的「不支援的平台」分支：Linux 上的結果就是找不到套件檔。測試因此能在 Linux 的 build-test 以同名的假套件檔走完整個流程。兩個雜湊由 `make dist` 以 ldflags 寫入新的兩個變數，比照 `bundledNRFUtilSHA256`，每個平台的執行檔只寫入自己平台的兩個值。
- 什麼時候需要套件檔（C9）：
  - 需要安裝時，兩個都必須存在且雜湊相符。
  - 已經裝好、版本相符時：找得到的套件檔照樣比對，不符就擋下；core 套件檔相符時 `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 指向它。找不到時照常就緒，記錄檔寫一行，這個變數指向保證不存在的路徑（6.2）。
  - 所以升級說明要寫「放完整的 release 資料夾」：已釘選 nrfutil 而沒有 3rd 的工站，第一次安裝仍需要套件檔。
- 找套件檔的位置：與內附啟動器相同的 3rd 搜尋順序。兩個套件檔必須在同一個 3rd 裡（C21）。採用設定的 nrfutil 時仍從這裡找套件檔。啟動器與套件檔各自取第一個有內容的 3rd，所以兩者可能來自不同的 3rd。
- 開發建置（`make build` 或直接 `go build`）沒有雜湊，套件檔不比對直接使用，與內附啟動器一致（C12）。完成標記記下的雜湊讓開發建置換了套件檔時也會重裝。
- Makefile：
  - `make dist` 計算四個雜湊，任何一個算不出來就停止；建置後確認每個執行檔含有自己平台的兩個雜湊，比照現有對啟動器雜湊的檢查（linker 對不存在的變數會默默忽略）。
  - `make package` 把各平台的兩個套件檔放進該平台的 zip。
- `make check-3rd` 原本就比對 manifest 列出的每個檔，並拒絕 3rd 裡未列出的檔。PR 2 在 tools/thirdparty 的檢查加了兩類測試：套件檔的項目由套件名、平台對應的平台名與版本組成的檔名必須等於清單記的檔名，看起來像套件檔的項目必須帶套件名，兩個發行平台都必須各有一個 core 與一個 device；以及檔名防呆，每個套件檔的檔名在 Makefile 與 release workflow 中各恰好出現一次、在該平台的那一行，且各平台那一行不含其他平台的套件檔。PR 5 另加一個 go 測試讀 MANIFEST.json，確認 core 與 device 套件檔記載的版本等於程式內建的常數，避免換版時只改了一邊。
- release workflow 的「verify package contents」清單要加上各平台的兩個套件檔。

### 6.5 版本判定與解析

- 解析：不再取第一個非空行，改為在輸出中找第一個符合版本格式的行。core 是「nrfutil」加空白加三段數字的版本，device 是「nrfutil-device」加空白加三段數字的版本。理由：第 3.2 節，啟動器第一次執行或印出新版提示時，第一行可能不是版本。顯示與記錄檔仍用整個符合的那一行。
- `pinNRFUtil` 的「含 nrfutil」判定改為同一個解析成功。
- 每次版本查詢的結果分成四類，對應 6.3 第 3 步：
  - 解析出版本且等於固定版本。
  - 解析出版本但不等於固定版本。
  - device 命令確定不存在：子行程在上限內結束、結束碼非零，且輸出中任何一行（去掉前後空白後）以啟動器表示「沒有這個命令」的那段文字開頭；那段文字只出現在某一行的中間不算。理由：版本行的解析容許啟動器在前面多印提示行，判準若只看第一個非空行，「先印提示行、再印 device 不存在的錯誤」會被歸成無法執行，而無法執行不會重裝，工站就卡住；放寬的代價只是多重裝一次。啟動器 1.4.0 的確切文字已記下（3.1，macOS 與 Windows 相同：結束碼 1，第一行以「Error: nrfutil command `device` not found.」開頭），程式裡寫成常數並附來源。
  - 其他：逾時、無法啟動、解析不出版本、其他錯誤。這一類一律當成「nrfutil 無法執行」，不重裝。理由：第 3.2 節的誤判就是把逾時當成缺東西；逾時重裝只會讓慢的工站每次啟動都重裝。
- 比對：版本要與固定版本完全相同才算相符，不接受較新版（C18）。版本號後面必須是空白或行尾，8.2.0-rc1、8.2.01 之類都不算 8.2.0。
- 不符時的處理：專屬安裝目錄是程式自己的，直接刪掉版本目錄重裝（6.3），不用 `self-upgrade --from-tarball`（C13）。
  - `self-upgrade --from-tarball`：實測 0.2 秒，但只換 core；device 還要另外 `install --tarball --force`，工程人員若手動裝過其他命令也清不掉，等於多出兩條要測的路徑。
  - 刪掉重裝：只有一條路徑，從任何狀態（半裝、版本不符、多裝了命令）都收斂到同一個結果，代價約 1 秒。
- 訊息裡的版本字串一律由常數組成，不在訊息文字裡寫死版本。
- 畫面：就緒時的工具訊息格式不變（core 版本行、device 版本行、J-Link）。擋下時顯示 6.3 表中的訊息，不顯示來源，與現有擋下的顯示方式相同。`/api/state` 不加欄位（6.6）。
- `-check`：
  - nrfutil 一項之前加一行 `[INFO] nRF Util 安裝目錄：` 加路徑；這次有安裝時另加一行 `[INFO]`，說明本次已安裝 nRF Util，後接 core 與 device 的固定版本。
  - 擋下時 nrfutil 一項為 `[FAIL]`，細節是 6.3 表中的訊息，之後各項照現有規則印「無法檢查（nrfutil 未就緒）」，結束碼 1。
  - 開發者模式（不執行確認與安裝）而版本不是固定版本時是一行 `[INFO]`，不影響結束碼。
- `-set-nrfutil`：這次有安裝時，在印出路徑、雜湊與版本之前加一行，說明本次已安裝 nRF Util，後接 core 與 device 的固定版本；安裝或確認失敗時印出 6.3 表中的訊息，不寫設定檔，結束碼 1。
- `-check` 也會安裝（C7）。理由：架站腳本常先跑 `-check`，在沒有網路的新工站上它應該就能收斂到就緒；而且安裝流程只動專屬安裝目錄，有鎖與燒錄中的保護。

### 6.6 安裝中的狀態與停止

正常啟動（C8，正式模式）：

- 順序：開始監聽 → `startupApp` 把安裝狀態設為安裝中，不執行工具檢查 → 開始服務、開 app 視窗 → `signal.Notify`（順序不變）→ 啟動背景的確認與安裝。背景工作在停止訊號接管之後才開始，所以 `runStop` 一定涵蓋它。
- 確認與安裝流程不執行的情況照現在同步處理，不經背景：開發者模式（不論有沒有外部 `NRFUTIL_HOME`）`startupApp` 照舊同步執行工具檢查；正式模式沒有可採用的 nrfutil 時，維持現在的「找不到 nrfutil」等狀態與訊息。行程層測試與 Playwright 的後端都走開發者模式，啟動行為與現在相同。
- 每次正常啟動都會先經過確認階段，即使最後不需要安裝。確認階段的狀態訊息是「正在檢查 nRF Util…」，真的開始安裝時改為「正在安裝 nRF Util…」；已經裝好的工站通常只看到前者一兩秒。
- 背景工作以 `opContext` 取得 context，期限是總期限 3 分鐘；停止要求會取消它（見下）。結束後照現有方式執行工具檢查，再把安裝狀態設為就緒、安裝失敗或版本不符。
- 安裝中的擋下：
  - 安裝狀態是與 `toolBlock` 分開的欄位。會執行 nrfutil 的 handler（燒錄、偵測）在檢查 `toolBlock` 的同一處也檢查它，回 409，訊息就是狀態訊息。
  - `/api/state` 以既有的 `toolBlocked` 與 `toolMessage` 回報擋下與訊息。頁面靠既有的輪詢（每 3 秒，分頁回到前景時立即）顯示與清除：`renderState` 每次輪詢都重新套用這些欄位。安裝結束、轉為就緒之後燒錄與偵測按鈕隨之解鎖，由 PR 5 的 Playwright 測試涵蓋。
  - PR 5 審查後另加兩個欄位：`toolPending` 只在檢查中與安裝中為 true，頁面據此把狀態燈與 nRF Util 一欄的提示框改為中性樣式，因為檢查與安裝是正常的等待，以擋下的紅色顯示會讓操作員誤以為出錯；`installTrace` 是等待、開始與結果各行加上等級（等待與開始為 info，完成為 success，失敗、逾時與已中止為 error），因為原本放進 `notices` 的軌跡會被頁面一律以錯誤樣式顯示，連「完成」也是紅字，且 `notices` 本來只承載未確認燒錄的提示。
  - 安裝中不算 busy：頁面不顯示忙碌，`busyKind` 不加種類。
- 只有真的開始安裝時，主控台、記錄檔與燒錄軌跡才寫「安裝 nRF Util 開始」與「安裝 nRF Util 結果」兩行（6.7）；只確認、沒有安裝時不寫，工具檢查那一行照舊。

停止要求（三個入口共用同一段處理）：

- 確認或安裝進行中收到任何停止要求（關閉 app 視窗、Ctrl+C、關閉主控台視窗、登出或關機，以及 `-check` 與 `-set-nrfutil` 的 Ctrl+C）都立刻中止，不等：
  - 取消 context，以既有的整棵行程樹結束方式結束 nrfutil，等它結束（上限沿用 `abortGrace`），之後才結束程式。
  - 留下沒有完成標記的版本目錄，下次啟動當成半裝重來。
  - 理由：半裝狀態在這個設計裡本來就可以復原，沒有理由讓操作員關視窗後再等到安裝期限；燒錄不能中斷的規則不適用於安裝。
- 正常啟動：`runStop` 收到停止要求時，安裝進行中就照上面中止，不進入等待作業完成的流程；燒錄與偵測在安裝期間本來就被擋下，不會同時進行。燒錄的等待規則不變。
- `-check` 與 `-set-nrfutil`：在確認與安裝之前接管停止訊號，套用同一段處理；中止後印一行，結束碼 1。安裝已開始時是「nRF Util 安裝已中止，下次啟動會重新安裝」；還在確認或等鎖、尚未開始安裝時是「nRF Util 檢查已中止」，因為那時沒有動到版本目錄，不會重新安裝。正常啟動的中止訊息依同一規則。`-set-nrfutil` 的這一行與其他失敗一樣前面加「未設定 nrfutil：」。現在這兩個入口完全沒有接管停止訊號，Ctrl+C 會留下繼續寫目錄的子行程。
- `shutdownWaitLimit` 不需要涵蓋安裝，改由燒錄的逾時推得（燒錄的 5 分鐘加一分鐘）；偵測的 30 秒在它之內。

### 6.7 「安裝 device 命令」按鈕與 /api/install-device

依 main 現況（PR 95、96 合併之後）：

- 移除（C14）：
  - 畫面的 `installButton`、`/api/install-device` 路由與 `handleInstallDevice`、`/api/state` 的 `installTimeoutSeconds`。
  - PR 96 加的安裝忙碌顯示：`busyKind` 的安裝種類、狀態字 INSTALLING、燒錄按鈕的「正在安裝 device 命令」加秒數、`elapsedSuffix` 的安裝計時。
  - 安裝的起始訊息「開始安裝 nrfutil device 命令…（下載需一點時間）」。
  - 安裝失敗的補救是重新啟動程式，走 6.3 的同一個流程。
- `installTimeout`（10 分鐘）改為安裝總期限（3 分鐘）；`shutdownWaitLimit` 依 6.6 改寫。
- 不選「改成重新安裝 nRF Util」：安裝失敗時 handler 已經被安裝狀態擋下，按鈕必須成為例外；它能做的事和重新啟動完全相同。
- 記錄檔：PR 95 加的「安裝 device 命令開始：」（後接 nrfutil-device 與版本）與「安裝 device 命令結果：」兩行，改由安裝流程寫：
  - 開始：「安裝 nRF Util 開始：」後接 core 與 device 的固定版本，加上原因（首次安裝、上次安裝未完成、版本不符或目錄損壞、套件檔已更換）。
  - 結果：「安裝 nRF Util 結果：」後接完成、失敗加原因、逾時，或已中止。失敗時與畫面顯示的訊息相同。因停止要求而中止時，先寫停止的原因（例如「收到 interrupt，停止服務」），再寫這一行，之後才結束。
  - 只有真的開始安裝才寫，與 PR 95「按下但被拒絕時不寫」的原則一致。
- `stop_test.go` 目前以安裝 device 命令當長時間作業測試停止流程，改用燒錄（第 7 節）。

### 6.8 要改的訊息與文件

依 main 現況。第 1 列到第 3 列的新文字是建議，主會話可改。

| 位置 | 現在 | 改為 |
|---|---|---|
| cmd/nrf-factory/main.go，`nrfutilCannotRunText` | 「nrfutil 無法執行」加上新工站第一次執行需要連上網路讓內附的 nrfutil 取得 nRF Util core、確認網路後重新啟動 | 「nrfutil 無法執行（可能被 Windows 或防毒軟體擋下，或工站剛開機仍在掃描），請重新啟動程式；仍然如此請聯絡工程人員」。不再提網路 |
| cmd/nrf-factory/main.go，`probeNRFUtil` 缺少 device 命令的訊息 | 缺少 nrfutil device command；請執行 nrfutil install device= 加 `testedDeviceVersion` | 專屬安裝目錄下由 6.3 處理，不再出現；只剩開發者模式時出現，改為「缺少 nrfutil device 命令」，不再要求執行安裝指令 |
| cmd/nrf-factory/main.go，`nrfutilNotFoundText` | 請先安裝 Nordic nRF Util 與 device command | 只在開發者模式找不到 nrfutil 時出現；改為「找不到 nrfutil」 |
| cmd/nrf-factory/main.go：`handleInstallDevice`、它的兩行記錄、`installTimeout`、`InstallTimeoutSeconds`、`testedDeviceVersion` 的註解 | 安裝 device 命令 | 依 6.7 移除或改寫；`testedDeviceVersion` 保留為固定版本常數之一 |
| cmd/nrf-factory/main.go：`runStop` 與 `waitUntilIdle` | 只看 busy | 依 6.6：安裝進行中收到停止要求就立刻中止安裝，不等待；燒錄的等待規則不變 |
| cmd/nrf-factory/web/index.html | `installButton`、「device 命令已安裝」、起始訊息、`BUSY_MARKS` 的安裝項、`busyKind` 的安裝分支、`installTimeoutSeconds` | 依 6.7 移除 |
| cmd/nrf-factory/main.go，`probeNRFUtilCore` 的註解；cmd/nrf-factory/config.go，`pinNRFUtil` | 只執行 `--version` | `-set-nrfutil` 先執行確認與安裝再探測（C24），註解照實改寫 |
| Playwright：tests/tool.spec.ts、tests/flash-errors.spec.ts、tests/flash-progress.spec.ts、tests/helpers.ts、tests/busy-kind.spec.ts（安裝相關的案例）、tests/app-load.spec.ts 與 tests/reset.spec.ts（斷言 `installButton` 灰化）、tests/global-setup.ts | 斷言按鈕、安裝路由、安裝忙碌顯示與「請執行 nrfutil install device=」 | 移除按鈕與安裝相關的案例；訊息斷言改成新文字；global-setup 依 7.1 隔離 |
| cmd/nrf-factory 的 go 測試 | 斷言舊訊息或呼叫安裝 handler | 見 7.1 的清單 |
| README.md「工站前置條件」 | 內附啟動器在首次執行時另行安裝 core、需要網路；版本表寫 `nrfutil install device=2.19.4` | release zip 內附啟動器與 core、device 的套件檔，程式第一次啟動時裝進專屬安裝目錄；不再寫需要網路 |
| README.md「nrfutil 從哪裡來」 | 「燒錄、偵測與安裝 device 命令都會被拒絕」等句 | 拿掉安裝 device 命令；說明專屬安裝目錄與 `NRFUTIL_HOME` 的規則（6.2） |
| README.md「nRF Util 元件與版本」 | 分層說明、版本表與版本管理指令表（含 `nrfutil install device=2.19.4` 與畫面按鈕） | 版本由程式固定；手動指令只留給開發者模式 |
| README.md「啟動」的選項表：`-check`、`-set-nrfutil` 兩列 | `-check` 只檢查；`-set-nrfutil` 只執行一次版本查詢 | 兩者都可能安裝 |
| README.md「常見問題」 | 「nrfutil 無法執行」列（新工站沒有網路）、「缺少 device command」列、「開始燒錄按鈕灰的」列含安裝 device 命令、「找不到 nrfutil」與「雜湊不符」列含安裝 device 命令 | 改為 6.3 表中的各訊息；拿掉安裝 device 命令 |
| README.md「開發指令」 | — | 加上 6.2 的 `go run` 說明 |
| docs/INSTALL-AND-RUN.md：A 節開頭兩段引言 | 要依 A.2 安裝 device 子命令或按按鈕；core 在首次啟動時經網路安裝 | 工站不需要安裝 nRF Util，第一次啟動自動裝進專屬安裝目錄 |
| docs/INSTALL-AND-RUN.md：A.1 | device 版本對齊畫面「安裝 device 命令」；命令列安裝要帶版本 | 版本由程式固定 |
| docs/INSTALL-AND-RUN.md：A.2 | 安裝 core 之後必須安裝 device 子命令；升級 core 的指令 | 改為專屬安裝目錄的位置、第一次啟動的行為、共用安裝目錄不動、舊版本目錄的手動清理；升級說明寫「放完整的 release 資料夾」 |
| docs/INSTALL-AND-RUN.md：A.4 | 開頭一段提按鈕；`-check` 的 device 命令一項 | 拿掉按鈕；加上 6.5 的 `-check` 新行 |
| docs/INSTALL-AND-RUN.md：A.5 | 先依 A.2 裝好 nRF Util 與 device 命令；`-set-nrfutil` 只執行 `--version`；子命令不在比對範圍；表中各列「安裝 device 命令都被拒絕」 | 釘選的仍是啟動器，安裝目錄仍是專屬安裝目錄；`-set-nrfutil` 會先安裝；套件檔也在雜湊範圍內 |
| docs/INSTALL-AND-RUN.md：B.1 | zip 結構 | 加上套件檔 |
| docs/INSTALL-AND-RUN.md：B.2 的忙碌顯示段落、秒數提示段落、「記錄檔」、「Windows 上各種停止方式」 | 安裝 device 命令的忙碌顯示與 10 分鐘上限；記錄檔的安裝開始與結果行 | 改為安裝中的擋下狀態（6.6）、「安裝 nRF Util 開始／結果」兩行、安裝中的停止行為 |
| docs/INSTALL-AND-RUN.md：B.3、B.4 | 紅燈說明「依訊息安裝後重開程式」；B.4 的「nrfutil 無法執行」「缺少 device command」「開始燒錄按鈕是灰的」與含安裝 device 命令的各列 | 改為 6.3 表中的各訊息與「正在安裝 nRF Util…」 |
| docs/TESTING.md：「Windows 上的工具偵測」「正式版內附 nrfutil 的雜湊比對」兩列、第三層「設定的 nrfutil」一段、換 device 版本的步驟 | `nrfutil install device=2.19.4`、按鈕、改 `testedDeviceVersion` | 改為第 7 節的項目與 6.9 的換版步驟 |
| PLAN.md：「最小技術方案」的現況一點、「平台產物與環境需求」的工站自行安裝 device 命令一點 | 由啟動器安裝 core；工站自行安裝 device 命令 | 照新做法改寫 |
| .docs/decisions/2026-12-01-nrfutil-redistribution.md：「用詞」、「內附的到底是什麼」、檔案表、「決定」、「無法確認的事項」最後一點 | 只談啟動器；最後一點說沒有找到不連網的正式作法 | 延伸到套件檔（決定 1）；最後一點改為以 `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 與 `install --tarball` 安裝已實測。「git-lfs 評估」已依 C16 的決定改寫（不用 git-lfs，6.12） |
| 3rd/NOTICE | 只談 nrfutil 與 nrfutil.exe | 加上四個套件檔：來源、版本、授權識別字，以及完整條文與第三方元件清單在套件檔內的位置；條文以套件檔內附的授權檔為準，不轉載進 NOTICE（產品負責人 2026-12-03） |
| AGENTS.md：`make dist` 與 `make check-3rd` 的說明 | 只寫入啟動器的雜湊 | 加上套件檔的雜湊 |
| .github/workflows/release.yml：verify package contents | 沒有套件檔 | 加上各平台的套件檔 |
| CHANGELOG.md | — | 行為改變：第一次啟動在背景自動安裝固定版本、安裝期間畫面顯示「正在安裝 nRF Util…」、不再使用共用安裝目錄、移除「安裝 device 命令」與安裝中的忙碌顯示、記錄檔的安裝行改名、`-set-nrfutil` 與 `-check` 可能安裝並接管 Ctrl+C、「nrfutil 無法執行」不再提網路 |

已經結案的 ticket（run-06、flash-04 等）與 CHANGELOG 既有條目記載的是當時的行為，不改。

### 6.9 之後換固定版本的步驟

1. 以候選組合在 Windows 與 macOS 各做一輪實機：用專屬安裝目錄、從 tarball 安裝、拔掉網路，執行 `-check` 並燒 L、R 各一次。
2. 從 Nordic 檔案伺服器取各平台 core 與 device 的 tarball，確認雜湊與套件索引的記載相同。
3. 換掉 3rd 裡的舊套件檔，更新 MANIFEST.json 對應的四筆（版本、大小、雜湊、網址、版本來源）。重新檢視套件檔內的授權檔；授權識別字、另列的元件或授權檔在套件檔內的位置有變時，同步 3rd/NOTICE 與決定紀錄。
4. 改程式裡的固定版本常數。比對 manifest 與常數的測試確保兩邊一致；版本目錄名、訊息與 `-check` 輸出都由常數組成，不必另改。
5. `make check-3rd`、`make package`；CI 的 windows-test 以真的啟動器確認從新的套件檔裝到新版本。
6. 第三層：既有工站升級，確認第一次啟動在新的版本目錄安裝、舊的版本目錄原封不動，之後燒錄正常。
7. 文件：README.md 與 docs/INSTALL-AND-RUN.md 的已驗證版本、docs/TESTING.md、CHANGELOG.md（標明既有工站升級後第一次啟動會安裝新版本，舊版本目錄可手動刪除）、決定紀錄的檔案表。

啟動器本身的升版是另一件事，維持現行做法：換 3rd 的執行檔與 manifest，正式版的編入雜湊隨 `make dist` 更新。

### 6.10 既有工站的遷移與回退

- 升級後第一次啟動：版本目錄不存在，依 6.3 安裝。Windows 上預期約 1 秒加上防毒掃描的時間（Windows 11 虛擬機、Defender 開著的實測見 7.3 第 4 項）；之後的啟動多讀一次完成標記、比對找得到的套件檔，並執行兩個版本查詢（工具檢查本來就會執行）。
- 共用安裝目錄完全不動：不讀、不寫、不刪。程式設了 `NRFUTIL_HOME` 之後，啟動器是否仍會寫共用安裝目錄的任何東西（例如它自己的記錄檔），2026-12-05 第八批在 Windows 真實家目錄實測：新版執行前後共用安裝目錄逐檔相同，nrfutil 的記錄檔也沒變（7.3 第 5 項）。
- 磁碟用量：
  - 從 tarball 安裝後約 25 MB（macOS，3.1）；Windows 已量測約 40 MB（3.1）。
  - nrfutil 自己的記錄檔寫在版本目錄的 logs 下，會隨使用增長。macOS 開發機上長期使用的共用安裝目錄，logs 比執行檔還大，單一記錄檔在約 10 MB 時輪替並保留數代；輪替上限的規則未查證。
  - 每次換固定版本會多一個版本目錄，舊的不自動刪除（6.1）。
- 只拿執行檔、沒有 3rd 的工站：現在若採用設定的 nrfutil，`resolveNRFUtil` 在看內附的 3rd 之前就回傳，所以沒有 3rd 也能用。新做法下第一次安裝需要套件檔，找不到會擋下；裝好之後少了套件檔仍照常就緒（C9）。升級說明因此寫「放完整的 release 資料夾」。
- 回退到舊版程式：舊版不設 `NRFUTIL_HOME`，照舊用共用安裝目錄，專屬安裝目錄與完成標記原封不動。既有工站的共用安裝目錄還在，所以照常可用。只用新版架設的工站沒有共用安裝目錄，回退後就回到現行問題：第一次執行要連網取最新的 core，還要按「安裝 device 命令」。產品負責人 2026-12-05 對此的答覆：「可以接受」。再升級回新版時，標記相符，直接就緒。
- 不同版本的程式輪流執行：各自用自己固定版本的目錄，不會互相重裝。

### 6.11 macOS

- 同樣內附對應的 tarball，流程與 Windows 相同（C15）。理由：
  - macOS 是開發與測試平台，release 也有 darwin-arm64 zip。
  - 兩個平台走同一條路徑，Mac 上的第一層與本機實機測試才能涵蓋安裝流程。
  - macOS 上實機燒錄通過的組合是 core 8.2.0 加 device 2.19.1，以及 core 9.0.0 加 device 2.19.4（第 2 節與 3.1）；core 8.2.0 加 device 2.19.4 在 2026-12-05 從套件檔安裝後第一次在 macOS 燒錄成功（7.3 第 11 項與第 5 項的等效情境）。
- 只需要 arm64 的套件檔：release 只有 darwin-arm64。啟動器是 universal，但 core 與 device 是分架構的套件。
- macOS 的檔名、大小與雜湊已記錄（3.1 的表），並已與套件索引比對相符（四個套件檔的 SHA-256 都等於 Nordic 套件索引裡對應版本的 cksum，查詢日期 2026-12-03）。
- 要確認的事：
  - 從下載的 zip 解壓時，套件檔帶隔離屬性，從它安裝出來的執行檔能不能直接執行。現有的 `prepareBundled` 只清啟動器的隔離屬性。

### 6.12 repo 體積與 git-lfs

- 已有的實測大小：
  - 3rd 現有的兩個啟動器約 11.2 MiB 與 5.7 MiB（決定紀錄的檔案表）。
  - Windows 的套件檔：core 3109081 位元組（約 3.0 MiB）、device 9441928 位元組（約 9.0 MiB），合計約 12.0 MiB（3.1 的表）。
  - macOS 的套件檔：core 2815231 位元組（約 2.7 MiB）、device 8660259 位元組（約 8.3 MiB），合計約 10.9 MiB（3.1 的表）。
- 決定紀錄的「git-lfs 評估」是以 3rd 只有兩個啟動器、只在升版時變動為前提，結論是現階段不改用、升版變頻繁時再改用。加入套件檔之後每個平台多一份 core 與一份 device 套件檔，換固定版本時也要換。固定版本目前預期不常換；device 換版變頻繁時，依本節重新評估。
- C16 已定案：不用 git-lfs，套件檔直接進 git，與兩個啟動器的做法相同（產品負責人 2026-12-03）。要在加入套件檔的 PR（第 8 節的 PR 2）之前定案，是因為檔案一旦寫進 git 歷史就無法撤回，之後才改用 git-lfs 也不會讓已經進入歷史的檔消失。當時比較的兩個選項與代價：
  - 不用 git-lfs（採用）：
    - 每次換版，git 歷史累積新的套件檔（兩個平台合計）：只換 device 時約 17.3 MiB（Windows 9.0、macOS 8.3），core 與 device 都換時約 22.9 MiB（Windows 12.0、macOS 10.9）。
    - 沿用現有做法：MANIFEST.json 記雜湊、`make check-3rd` 與 CI 直接比對 repo 裡的檔，不必改任何流程。
  - 改用 git-lfs（未採用）：
    - 每個 clone 與 CI runner 都要裝 git-lfs；CI 的 build-test、windows-test 與 release workflow 的 actions/checkout 都要開啟 LFS。
    - release 流程與 `make check-3rd` 要確認拿到的是實體檔，而不是 LFS 的指標檔。沒拉到 LFS 物件時，3rd 裡會是指標檔，打包與比對不能把它當成套件檔。
    - 公開 repo 的 LFS 頻寬與儲存額度要另外查證。
  - 兩者共同點：真實性都由雜湊負責，git-lfs 不增加保證。
  - device 換版變頻繁時依本節重新評估。
- 授權：四個套件檔的授權清單已檢視，Nordic 兩種條款的逐條對照寫在決定紀錄，3rd/NOTICE 與決定紀錄已隨 PR 2 延伸到套件檔；NOTICE 採指向套件檔內授權檔的寫法，不轉載條文（產品負責人 2026-12-03）。
- 不進版控、由 CI 與打包步驟依 manifest 下載並比對雜湊的做法也可行，但會讓打包依賴 Nordic 伺服器，也和啟動器的現行做法不同，不採用。

### 6.13 安全

- 信任邊界：解壓後的 release 資料夾（3rd 裡的啟動器與套件檔），以及操作員帳號自己的狀態目錄。release 資料夾要放在操作員帳號無法寫入的位置，文件已有這條要求，延伸到套件檔即可。
- 已驗證：
  - 正式版在安裝之前比對兩個套件檔與編入的雜湊，不符就不安裝；已經裝好時，找得到的套件檔也比對。
  - 內附啟動器的雜湊比對照舊。
  - 版本目錄每次啟動都確認版本（6.5）。
- 未驗證（只列標題與狀態）：
  - 專屬安裝目錄內已安裝的執行檔：這一版不在每次執行時重新驗證；狀態為已知、由 #104 追蹤。現況的共用安裝目錄也沒有驗證，所以不比現在差（C23）。
- 專屬安裝目錄的權限見 6.1；Windows 上已在第三層確認（7.3 第 6 項，2026-12-05）：讀 ACL 得知標準帳號的專屬安裝目錄只有 SYSTEM、Administrators 與該帳號本人有權限，其他標準帳號沒有寫入權限；實際嘗試的是這個標準帳號存取內建 Administrator 帳號的 LocalAppData，全部被拒（Administrator 帳號的預設專屬安裝目錄不存在，所以存取的對象是它的 LocalAppData）。兩個標準帳號直接互相存取沒有測。

## 7. 測試

### 7.1 第一層：Mac 上的 go 測試與 Playwright（假 nrfutil）

- 把 `pin_process_unix_test.go` 的編譯式假 nrfutil（`buildFakeNRFUtil`）移到不限平台的測試檔，讓它在 Windows 也能編譯（PR 3），再擴充成模擬啟動器：
  - 讀 `NRFUTIL_HOME`。
  - 目錄沒有 core 時，依 `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 寫入代表 core 的檔；變數指向不存在的路徑時失敗並留下 bootstrap 子目錄（比照 3.1）。
  - 處理 `install --tarball`、兩個版本查詢、沒有 device 命令時的訊息。
  - 以環境變數切換失敗、逾時、版本前多印幾行、回報別的版本、長時間阻塞等模式，並記下收到的環境變數。
  - 現有的 shell 腳本假工具（`writeFakeNRFUtil`）只在 Unix 執行，不適合拿來測這段。
- 純函式：
  - 版本解析與四類分類：第一行不是版本、版本行夾在提示中間、三段數字與較新版、空輸出、逾時、device 命令不存在的訊息。
  - 完成標記的讀寫與比對；套件檔的搜尋順序與雜湊比對（有雜湊、開發建置、只缺一個、只有一個不符）。
  - 子行程環境：正式模式覆寫外部 `NRFUTIL_HOME` 與外部 `NRFUTIL_BOOTSTRAP_TARBALL_PATH`；bootstrap 變數在 core 套件檔驗證過時指向它，否則指向保證不存在的路徑（那個路徑事先存在時先被刪除），從不留空；開發者模式兩個變數都照程式自己的環境原樣傳下去。
  - `stateDir` 收到相對路徑時回傳絕對路徑；取不到狀態目錄時的處理。
- 確認與安裝流程（假啟動器、暫存的狀態目錄）：
  - 6.3 失敗表的每一列各一個測試。
  - 從各種狀態收斂：沒有標記、標記不符、有標記沒有目錄、bin 缺檔、版本查詢回報別的版本。
  - 已裝好時版本查詢逾時：擋下為「nrfutil 無法執行」，目錄與標記不動。
  - 已裝好而套件檔不存在：就緒、記錄檔一行、子行程環境的 bootstrap 變數指向保證不存在的路徑；之後刪掉 core 執行檔時假啟動器失敗，不會取得別的版本。
  - 輪流使用兩組版本常數時，各自的目錄互不重裝。
  - 已裝好時不寫安裝的開始與結果行；有安裝時 `-check` 印出本次已安裝的一行。
  - 總期限：假啟動器長時間阻塞時，在總期限內擋下。
- 鎖：
  - 另一個行程持有鎖時，以輪詢等待並先印說明行；對方完成後不重裝。
  - 對方失敗（沒有寫標記就放開鎖）時，這個行程接手安裝一次。
  - 兩個行程同時第一次啟動只裝一次。
  - Unix 以行程層測試；Windows 的鎖與刪除重試以只在 Windows 編譯的測試涵蓋，在 windows-test 執行。
- 安裝中的狀態與停止：
  - 確認與安裝期間燒錄與偵測的 handler 回 409、`/api/state` 的 `toolBlocked` 與 `toolMessage` 依階段是「正在檢查 nRF Util…」或「正在安裝 nRF Util…」，結束後清除。
  - 安裝中收到任何停止要求（關閉 app 視窗、Ctrl+C、有期限的訊號）都立刻中止：子行程樹被收掉、沒有完成標記、下次啟動重裝；不出現等待作業完成的訊息。
  - `-check` 與 `-set-nrfutil` 在安裝中收到 Ctrl+C：子行程被收掉、結束碼 1（Unix 行程層測試）。
  - 開發者模式不執行確認與安裝、不設兩個環境變數；上傳照現行行為探測並解除「找不到 nrfutil」。
- 入口：`-check` 的新增行與結束碼；`-set-nrfutil` 在新的狀態目錄先安裝再探測；`/api/install-device` 回 404。
- 既有測試要改寫（呼叫安裝 handler、斷言安裝逾時或安裝忙碌狀態的）：`busy_release_test.go`、`concurrency_test.go`、`config_test.go`、`dev_mode_test.go`、`handlers_method_test.go`、`main_test.go`、`pin_process_unix_test.go`、`state_api_test.go`、`stop_test.go`。其中 `stop_test.go` 以安裝 device 命令當長時間作業測試停止流程，改用燒錄。另有斷言舊訊息的 `check_test.go`、`preflight_test.go`、`probe_unix_test.go`、`logfile_test.go`、`startup_process_unix_test.go`。
- 既有測試的隔離：
  - 會啟動程式的行程層測試（`appTestEnv`）與 Playwright 的 `real-backend-jlink-count.spec.ts`，在開發者模式下另設 `NRFUTIL_PATH` 指向假工具、`NRFUTIL_HOME` 指向暫存目錄（開發者模式本來就不安裝，這是為了不碰開發機上的共用安裝目錄，也不觸發連網的 bootstrap）；現有回報 0.0.0-fake 的假工具因此不受版本比對影響。
  - Playwright 的 global-setup 另設 `NRFUTIL_PATH` 指向假工具、`NRFUTIL_HOME` 指向暫存目錄。否則裝了 nrfutil 的開發機會採用真的 nrfutil，在空的目錄上連網 bootstrap。
  - 沒有 `-dev` 的行程層測試（第 3.3 節列的三處）在建置出的執行檔旁放假的 3rd 與同名的假套件檔，並讓編譯式假啟動器回報固定版本。測試建置沒有編入雜湊，假套件檔不經比對（C12），所以 Linux 的 build-test 也能走完；檔名對每個平台都推得出來（6.4）。
- Playwright：移除按鈕與安裝忙碌顯示的案例（6.8 列的檔）；安裝中與擋下訊息的顯示與清除；就緒時工具訊息不變。
- manifest 測試：套件檔記載的版本等於程式常數。

### 7.2 第二層：CI 的 windows-test（真的啟動器與套件檔）

- 新增一個 go 測試：以 3rd 裡真的啟動器與本平台的套件檔、隔離的狀態目錄執行確認與安裝流程。
  - MANIFEST.json 沒有列出本平台的套件檔時跳過（例如 Linux 的 build-test）。
  - MANIFEST.json 列出了本平台、而套件檔不在 3rd 裡時失敗，不跳過。
  - Mac 本機有 macOS 套件檔時也會跑。
- 斷言：
  - 安裝後 core 是 8.2.0、device 是 2.19.4。runner 有網路，而網路路徑會拿到當下最新的 9.x，所以拿到 8.2.0 就證明用的是套件檔。
  - 再跑一次不重裝；刪掉完成標記後重裝；`device list` 照常。
  - 路徑含空白與中文。
  - 記錄每一步的耗時與裝好後的目錄大小。
- 在 Windows 重做第 3.1 節 macOS 那一輪的四項，同樣以指向不存在之代理伺服器的環境變數切斷啟動器的網路：
  - 空目錄、bootstrap 變數指向不存在的路徑：失敗、不退回網路。
  - 已裝好的目錄、變數指向不存在的路徑：兩個版本查詢照常。
  - 已裝好的目錄改名後在新路徑使用：兩個版本查詢與 `device list` 正常。
  - 已裝好的目錄刪掉 core 執行檔、變數指向有效的 tarball：重新 bootstrap 成功、device 命令仍在。
  - 前兩項是 6.2「套件檔不存在時指向保證不存在的路徑」的依據；這四項加上「已裝好的目錄刪掉 core 執行檔、變數指向不存在的路徑：失敗、不退回網路」已在 2026-12-03 於兩個平台確認（3.1）。
- 啟動器 1.4.0 在沒有 device 命令時的確切輸出與結束碼已記下（3.1，兩個平台相同），作為 6.5「確定不存在」的判準；真啟動器測試同時確認這個判準。
- 限制：CI 證明不了「沒有網路時可用」。runner 有網路，以環境變數切斷只擋得住遵守代理設定的連線。拔掉網路只能在第三層確認。

### 7.3 第三層：Windows 11 虛擬機或實機

依 AGENTS.md 與 docs/TESTING.md 的分層，以下要互動桌面、USB 裝置或真的安裝流程：

1. 全新工站（原定阻擋合併，實際情形見本項最後一點）：從 release zip 解壓到沒有用過 nRF Util 的帳號，拔掉網路。
   - GUI 版啟動後先顯示「正在安裝 nRF Util…」再轉為就緒，量測從啟動到頁面可操作與到就緒的時間；`-check` 通過。
   - 實際燒 L、R 各一次並驗證。以 tarball 安裝的 device 命令還沒有燒錄過，這一項同時確認它。
   - 共用安裝目錄沒有被建立。
   - 2026-12-04 已做的部分（PR 117 的建置，Windows 11 虛擬機、ARM 上以模擬執行 x64，Defender 開啟，J-Link 軟體 V9.24a；經產品負責人同意以 prlctl 斷開虛擬機的網路卡）：全新的狀態目錄由 `-check` 從 tarball 安裝並通過，燒 R、L 各一次成功，以 tarball 安裝的 device 命令因此已燒錄過。共用安裝目錄這台虛擬機原本就有，前後逐檔相同，程式沒有讀寫它；共用安裝目錄不會被建立，在第七批以沒有共用安裝目錄的新帳號看過（見下面第七批那一點）。受測的程式是由 release zip 解到全新目錄後執行的。當時沒有用過 nRF Util 的帳號、GUI 版第一次安裝的畫面與時間還沒做（之後都已補做，見下面兩點）。結果與耗時見 docs/TESTING.md。
   - 合併時的實際情形：#117 在 2026-12-05 合併時，上一點列的 GUI 版第一次安裝與沒有用過 nRF Util 的帳號兩項還沒做。GUI 版第一次安裝在合併後當天以 main 補做並通過，那一輪虛擬機的網路卡是接著的；沒有用過 nRF Util 的帳號在同日第七批補做並通過（見下一點）。條件與數字見 docs/TESTING.md 總表「Windows 上的工具偵測」一列。
   - 沒有用過 nRF Util 的帳號，2026-12-05 第七批已做並通過；拔掉網路這一輪沒有做，見本點最後的限制。條件：Windows 11 虛擬機，網路卡接著（Parallels 共用網路）；新建的標準本機帳號，只在 Users 群組、Medium integrity，從沒用過 nRF Util；狀態目錄、設定目錄與暫存目錄都放在這個帳號自己的使用者資料夾（%USERPROFILE%）下；GUI 版、沒有裝置識別設定的專案；#134 合併前最後一版的建置，main 之後只改了測試與文件；nRF54L15 加 J-Link。啟動前這個帳號沒有共用安裝目錄（使用者資料夾下的 .nrfutil），使用者資料夾下也沒有名稱含 nrfutil 或 nordic 的目錄。首次安裝 core 8.2.0、device 2.19.4 從開始到完成 13.3 秒，啟動後 21.7 秒工具就緒，沒有提示；燒 L 成功 15.5 秒。結束後共用安裝目錄沒有被建立；ProgramData、Public、Windows\Temp 與兩個 Program Files 在測試期間沒有新建名稱含 nrfutil 或 nordic 的目錄，新增的只有狀態目錄下的專屬安裝目錄（版本目錄與完成標記）。限制：這一輪網路卡接著，沒有拔掉網路；只燒 L，也沒有執行 `-check`。離線安裝、燒 R 與 `-check` 以 2026-12-04 那一輪為準。共用安裝目錄沒有被建立這一點，在沒有共用安裝目錄的新帳號上已看過；仍不是全新的 Windows。產品負責人 2026-12-05 對這個限制的答覆：「兩輪合起來算數」，也就是離線安裝、燒 R 與 L、`-check` 以 2026-12-04 原帳號那一輪為準，沒有用過 nRF Util 的帳號以第七批這一輪（網路接著、只燒 L）為準，不再補測。第一次執行時測試腳本打錯字，沒抓到連線金鑰（那次首次安裝 16.2 秒、工具檢查正常），在全新的目錄重跑，上面的數字都來自重跑。
2. Windows 10 上重做第 1 項。
   - 不驗證（2026-12-05）：產品負責人表示「不用原生測」。這台 Mac 的 Parallels 只能跑 ARM 版 Windows 11（x64 執行檔經模擬執行），Windows 10 要原生 x64 的機器；這是安排上的理由，不是產品負責人的話。
3. 網路半通（名稱解析得到、但連不上）時，每個 nrfutil 指令是否變慢；同時量拔掉網路時 core 印「有新版」提示前的查詢是否拖慢指令。
   - 2026-12-05 已做（main b1bc290 的 release zip，Windows 11 虛擬機）：只在 hosts 把 nrfutil 執行檔內嵌的兩個主機名指到會逾時的位址（約 21 秒逾時），名稱解析得到、443 連不上。正常網路下這些指令（nrfutil 與 device 命令的版本查詢、device list、`-check`、全新的首次安裝）都不查這些名稱也不建立任何 TCP 連線，安裝走本機的套件檔；半通時各跑 3 次，與基準的差異在雜訊內，沒有約 21 秒的逾時等待，輸出與記錄檔逐行相同，nrfutil 的 log 沒有逾時、重試或新版提示。結論依據的是這些指令沒有任何名稱查詢與連線：半通不會拖慢；拔網路時「有新版」提示前的查詢同樣由此推得不成立，沒有另外在拔掉網路時量。hosts 事後回到原本的位元組並確認名稱解析與 443 恢復。數字見 docs/TESTING.md。
4. 開機後立刻啟動、Windows Defender 即時防護開啟時，確認階段兩個版本查詢的耗時，對照 10 秒的 `probeTimeout`；安裝的耗時，GUI 版與主控台版各一次。
   - 2026-12-05 已做的部分（main c7b104d 的 release zip，Windows 11 虛擬機、ARM 上以模擬執行 x64，Defender 開著，每一項全新的狀態目錄）：這一批只量了安裝耗時，記錄檔安裝開始行到結果行，GUI 版共 7 次是 6.9 到 18.7 秒，`-check` 約 4.5 到 5 秒。
   - 開機後立刻啟動，2026-12-05 第六批以 GUI 版做一次（#134 較早的建置，這部分與 #134 的改動無關；虛擬機關機後開機、登入後立刻啟動，全新的狀態目錄）：首次安裝 7.9 秒，啟動後 9.2 秒工具就緒，版本查詢沒有逾時，沒有碰到 10 秒上限的訊息。主控台版見下一點。
   - 主控台版的開機後啟動，2026-12-05：條件是 #143 合併後 main 的正式建置（`make package`），Windows 11 專業版 26H2 虛擬機、ARM 上以模擬執行 x64，Defender 即時防護開著，內建 Administrator 帳號、全新的狀態目錄，J-Link 不接在虛擬機上；在 Windows 內一般重新啟動、原帳號自動登入，Parallels Tools 一回應就從 Mac 啟動主控台版，沒有改登入設定。下面的數字取自經產品負責人同意重開再做的那一次，第一次的數字見本點的比較。
     - 時間軸（從重新啟動的指令起算）：開機完成 21.1 秒；登入工作階段開始 38.2 秒，explorer 39.8 秒；Parallels Tools 回應 43.1 秒；主控台版行程建立 47.0 秒，即登入後 8.8 秒（從 explorer 起算 7.2 秒）。這是從 Mac 能啟動的最早時間：Parallels Tools 在這次登入後約 5 秒才回應，第一次約 11 秒。
     - 首次安裝 5.8 秒完成。同步那一行是「nRF Util 版本目錄的磁碟同步在第 12 次嘗試成功（共 2.9 秒）」，被擋的原因與第一次相同（nrfutil-device.exe 被另一個行程使用中）。行程建立後 7.3 秒就緒；沒有逾時或碰到上限的訊息。安裝期間 Defender（MsMpEng）的 CPU 平均約單核 43%，峰值約 100%。Ctrl+C 結束碼 0、0.8 秒。
     - 同一次開機以另一個全新的目錄執行 `-check`：結束碼 1、7.7 秒；安裝 5.2 秒，同步第 2 次嘗試成功（1.0 秒）；nrfutil、device 命令與 J-Link 軟體三項 PASS，「找不到 J-Link」FAIL，因為 J-Link 依計畫不接在虛擬機上。
     - 比較第一次（同樣的條件）：開機完成約 82 秒、自動登入約 97 秒；測試腳本出錯，主控台版在登入後約 70 秒才啟動，不算登入後立刻。首次安裝 7.5 秒，同步第 2 次嘗試成功（共 1.1 秒），行程建立到就緒約 11.5 秒，沒有逾時。版本查詢：記錄檔沒有逐次耗時，以行程輪詢估計，安裝後的 device --version 約 1.1 秒，工具檢查的 device --version --json 不到 0.3 秒，遠低於 10 秒的 `probeTimeout`。重做那一次沒有另外量版本查詢。
     - 結論：剛登入時同步被擋得比較久（第 12 次嘗試、2.9 秒，晚約 70 秒啟動的那次是第 2 次、1.1 秒），兩次都遠在 6.3 第 11 步 60 秒的上限內，也都低於原本約 10 秒的上限。
     - 限制：不是在登入的那一刻啟動，最早是 Parallels Tools 回應之後。要更早，得在虛擬機設登入時自動執行，那會改登入設定，所以沒有做。
5. 既有工站升級：共用安裝目錄已有 core 與 device（8.2.0 或 9.0.0 都試）。
   - 升級後第一次啟動在專屬安裝目錄安裝；共用安裝目錄前後的檔案清單與雜湊相同。
   - 之後燒錄正常；再回退到舊版仍可用（帶裝置識別設定的專案回退到舊版後會被整個略過，因為舊版不認得 `identity`）。
   - 2026-12-05 已做的部分（同上條件，J-Link 與一片測試板，沒有裝置識別設定的專案；共用安裝目錄裡是 core 8.2.0 與 device 2.19.4）：新版的 GUI 版以全新的狀態目錄第一次啟動，先顯示「正在安裝 nRF Util…」，安裝約 7 秒、到就緒約 8 秒，裝進專屬安裝目錄（有版本目錄與完成標記）；燒 R、L 都成功，驗證相符。共用安裝目錄從開始到新版燒完，逐檔清單與雜湊完全相同（含它的記錄檔）。接著以 v1.3.0（另一組全新的狀態目錄）啟動約 2.4 秒就緒，燒 L 成功；之後共用安裝目錄只有它自己的兩個記錄檔變大，時間點與 v1.3.0 的檢查和燒錄吻合，v1.3.0 照舊使用共用安裝目錄。
   - 共用安裝目錄是 core 9.0.0 的等效情境，2026-12-05 第六批（macOS arm64，main b1bc290 的 release zip）：HOME 指到測試目錄，裡面放一份 core 9.0.0 加 device 2.19.4 的共用安裝目錄複本，全新的狀態目錄啟動，不燒錄與燒錄各一輪。程式都從內附的套件檔裝 core 8.2.0 加 device 2.19.4，訊息與記錄檔都是內附的版本；燒 R、L 成功，獨立讀晶片與最後燒的 L 相符；那份共用安裝目錄前後雜湊不變，程式沒有碰它。依程式碼，正式模式每次都覆寫 `NRFUTIL_HOME` 與 `NRFUTIL_BOOTSTRAP_TARBALL_PATH`，只有 `-dev` 原樣傳入。與真的工站的差別：家目錄是以 HOME 換的，不是帳號真的家目錄，也不是 Windows。
   - Windows 上帳號真的家目錄裡的共用安裝目錄，2026-12-05 第八批：條件是 Windows 11 虛擬機、內建 Administrator 帳號原有的共用安裝目錄，GUI 版、全新的狀態目錄，#134 合併前最後一版的建置。共用安裝目錄裡是 core 8.2.0 與 device 2.19.4（與內附同版），24 檔約 51.6 MB，與當天稍早的盤點相同。首次安裝 10.9 秒，啟動到就緒 13.4 秒，工具檢查來源是內附（3rd/）；燒 L 15.6 秒成功，獨立讀晶片相符。主控台版以同一個狀態目錄執行 `-check`，結束碼 0、2.2 秒、檢查通過，安裝目錄指向狀態目錄下的 nrfutil-home。結束後共用安裝目錄 24 檔的逐檔大小、SHA-256 與修改時間都相同，各目錄的時間也相同，nrfutil 的記錄檔沒變。結論：程式沒有寫入也沒有採用共用安裝目錄，與上一點 macOS 上 core 9.0.0 的等效情境一致。限制：只燒 L，這一次沒有回退到舊版（回退見下一點）。
   - 涵蓋範圍：Windows 只測了共用安裝目錄與內附同版的情形，其他版本以上上一點 macOS 上 core 9.0.0 的等效情境為準，產品負責人 2026-12-05 接受。
   - 帶裝置識別設定的專案回退到舊版，2026-12-05 第八批：條件是 Windows 11 虛擬機、內建 Administrator 帳號、同一片板子；新版是 #140 合併後 main 的正式建置，舊版是 v1.3.0 的 release zip（已核對雜湊）；新舊版共用同一組狀態目錄、設定目錄與暫存目錄；舊版的 `NRFUTIL_HOME` 指向既有共用安裝目錄的副本，等同既有工站。
     - 新版：全新的狀態目錄首次安裝 6.7 秒，啟動後 7.7 秒就緒；設定起始流水號後燒 L 18.0 秒成功、配到一個號；獨立讀晶片韌體相符，紀錄頁解得出那個號與 L 側。
     - 舊版 v1.3.0：工具檢查來源是內附、core 8.2.0 加 device 2.19.4；帶裝置識別設定的專案被略過，記錄檔與 `/api/state` 的 `projectWarnings` 是「專案 …：含有未知的欄位」，`projects` 是空的；不指定專案燒 L 15.6 秒成功，獨立讀晶片相符；紀錄頁與新版燒完時逐位元組相同，舊版沒有寫裝置識別紀錄。
     - 舊版執行前後：配號紀錄檔的大小、SHA-256 與時間不變；只新增它自己的記錄檔；`inflight` 資料夾的時間變了（它自己的燒錄中標記建了又刪）；專屬安裝目錄沒有被碰；設定目錄前後都是空的；共用安裝目錄的副本只有兩個 nrfutil 記錄檔變大。
     - 升回新版再啟動：沒有安裝行，3.1 秒就緒；配號狀態與回退前相同，成對核對 paired 0、onlyL 1、其他 0。
     - 結論：回退後帶裝置識別設定的專案整個略過，舊版照常燒沒有裝置識別的韌體；配號紀錄、專屬安裝目錄與完成標記原封不動；升回新版直接就緒、配號狀態接續。與 6.10 的回退與再升級預期、以及本項「整個略過」的預期一致（共用安裝目錄以副本代替）。
   - 第 5 項各點都已做完。
6. 一般（非系統管理員）操作員帳號；另一個一般帳號無法寫入那個帳號的專屬安裝目錄。
   - 2026-12-05 第七批已做並通過（條件同第 1 項的第七批那一點，同一個新建的標準本機帳號）：
     - 一般帳號可直接使用 J-Link，不需要提權。GUI 版直接啟動（不經主控台），20 秒內每 15 毫秒列舉可見視窗，新出現的只有 Chrome 的 app 視窗（啟動後約 1.3 秒），nrfutil 子行程附帶的 conhost 沒有可見視窗，沒有黑窗閃出。燒 L 成功 15.5 秒，獨立讀晶片與 L 相符、與 R 不符。
     - 燒錄開始後 4.9 秒關 app 視窗：「app 視窗已關閉，停止服務」與「作業仍在進行，等待完成後才停止」同時出現，8.3 秒後「L 側燒錄成功」，結束碼 0，關窗到結束 9.2 秒，沒有留下暫存映像。
     - 讀 ACL 得到的：受測帳號自己的專屬安裝目錄，ACL 只有 SYSTEM、Administrators 與該帳號本人（完全控制），全部繼承自該帳號的使用者資料夾，所以其他標準帳號沒有寫入權限。
     - 實際嘗試存取的方向：這個標準帳號存取虛擬機平常登入的內建 Administrator 帳號的 LocalAppData（專屬安裝目錄的上層），列目錄、讀檔、建檔、建目錄全部拒絕存取，沒有建出檔案。Administrator 帳號的預設專屬安裝目錄不存在，所以存取的對象是它的 LocalAppData。
     - 限制：這台虛擬機只有一個標準帳號，兩個標準帳號直接互相存取沒有測。系統管理員帳號本來就能寫任何帳號的目錄，不在本項範圍。數字都來自重跑（見第 1 項第七批那一點）。
7. 安裝中強制結束（taskkill /F 與關閉主控台視窗）後重新啟動，收斂到就緒。
   - 2026-12-05 已做（同上條件）：主控台版安裝開始後約 0.15 秒以 taskkill /F 結束，程式立即結束、結束碼 1，nrfutil 子行程約 2 秒內消失，版本目錄只有部分檔案、沒有完成標記；重新啟動以「上次安裝未完成」安裝並完成，約 5 秒就緒。真實的 conhost 視窗在安裝中關閉，約 0.6 秒結束、結束碼 0，記錄檔有已中止的兩行；重新啟動同樣重裝並完成，約 5 秒就緒。舊版本目錄仍被佔用而擋下的那條路沒有走到。
8. 安裝進行中再雙擊啟動一次 GUI 版：第二個行程等待並印說明行，之後就緒或被單一實例的檢查攔下，沒有重複安裝。
   - 2026-12-05 已做（同上條件，同一個狀態目錄）：第二個行程約 2 秒後跳出「nRF Factory 已經在執行（瀏覽器設定檔使用中）。請關閉舊的視窗後再啟動。」的對話框，按下後結束碼 1；全程只有一組安裝開始行，版本目錄完整、完成標記存在。與本項的寫法不同：第二個行程是被單一實例的檢查攔下，沒有走到安裝的等待，說明行沒有出現；等待與說明行在第 10 項的兩個 `-no-browser` 實例看到。
9. `-check` 安裝進行中按 Ctrl+C，以及 GUI 版安裝進行中關閉 app 視窗：程式立刻結束、沒有留下 nrfutil 子行程，下次啟動收斂到就緒。
   - 2026-12-05 已做（同上條件）：`-check` 安裝中按 Ctrl+C，約 0.6 秒結束、結束碼 1，輸出有已中止的兩行，nrfutil 子行程約 0.7 秒內消失，下次啟動重裝並完成，約 5 秒就緒。GUI 版安裝中關閉 app 視窗，約 0.8 秒結束、結束碼 0，記錄檔有同樣兩行，子行程約 1 秒內消失，下次啟動約 8 秒就緒。
10. 兩個 `-no-browser` 實例同時第一次啟動；一個實例燒錄中執行 `-check`。
    - 2026-12-05 已做（同上條件）：兩個 `-no-browser` 實例（不同埠、同一個全新的狀態目錄，幾乎同時啟動），第一個安裝並約 5 秒就緒，第二個印「另一個 nRF Factory 正在檢查或安裝 nRF Util，等待它完成…」，約 6 秒就緒，只安裝一次。一個實例燒 L 進行中以同一個狀態目錄執行 `-check`（J-Link 與一片測試板，沒有裝置識別設定的專案）：約 0.9 秒結束、結束碼 0，四項 PASS 之後是略過 J-Link 連線檢查的 `[INFO]` 與「檢查通過」；進行中的燒錄不受影響，約 15 秒成功，驗證相符。
11. macOS：從下載的 zip（帶隔離屬性）解壓，第一次啟動安裝並燒錄一次。2026-12-05 已做的部分（main c7b104d 的 zip，macOS arm64，Gatekeeper 啟用）：解壓後執行檔、`3rd` 的 nrfutil 與兩個套件檔都帶隔離屬性，從命令列以 `-no-browser` 啟動沒有被擋，從套件檔裝到 core 8.2.0 加 device 2.19.4，裝進去的 nrfutil 沒有隔離屬性，燒 R、L 各一次成功；細節記在 docs/TESTING.md。限制：隔離屬性是以 xattr 手動加在 zip 上的，不是真的下載。
    - 從 Finder 雙擊，2026-12-05 第六批（macOS arm64，同樣手動加隔離屬性，以 open 開啟，與 Finder 雙擊同一條路）：Gatekeeper 擋下，程式沒有執行。對話框標題「未打開「nrf-factory-darwin-arm64」」，按鈕是「完成」與「丟到垃圾桶」（後者是預設鈕），另有說明鈕，沒有打開的按鈕。在系統設定的「隱私權與安全性」按「仍要打開」放行後，程式在一個終端機視窗裡啟動並開了 Chrome 的 app 視窗，首次安裝約 1 秒完成。放行之後同一份檔案再開是否不再跳框沒有驗證。操作員的處理步驟寫在 docs/INSTALL-AND-RUN.md B.2 節「macOS Gatekeeper」。
12. 以 Nordic 安裝程式附的 nrfutil 執行 `-set-nrfutil`，在全新的帳號上確認它同樣遵守兩個環境變數。
    - 2026-12-05 的進展：nRF Connect for Desktop 5.4.1 的安裝程式不經詢問就會附帶安裝 VC++ 執行階段與 Nordic 的 USB 驅動程式，決定不在虛擬機安裝。安裝程式的簽章有效，裡面沒有啟動器，帶的是預先裝好的 core 8.1.1 sandbox（device 2.19.3）。改為在第二個帳號以安裝程式裡的 nrfutil.exe 執行 `-set-nrfutil`，實際測的是 11 節所列「釘選的是 core 執行檔而不是啟動器」的情形；預期不會照環境變數從套件檔裝出 8.2.0，而在版本不符時被擋下（實測：照了環境變數，但裝不出 core 8.2.0，版本不符時被擋下）。
    - 2026-12-05 第七批已做：擋下，符合 6.3 的預期。條件：與第 1 項第七批同一個從沒用過 nRF Util 的標準帳號，全新的目錄；被指定的檔案是 nRF Connect for Desktop 5.4.1 安裝包裡附的 nrfutil.exe（core 8.1.1 本體，簽署者 Nordic Semiconductor），從安裝包解出，沒有安裝 nRF Connect for Desktop。
      - 主控台版 `-set-nrfutil` 指定這個檔：結束碼 1，9.1 秒。輸出「安裝 nRF Util 開始：core 8.2.0、device 2.19.4（首次安裝）」與「安裝 nRF Util 結果：失敗：nRF Util 版本不符（core 8.1.1、device 2.19.4；應為 core 8.2.0、device 2.19.4），請聯絡工程人員」；標準錯誤是「未設定 nrfutil：nRF Util 版本不符（…），請聯絡工程人員」。
      - 之後這個帳號的共用安裝目錄沒有建立；設定目錄是空的，沒有寫入設定檔；被指定那個檔所在的目錄前後沒有變動。
      - 依 nrfutil 的 log，core 8.1.1 本體照 `NRFUTIL_HOME` 把內附的 device 2.19.4 套件檔裝進專屬安裝目錄，裝完的版本檢查不符才擋下。釘選的是 core 本體時同樣遵守兩個環境變數，沒有碰共用安裝目錄。
      - 留下的狀態：版本目錄（名稱是應有的 core 8.2.0 加 device 2.19.4）只有 device 的檔案，沒有 nrfutil 執行檔，也沒有完成標記。
      - 再執行一次：結束碼 1，5.1 秒，開始行是「（上次安裝未完成）」，結果相同；device 被重新解包，沒有新增檔案。每次執行 `-set-nrfutil` 都會重裝一次 device（版本不符時不寫完成標記）。
      - 限制：設定沒有成功，所以沒有以釘選狀態啟動 GUI 版，也沒有燒錄。
      - 擋下後留下的版本目錄，下次正常啟動以「上次安裝未完成」重裝並修好（同一個標準帳號與狀態目錄，GUI 版不加 `-dev`，設定目錄是空的）：記錄檔安裝開始行到完成行 29.3 秒，工具檢查來源是內附、nrfutil 8.2.0 加 nrfutil-device 2.19.4，nrfutil 的 log 全是 8.2.0；修好後的 nrfutil 本體與全新安裝裝出的相同，完成標記有寫出；設定目錄仍是空的，共用安裝目錄不存在。觀察（原因未證實）：啟動到安裝開始行隔 13.1 秒（平常十幾毫秒）；安裝 29.3 秒，比全新安裝約 13 秒長。條件與細節見 docs/TESTING.md。

產品負責人 2026-12-05 決定：#92 等上面還沒做的項目也有實機紀錄才結案。同日第八批之後還沒做的是第 2 項（Windows 10）與第 4 項主控台版的開機後立刻啟動；之後產品負責人表示「不用原生測」，第 2 項改為不驗證（理由見該項），還沒做的只剩第 4 項主控台版的開機後立刻啟動。目前的紀錄：第 1 項依產品負責人決定以兩輪合計為準；第 2 項不驗證；第 4 項主控台版是在從 Mac 最早能啟動的時間啟動，不是登入那一刻（限制見該項）；其餘各項都有實機紀錄。據此，上面寫的結案條件已滿足。第 5 項已全部做完（共用安裝目錄在 Windows 只測同版本、其他版本以 macOS 的等效情境為準，產品負責人同日接受）。各項下面寫的「要原生 x64 的機器」這類條件是安排上的需要，不是產品負責人的決定。

## 8. PR 拆分

| PR | 內容 | 驗收條件 | 依賴 |
|---|---|---|---|
| 1（已合併，#108） | 版本解析改為找符合格式的行（`firstOutputLine` 的呼叫端與 `pinNRFUtil` 的判定） | 7.1 的版本解析測試；現行行為只差在多印的行不再造成誤判 | 無 |
| 2（已合併，#111） | 3rd 加入四個套件檔、MANIFEST.json、3rd/NOTICE、決定紀錄的延伸、`make package` 打包、release workflow 的內容清單。不含產品程式（只動 tools/thirdparty 的測試） | `make check-3rd` 與 `make package` 通過；zip 多了套件檔，程式行為不變 | 已滿足：macOS 的套件檔已取得並與套件索引比對、C16 已定案、套件檔的授權清單已檢視（6.12） |
| 3（已合併，#107） | 把編譯式假 nrfutil 移到不限平台的測試檔，在 Windows 也能編譯；只搬移，不改行為 | 既有測試在 Mac、Linux 與 windows-test 照常通過 | 無 |
| 4（已合併，#109） | 確認與安裝流程本身，全部放在新檔：固定版本的 core 常數、版本目錄與完成標記、鎖、分類、刪除重試、子行程環境的輔助函式、擴充後的假啟動器與 7.1 的流程測試；windows-test 的真啟動器測試（7.2） | 流程與鎖的測試通過；7.2 的測試在 PR 2 合併前跳過，PR 2 合併後必須在 windows-test 通過；沒有任何呼叫端，主線行為不變 | 3（假啟動器要能在 Windows 編譯）；不必等 2：manifest 沒有列出本平台的套件檔時真啟動器測試跳過，2 合併後它才開始執行，列出而缺檔時失敗 |
| 5（已合併，#117，2026-12-05） | 接進入口：正常啟動的背景安裝與安裝狀態、`-check` 與 `-set-nrfutil` 的同步安裝與停止處理、`runStop` 在安裝中的立即中止、所有 nrfutil 呼叫改走輔助函式（含兩個 J-Link 查詢）、`stateDir` 轉絕對路徑、`main` 寫 `NRFUTIL_HOME`；移除按鈕、路由與安裝忙碌顯示；6.8 的訊息；Makefile 的雜湊寫入與檢查；`shutdownWaitLimit`；manifest 與常數一致的測試；7.1 的既有測試改寫與隔離；6.8 列出的使用者文件與 CHANGELOG | 7.1 全部、7.2 通過；Playwright 確認安裝結束轉為就緒後燒錄與偵測按鈕解鎖（6.6）；7.3 第 1 項的結果記在 PR | 1、2、4（Makefile 把套件檔的雜湊編進正式版，需要套件檔已在 3rd） |
| 6 | 第三層其餘項目的紀錄、docs/TESTING.md 的實測結果、ticket 結案 | 7.3 的紀錄 | 5 |

- 每個 PR 合併後 main 都能正常使用：
  - 1 只改解析，行為除了少了誤判之外不變。
  - 2 只增加 zip 的內容；程式不讀這些檔。
  - 3 只搬移測試輔助。
  - 4 只新增沒有呼叫端的檔案；真啟動器測試在 windows-test 執行。
  - 5 一次切換：自動安裝、移除按鈕與文件同時上線。
- 1、2、3 改的檔案不重疊，當初可以平行（1、2、3、4 已合併）：1 只改 main.go 的版本解析與 config.go 的 `pinNRFUtil`；2 不動產品程式（只動 tools/thirdparty 的測試），Makefile 只改 `package` 目標；3 只動測試檔。Makefile 的 `dist` 目標留給 5。
- 5 不再拆：移除按鈕之前必須已經有自動安裝，否則新工站無法安裝 device 命令；而自動安裝上線之後，按鈕的索引式安裝在沒有網路時必定失敗。使用者文件放在同一個 PR，是因為驗收條件第三條要求文件與行為一致。文件可由另一位作者在同一個分支上平行起草，合併前併入。
- 6.13 的未驗證項目由 #104 追蹤，不在這組 PR 內。

## 9. 驗收條件對照（issue 92）

| 驗收條件 | 對應 |
|---|---|
| 作法已查證並決定 | 第 2 節的決定、第 3 節的實測與第 10 節的設計決定。C16 已定案（不用 git-lfs，2026-12-03）；3rd/NOTICE 與決定紀錄已隨 PR 2 延伸到套件檔 |
| 新工站從空的安裝目錄取得的 core 版本符合決定的作法 | 7.2 在 CI 以真啟動器確認裝到 8.2.0；7.3 第 1 項在拔掉網路的全新工站確認（2026-12-04 已在斷開網路卡的 Windows 11 虛擬機以全新的狀態目錄確認，尚未做的部分見 7.3） |
| docs/INSTALL-AND-RUN.md 的安裝章節與實際行為一致 | PR 5 依 6.8 改寫 A 節與 B.1 到 B.4；PR 6 補實測結果 |

## 10. 設計決定

不屬於第 2 節、經架構審查定案的設計決定。編號沿用草稿，刪除的項目保留編號。

- C1：併入 C4。
- C2：`stateDir` 本身把相對路徑轉成絕對路徑。理由：`NRFUTIL_HOME` 與其他使用狀態目錄的地方都需要絕對路徑，在源頭處理一次就夠。
- C3：取不到狀態目錄時擋下，不退回共用安裝目錄。理由：退回共用安裝目錄違反決定 2。審查沒有另外表示意見，維持草稿的選擇。
- C4：專屬安裝目錄是狀態目錄下 `nrfutil-home` 裡以兩個固定版本命名的子目錄，直接裝在最終位置、最後寫完成標記；沒有完成標記就刪掉重來，Windows 上遇到使用中的檔有限次重試後擋下；舊版本目錄不自動刪除。理由：不同版本的程式輪流執行時不互相重裝，也不需要改名舊目錄。
- C5：只有 `main` 寫行程環境；安裝與探測函式以參數取得安裝目錄、自己組子行程環境，所有 nrfutil 呼叫（含兩個 J-Link 查詢）走同一個環境與隔離的輔助函式。理由：環境由參數決定，測試不必改全域環境，也不會有漏設的執行點。
- C6：開發者模式整段維持現在的行為：不設 `NRFUTIL_HOME` 與 bootstrap 變數、用共用安裝目錄（外部給了 `NRFUTIL_HOME` 就尊重）、不執行確認與安裝、不比對版本；上傳照現在的行為探測並解除「找不到 nrfutil」；Playwright 的 global-setup 與行程層測試自己設定 `NRFUTIL_PATH` 與 `NRFUTIL_HOME` 來隔離；開發說明寫明 `go run` 找不到 3rd 的情況。理由：除錯要能用自己的環境，開發機上的自動測試不能觸發連網的 bootstrap。
- C7：正常啟動、`-check`、`-set-nrfutil` 都執行同一個確認與安裝流程。理由：每個入口的第一個 nrfutil 呼叫都會碰到專屬安裝目錄（第 5 節）。
- C8：正常啟動時先開始服務與開 app 視窗，在背景安裝；安裝中是獨立的擋下狀態，handler 回 409，頁面經既有輪詢顯示與清除；安裝以 `opContext` 登記、由 `runStop` 停止；`-check` 與 `-set-nrfutil` 同步安裝；三個入口在安裝中收到任何停止要求都立刻中止並收掉 nrfutil 的行程樹，下次啟動當成半裝重來；`shutdownWaitLimit` 不涵蓋安裝；等待其他行程前先印說明行；輸出標明這次有安裝。理由：GUI 版不能在安裝期間毫無畫面；半裝可以復原，所以停止時不必等，但不能留下繼續寫目錄的子行程。
- C9：只有需要安裝時套件檔才是必要的；已裝好時找得到的套件檔照樣比對，相符時 bootstrap 變數指向它、不符就擋下，找不到則照常就緒、記一行，bootstrap 變數指向保證不存在的路徑。理由：已釘選 nrfutil 的工站不必為了已經裝好的東西保留 3rd，而被更換的套件檔仍會被發現。
- C10：整個流程一個總期限 3 分鐘，涵蓋等鎖與接手；安裝後的版本查詢各 30 秒，確認階段沿用 10 秒。理由：正常約 1 秒，總期限只防卡死，`-check` 與架站腳本也有確定的最長等待。（Windows 11 虛擬機的實測耗時見 7.3 第 4 項。）
- C11：由單一獨佔鎖取代共享加獨佔兩種鎖：只在確認與安裝期間持有、不阻塞地輪詢、取得後重讀完成標記、對方失敗時接手一次；Windows 以 kernel32 的 LockFileEx 實作，不引入 x/sys。理由：版本目錄讓執行中的行程不必防止別人重裝同一目錄，鎖只需要排除同時安裝。
- C12：開發建置不比對套件檔的雜湊。理由：與內附啟動器一致；完成標記的雜湊仍讓換了套件檔的開發建置重裝。
- C13：版本不符時刪掉版本目錄重裝，不用 `self-upgrade --from-tarball`。理由：只有一條路徑，從任何狀態都收斂到同一個結果。
- C14：移除「安裝 device 命令」按鈕、`/api/install-device` 與安裝忙碌顯示，並改寫依賴它們的既有測試。理由：重新啟動就能做到同樣的事，按鈕的索引式安裝在沒有網路時必定失敗。
- C15：macOS 也內附套件檔並走同一流程。理由：Mac 上的測試才能涵蓋安裝流程。
- C16：套件檔不用 git-lfs，直接進 git（產品負責人 2026-12-03）。理由：與兩個啟動器的做法相同，clone 與 CI 都不必改；固定版本目前預期不常換，歷史累積可以接受；device 換版變頻繁時依 6.12 重新評估。當時兩個選項的代價見 6.12。
- C17：刪除，理由見 3.1。
- C18：版本完全相同才算相符，不接受較新版。理由：決定 4。
- C19：完成標記的內容是裝進去的版本加上套件檔的雜湊，放在版本目錄旁、`NRFUTIL_HOME` 之外；套件檔找不到時只比對版本。理由：nrfutil 看不到它，也不會被當成安裝內容的一部分。
- C20：刪除。`signal.Notify` 的位置不變，背景安裝在它之後才開始（C8）。
- C21：套件檔用與內附啟動器相同的 3rd 搜尋順序，兩個必須在同一個 3rd 裡；採用設定的 nrfutil 時也從這裡找。啟動器與套件檔各自取第一個有內容的 3rd，兩者可能來自不同的 3rd。理由：與啟動器同一套規則，文件只要說一次。
- C22：比對雜湊前不先把套件檔複製到私有目錄。理由：啟動器本身也直接從 3rd 執行，套件檔比照處理。
- C23：這一版不在每次執行時重新驗證已安裝的執行檔，由 #104 追蹤；公開文件只列標題與狀態。理由：不比現況差，現在的共用安裝目錄也沒有驗證。
- C24：`-set-nrfutil` 先執行確認與安裝再探測，不再只執行 `--version`。理由：第 5 節的不變條件。
- C25：刪除。開發者模式不執行安裝流程，上傳照現在的行為（C6）。
- C26：`NRFUTIL_HOME` 一律設定；`NRFUTIL_BOOTSTRAP_TARBALL_PATH` 也一律設定，不留空：core 套件檔這次驗證過時指向它，否則指向狀態目錄下保證不存在的路徑；兩者都只在正式模式設定，開發者模式不設（C6）。理由：不從未驗證的檔 bootstrap，core 損毀時啟動器失敗而不是連網取最新版（依據 2026-12-03 的實測，macOS 與 Windows 兩個平台都已確認；套件檔加入 3rd 的 PR 合併後由 windows-test 持續驗證，在那之前這個測試跳過，證據是 2026-12-03 的實測（3.1））。
- C27：要刪除既有的版本目錄時，先以 `inflightActive` 確認沒有燒錄在進行或剛被結束，成立就擋下。理由：不在另一個實例燒錄時刪掉它正在用的檔。
- C28：安裝失敗與版本不符是兩個分開的擋下狀態，只出現在正式模式，與 `toolBlock` 分開記錄；前者補救是重新啟動，後者要聯絡工程人員；「找不到 nrfutil」不屬於這兩者，維持現在的狀態與訊息。理由：兩者的處置不同，訊息也要分開；找不到 nrfutil 的處理與這份設計無關，不改。

## 11. 未解決問題與風險

阻擋 PR：

- 以 tarball 安裝的 device 命令在拔掉網路的 Windows 工站實際燒錄（7.3 第 1 項，擋 PR 5）。已在 2026-12-04 完成：Windows 11 虛擬機（ARM 上以模擬執行 x64）斷開網路卡，由 tarball 安裝後燒 R、L 各一次成功；共用安裝目錄前後逐檔相同，全新的 Windows 上不建立共用安裝目錄是由此推得；沒有用過 nRF Util 的帳號已在第七批看過，見 7.3 第 1 項。第 1 項已依產品負責人 2026-12-05 的決定以兩輪合計為準（見該項）。

需要產品負責人回答：

- 只用新版架設的工站回退到舊版時，需要網路與按鈕（6.10），可否接受：已回答，產品負責人 2026-12-05：「可以接受」。

需要實機或查證：

- nrfutil 記錄檔的輪替上限（Windows 從 tarball 安裝後的磁碟用量已量測約 40 MB，見 3.1）。
- 設了 `NRFUTIL_HOME` 之後，啟動器是否仍寫共用安裝目錄的任何東西：2026-12-05 實測不會（見 7.3 第 1 項第七批與第 5 項第八批）。
- 開機後立刻啟動時確認階段的版本查詢是否逾時：2026-12-05 GUI 版與主控台版都確認沒有逾時（見 7.3 第 4 項）。
- 網路半通時每個指令是否變慢（7.3 第 3 項）：2026-12-05 確認不會，這些指令不查名稱也不連外。
- 1.4.0 以外的啟動器是否同樣遵守兩個環境變數。釘選的是 core 執行檔而不是啟動器時的行為，2026-12-05 已確認（7.3 第 12 項）：同樣遵守兩個環境變數，由版本檢查擋下。

已知限制：

- 無法攔截的強制結束之後留下的 nrfutil 子行程，在 Unix 上可能影響下一次安裝（6.3）。狀態：已知，這一版不處理。
- 服務執行期間不持有鎖，所以另一個行程可能刪除執行中的實例正在用的版本目錄。刪除只發生在兩種情形：沒有完成標記的半裝目錄，而刪除的行程持有獨佔鎖；或版本查詢解析出不符的版本，這時正在執行的那個實例本來也已經壞了。燒錄中的情況另由 C27 擋下。
- `NRFUTIL_BOOTSTRAP_TARBALL_PATH` 指向不存在的路徑可防止連網 bootstrap，這一點已在 macOS 與 Windows 兩個平台確認（2026-12-03，macOS arm64 本機與 GitHub 代管的 Windows x64 runner）；這只涵蓋內附的啟動器 1.4.0。
- CI 證明不了離線可用，只有第三層拔掉網路的測試能證明。
- 另一個執行中的程式正在燒錄時，重裝前的燒錄中檢查與刪除之間有時間差。狀態：未處理，機率低。

給 PR 5 的事項：

- 使用者文件要寫：完成標記在、而 nrfutil 無法執行時的恢復方法。處理：寫在 docs/INSTALL-AND-RUN.md 的 A.2 節「完成標記在、nrfutil 卻無法執行時」，B.4 節與 README.md 的常見問題指向它。
- 確認與安裝的結果不是就緒時，不得執行任何 nrfutil。處理：不是就緒的結果所帶的環境是零值，`nrfutilCommand` 拒絕組出指令；handler 由安裝狀態擋下（409）。測試：TestNoNRFUtilRunsWithoutAReadyResult、TestStartupInstallFailureKeepsHandlersRefused、TestEveryNRFUtilCallCarriesTheDedicatedEnvironment。
- 正式入口一定要傳入燒錄中的判斷函式。處理：三個正式入口都經同一個函式組出選項，這個函式一律傳入對狀態目錄 inflight 資料夾的燒錄中判斷。測試：TestStartupWaitsForAnotherInstanceFlashing、TestStationFlashActiveReadsTheStateDir。
- Nordic 若改變 tarball 格式或這兩個環境變數的行為，換版時要重新實測；6.9 的第 1 步與 7.2 會發現。處理：不變，仍是換版步驟的一部分（6.9 第 1 步、7.2）。
- app 視窗開不起來（找不到瀏覽器、無法啟動 app 視窗）時，程式經對話框或 stderr 結束，這條路徑不經停止流程，背景的確認與安裝會被留下繼續寫版本目錄。舊視窗還開著（app 視窗在載入頁面前就結束）的那條路徑不同：它先走停止流程，安裝在那裡已經中止，之後才顯示對話框。處理：兩條路徑結束之前都先中止安裝並等 nrfutil 的行程樹結束（上限 `abortGrace`；已中止時立即返回），未確認燒錄的提示在鎖內複製後才交給對話框。測試：TestWindowFailureAbortsTheStartupInstall（安裝進行中走這條路徑，之後沒有殘留的啟動器行程、沒有完成標記，-race 無報告）。
- `-set-nrfutil` 的安裝過程訊息不加前綴（`-check` 的加 `[INFO] `）；`-check` 找不到狀態目錄時不印 nRF Util 安裝目錄那一行。
- 安裝就緒之後的 J-Link 檢查若因停止要求被取消，讀不到 J-Link 版本會被誤報為 J-Link 的問題。處理：正常啟動的背景工作只帶可取消、不帶期限的 context，總期限只由確認與安裝流程自己套用，長時間安裝之後的 J-Link 檢查不被截短；J-Link 檢查之後 context 已取消時，不更新工具狀態、不寫「工具檢查：」那一行，擋下的訊息是「nRF Util 檢查已中止」。測試：TestCancelledJLinkCheckAfterInstallSaysCheckAborted、TestJLinkCheckAfterALongInstallRunsInFull。
