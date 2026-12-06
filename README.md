# nRF Factory

工廠端 nRF 韌體燒錄桌面程式。啟動後在本機 `127.0.0.1` 開單一頁面，選外部 `.hex`、選 L/R、燒錄，並以彩色 log 與成功計數回報結果。

主目標平台：**Windows 10 / 11 x64**。macOS（Apple Silicon）可作開發與驗證。

Windows 10 與原生 x64 的 Windows 沒有實機驗證過，v1.4.0 與內容相同的 v2.0.0 也不驗證：Windows 上的實機驗證只在 Apple Silicon Mac 的 Parallels 虛擬機做，那裡只能跑 ARM 版的 Windows 11，x64 執行檔經模擬執行。自動測試另外在 CI 的 Windows x64 runner 上執行，不接硬體。

---

## 需求摘要

原始需求（PC Win 10/11 工廠燒錄）：

1. 燒錄檔案不嵌入程式，執行時由操作者選取。
2. 系統：Windows 10、Windows 11。
3. 佈局：
   - 顯示選取的檔名
   - L / R 側別按鈕（亮暗）
   - 燒錄、清除計數
   - Terminal：初始／燒錄／清除為白，失敗紅，成功綠
   - L、R 成功計數
4. 工具環境：
   - 啟動時偵測 nRF Util（`nrfutil device`）與 SEGGER J-Link
   - 缺少時在畫面列出缺哪一項與安裝方式
   - 工具不嵌入程式；release zip 的 `3rd/` 內附 Nordic 的啟動器（nrfutil 執行檔）與該平台的 nRF Util core、device 命令套件檔，程式自行安裝固定版本；J-Link 由工站自行安裝

---

## 使用說明

### 工站前置條件

程式執行檔本身**不嵌入** Nordic / SEGGER 工具。release zip 內附 Nordic 的啟動器（nrfutil 執行檔，`3rd/nrfutil`、`3rd/nrfutil.exe`）與該平台的 nRF Util core 8.2.0、device 命令 2.19.4 的套件檔（tarball），來源、版本與 SHA-256 記在 `3rd/MANIFEST.json`，授權聲明在 `3rd/NOTICE`。程式第一次正式啟動時，從這兩個套件檔把 core 與 device 命令裝進專屬安裝目錄，工站不需要另外安裝 nRF Util；J-Link 工站需先裝好。  
**固定版本、安裝目錄與 J-Link 的官方下載步驟**見 **[docs/INSTALL-AND-RUN.md](docs/INSTALL-AND-RUN.md)** 的 A 節。

| 項目 | 版本 | 用途 |
|------|------|------|
| [nRF Util](https://www.nordicsemi.com/Products/Development-tools/nRF-Util) core 與 device 命令 | core **8.2.0** · device **2.19.4**，由程式固定並從內附的套件檔安裝。這個組合在 Windows 11 測試機以經網路安裝的方式燒錄通過；從套件檔安裝的 device 命令 2026-12-04 在斷開網路卡的 Windows 11 虛擬機燒錄通過；2026-12-05 在 macOS 上以從套件檔安裝的這個組合燒 R、L 各一次成功（見 docs/INSTALL-AND-RUN.md 的 A.1 節） | 列舉與燒錄 |
| [SEGGER J-Link Software](https://www.segger.com/downloads/jlink/) | **依 nrfutil 報的 tested 版**（device 2.19.1 與 2.19.4 都對應 **V9.24a**；取法見下節，勿以某台機器現裝版為準） | probe 驅動；`JLinkExe` / `JLink` 在 `PATH` |
| USB **剛好一顆** J-Link | — | 0 顆或多顆都會在燒錄時報錯 |

正式模式只採用工程師以 `-set-nrfutil` 設定的 nrfutil 或內附的 `3rd`，不採用 PATH 上的 nrfutil；細節見下節。工站的檢查以 `-check` 為準（見下方「啟動」的選項表）：在終端機直接執行的 nrfutil 指令查的是共用安裝目錄，不是程式使用的專屬安裝目錄。

### nrfutil 從哪裡來

正式模式（沒有 `-dev`）依序只找兩個來源：

1. 設定的 nrfutil：工程師執行一次 `-set-nrfutil <路徑>`，程式把那個檔的實際路徑與 SHA-256 記在本帳號的設定檔。每次啟動時，在第一次執行之前先比對雜湊。設定檔的雜湊只涵蓋入口這一個執行檔（啟動器）；core 與 device 命令的套件檔由正式版建置時記下的雜湊比對，安裝出來的執行檔不在每次執行時重新驗證（已知，由 #104 追蹤）。Windows 上請用主控台版 `nrf-factory-windows-amd64-console.exe` 執行 `-set-nrfutil`、`-unset-nrfutil` 與 `-check` 這些命令，GUI 版看不到輸出。
2. 內附的 nrfutil：執行檔旁或上一層的 `3rd`。以 `make dist` 或 `make package` 建置的正式版會先比對建置時記下的 SHA-256，不符就擋下、不改用其他來源；自行以 `make build` 或 `go build` 建置的開發版不比對，內附的套件檔也不比對。

不論採用的是哪一個來源，正式模式的 nRF Util 安裝目錄一律是程式的專屬安裝目錄（狀態目錄下的 `nrfutil-home` 裡、以固定版本命名的版本目錄）：設定的 nrfutil 釘選的是啟動器，core 與 device 命令仍由程式從 `3rd` 裡的套件檔裝進專屬安裝目錄。外部設的 `NRFUTIL_HOME` 會被覆寫，主控台、記錄檔與燒錄軌跡顯示「已忽略 NRFUTIL_HOME（需 -dev）」。共用安裝目錄在正式模式不讀、不寫、不刪：2026-12-05 在 Windows 11 虛擬機實測既有工站升級（共用安裝目錄裡是 core 8.2.0 加 device 2.19.4），新版裝進專屬安裝目錄並燒錄成功，共用安裝目錄前後逐檔相同，之後舊版 v1.3.0 照舊可用；Windows 上只測了共用安裝目錄與內附同版的情形；共用安裝目錄是 core 9.0.0 的情形 2026-12-05 在 macOS 以替代的家目錄做過等效情境，程式照樣裝內附的版本，那份共用安裝目錄前後不變，產品負責人同日接受以此涵蓋其他版本（docs/TESTING.md）。安裝流程、升級與清理舊版本目錄見 [docs/INSTALL-AND-RUN.md](docs/INSTALL-AND-RUN.md) 的 A.2 節。

PATH 上的 nrfutil 在正式模式不採用。沒有設定、也沒有內附時，畫面與主控台顯示「找不到 nrfutil，請聯絡工程人員」，燒錄與偵測都會被拒絕；這時 PATH 上若有 nrfutil，主控台與畫面的燒錄軌跡另顯示一行「PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev」。

取不到使用者設定目錄時（例如帳號的家目錄沒有設定），主控台與畫面的燒錄軌跡顯示「無法取得設定目錄，本次執行不採用釘選的 nrfutil：」加上原因，這次執行當作沒有設定，改找內附的 nrfutil。

設定過的 nrfutil 有三種異常：

- 檔案還在但內容變了（雜湊不符）：不改用其他來源，工具狀態為未就緒，畫面與主控台顯示「nrfutil 已被更換（雜湊不符），請工程師重新設定」，燒錄與偵測都會被拒絕。不會退回內附的那一份；要由工程師重新執行 `-set-nrfutil`，或執行 `-unset-nrfutil` 清除設定。
- 設定檔壞掉（不是合法的 JSON、欄位不對、路徑不是絕對路徑或雜湊格式不對）：處理同上，訊息是「nrfutil 設定檔無法讀取，請工程師重新設定」。
- 檔案不存在（被移走）：改用內附的 nrfutil，主控台與畫面的燒錄軌跡顯示「設定的 nrfutil 不存在，已改用內附的 nrfutil」；沒有內附時視為找不到，並另顯示「設定的 nrfutil 不存在」。

開發者模式（`-dev`）啟動時依 NRFUTIL_PATH、設定檔、內附、PATH 的順序決定；執行期間上傳成功則改用上傳的那一份，只在本次執行有效，不寫進設定檔。設了 `NRFUTIL_PATH` 時直接採用它、不讀設定檔，所以設定檔壞掉或設定的 nrfutil 雜湊不符都不會擋下它。沒有設 `NRFUTIL_PATH` 時，設定的 nrfutil 雜湊不符或設定檔壞掉，開發者模式同樣未就緒，直到畫面上傳成功為止。設定的檔案不存在、也沒有內附時，改用 PATH 上的 nrfutil，主控台與畫面的燒錄軌跡顯示「設定的 nrfutil 不存在，已改用 PATH 上的 nrfutil」。開發者模式不使用專屬安裝目錄、不安裝也不比對版本：nrfutil 照舊使用共用安裝目錄，外部設了 `NRFUTIL_HOME` 時用它指定的目錄。

畫面上「nRF Util」一欄顯示採用的是哪一種來源，例如「使用設定的 nrfutil」或「使用內附的 nrfutil」。架站步驟、設定檔位置與更新 nrfutil 後的處置見 [docs/INSTALL-AND-RUN.md](docs/INSTALL-AND-RUN.md)。

### nRF Util 元件與版本

nrfutil 是分層的：`3rd/` 下的啟動器負責安裝與呼叫 nRF Util core，core 負責安裝各個命令，實際燒錄由 device 命令做，J-Link 又是另一包 SEGGER 軟體。下表三者版本各自獨立；啟動器本身的版本記在 `3rd/MANIFEST.json`，與 core 版本不同。`-check` 與畫面上顯示的是 nRF Util 安裝目錄裡 core 的版本。

正式模式下 core 與 device 命令的版本由程式固定，從內附的套件檔安裝，工站不需要也不能另外升級或換版；換固定版本是改版程式的工作，步驟記在 docs/TESTING.md。

| 元件 | 固定版本 | 在工站上怎麼查 | 角色 |
|------|----------|----------------|------|
| nRF Util core | 8.2.0 | `-check` 的 nrfutil 一項 | 由啟動器安裝與呼叫；負責安裝各個命令，不碰 probe |
| nrfutil device | 2.19.4 | `-check` 的 nrfutil device 一項 | 載入 J-Link DLL、真正燒錄 |
| J-Link（tested） | V9.24a | `-check` 的「J-Link 建議版本」一行（沒有這一行時以本表為準） | device 命令**被測試對應**的 SEGGER 版 |

**J-Link 該裝哪版：以 nrfutil 官方輸出報的 tested 版為準，不是某台機器剛好裝的版本。** 這個版本綁在 device 命令上，升 device 後可能改變。工程人員在開發機上要以腳本取得時，可以直接查詢 nrfutil（這樣執行的 nrfutil 使用共用安裝目錄或自己設的 `NRFUTIL_HOME`，不是程式的專屬安裝目錄）：

```bash
# 人類可讀：印 Detected（本機現裝）與 tested（對應）兩個版本
nrfutil device --version

# 只取「對應的 J-Link 版本」（機器無關、可腳本化）
nrfutil device --version --json \
  | jq -r '.. | objects | select(.name=="JlinkARM") | .expectedVersion.version'
# → JLink_V9.24a   （對應 device 2.19.1 與 2.19.4）
```

nrfutil 會註明 tested 版**非強制**：裝較新的 J-Link 通常照跑；只有遇到 J-Link 相關異常，才建議切回 tested 版（現為 V9.24a）。

**開發者模式的版本管理指令**

下列指令只用在開發者模式（`-dev`）或開發機上自己管理的 nRF Util 安裝目錄；它們作用在共用安裝目錄（或自己設的 `NRFUTIL_HOME`），不會改動程式的專屬安裝目錄，正式模式也不需要它們。不要對內附的 `3rd` nrfutil 執行會更新或替換它的指令（`self-upgrade`、`upgrade`、`install`）：它的內容一變，正式版下次啟動就會擋下；`list`、`search` 這類唯讀指令不受影響。換掉設定的那個 nrfutil 執行檔之後，請重新執行一次 `-set-nrfutil`。

| 指令 | 作用 |
|------|------|
| `nrfutil list` | 列出已安裝的命令與版本 |
| `nrfutil search` | 列出可安裝的命令 |
| `nrfutil install device=2.19.4` | 安裝與程式固定版本相同的 device 2.19.4（`name[=version]`）；不帶版本會裝到當下最新、未實測的版本 |
| `nrfutil upgrade` / `nrfutil upgrade device` | 升級全部／指定命令到最新 |
| `nrfutil self-upgrade` | 升級 core；`--to-version 8.2.0` 可指定或降回特定 core 版 |

### 取得執行檔

`dist/` 不進版控（已 gitignore）。權威建置方式是 `Makefile`（在已安裝 Go 的機器上）：

```bash
make check-3rd  # 比對 3rd/MANIFEST.json 列出的每個檔案的 SHA-256 與大小，並確認 3rd/ 沒有清單以外的檔案
make dist       # 先跑 make check-3rd，再交叉編譯 windows/amd64（GUI 版與主控台版）、darwin/arm64 到 dist/
make package    # 先跑 make dist（含 make check-3rd），另外把各平台打包成 zip 並寫出 dist/SHA256SUMS
```

| 檔名 | 平台 |
|------|------|
| `nrf-factory-windows-amd64.exe` | Windows 10/11 x64（主目標）GUI 版：沒有主控台視窗，產線雙擊這個 |
| `nrf-factory-windows-amd64-console.exe` | Windows 10/11 x64 主控台版：除錯與 `-check`、`-version` 等命令列用途 |
| `nrf-factory-darwin-arm64` | macOS Apple Silicon |

`make package` 會為每個平台產出 `dist/nrf-factory-<version>-<os>-<arch>.zip`（內含 `dist/` 執行檔、`3rd/` 的啟動器（nrfutil 執行檔）、該平台的 core 與 device 套件檔與 `3rd/MANIFEST.json`、`3rd/NOTICE`、`CHANGELOG.md`、`docs/INSTALL-AND-RUN.md`、`docs/PROJECT-PROFILES.md`、`examples/project.example.json`、`examples/project.identity.example.json`；Windows zip 內有 GUI 版與主控台版兩個執行檔），以及對應的 `dist/SHA256SUMS`。`make check-subsystem` 檢查 `dist/` 裡現有兩個 Windows 執行檔的 PE subsystem（GUI 版為 Windows GUI、主控台版為 Windows CUI），本身不建置，要在 `make dist` 或 `make package` 之後執行；CI 的 build-test 與 Release workflow 都會跑這一步。

建置會用 `-ldflags -X` 把版本注入執行檔（`main.version` / `main.commit` / `main.date`），版本字串取自 `git describe --tags --always --dirty`；執行 `<binary> -version` 會印出目前版本。Windows GUI 版另外以 `-H windowsgui` 連結，主控台版與 macOS 版不帶這一項。程式在 Windows 上啟動時讀自己執行檔 PE 檔頭的 subsystem 判斷是不是 GUI 版，與 `make check-subsystem` 檢查的是同一個欄位，不另外以連結參數標記。

若不透過 Makefile、手動 `go build` 且未帶上述 `-ldflags`，版本會 fallback 顯示為 `dev`，產出的是主控台版：

```bash
# 手動單平台建置範例（fallback，非權威方式；正式建置請用 make dist / make package）
GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
  -o dist/nrf-factory-windows-amd64-console.exe ./cmd/nrf-factory
```

推送 `v*` git tag 會觸發 GitHub Actions 的 Release workflow：自動建置、`make package`，並以 `gh release create` 附上各平台 zip 與 `SHA256SUMS`（release notes 由 `--generate-notes` 自動生成；逐版變更以 CHANGELOG 為準）。版本規則與逐版變更見 [CHANGELOG.md](CHANGELOG.md)。

若 workflow 失敗需手動補發：在本機對該 tag 執行 `make package VERSION=<tag>`，確認 `dist/` 產物與 `SHA256SUMS` 後，用 `gh release create <tag> dist/*.zip dist/SHA256SUMS --title "nRF Factory <tag>" --generate-notes` 補上；若 Release 已存在改用 `gh release upload <tag> dist/*.zip dist/SHA256SUMS`。

### 啟動

執行檔為單一自足程式：啟動後綁定本機 loopback，並自動以獨立 profile 的 Chrome / Edge app 視窗開啟畫面。**關閉該 app 視窗，或在主控台按 Ctrl+C，都會停止服務**（獨立 profile，關窗即結束該 browser process，程式接著自動 graceful shutdown；由 Edge 開的 app 視窗在同一個 profile 被另開一個 Edge 視窗時，要把那個視窗也關掉程式才會結束，見 #132）。

Windows 有兩個執行檔：

- GUI 版 `nrf-factory-windows-amd64.exe`：產線雙擊這個。沒有主控台視窗，雙擊後只看到 app 視窗；關閉 app 視窗即正常停止，燒錄中關視窗會等燒完才結束。不提供強制停止，緊急時用工作管理員結束，下次啟動依提示重燒那一片。啟動失敗（命令列參數錯誤、參數的用法衝突、`-set-nrfutil` 或 `-unset-nrfutil` 失敗、監聽位址不合法、埠被佔用、已經在執行、找不到 Chrome 或 Edge、無法開啟 app 視窗、舊的 app 視窗還開著）時跳出對話框說明原因；監聽位址不合法、參數錯誤與用法衝突的結束碼是 2，其他啟動失敗是 1。`-check` 失敗不跳對話框；標準錯誤輸出（stderr）導向到檔案或管線時、以及在 session 0 裡執行時，都不跳對話框；只導向標準輸出不影響。其他訊息與燒錄結果看記錄檔。GUI 版找不到 Chrome 或 Edge 時不退回一般分頁，直接以對話框報錯結束，因為沒有 app 視窗就沒有方式停止它。已知限制：GUI 版因伺服器錯誤而結束時，或兩次快速啟動讓舊的 app 視窗接手新網址時，未確認燒錄的提示只留在記錄檔。
- 主控台版 `nrf-factory-windows-amd64-console.exe`：除錯與命令列用途（`-check`、`-version`、`-set-nrfutil`、`-unset-nrfutil`）請用這個。行為與先前的 Windows 執行檔相同：有主控台視窗，可按 Ctrl+C。GUI 版也接受這些參數並照樣寫到 stdout（用 `>` 導向到檔案時拿得到）與記錄檔，但在命令提示字元裡看不到輸出；GUI 版的結束碼在互動式命令列裡通常拿不到，因為命令列不會等 GUI 程式結束，需要結束碼或輸出時請用主控台版。GUI 版加 `-h` 時不跳對話框，也看不到用法說明。

下面提到主控台、Ctrl+C、關閉主控台視窗的內容，在 Windows 上只適用主控台版。

雙擊啟動：

| 平台 | 動作 |
|------|------|
| Windows | 進 `dist/` 資料夾，檔案總管雙擊 `nrf-factory-windows-amd64.exe`（GUI 版） |
| macOS | Finder 雙擊 `dist/nrf-factory-darwin-arm64`（Unix 執行檔，Finder 會用終端機執行；首次被 Gatekeeper 擋時見下方） |

> release zip 解壓後的結構與 `make dist` 完全一致：執行檔在 `dist/`，文件在根層。因此本節所有 `dist/…` 路徑在「解壓的 release zip」與「從原始碼建置」兩種情境都適用。

或在終端直接跑：

```bash
./dist/nrf-factory-darwin-arm64          # macOS Apple Silicon
```

啟動行為：

1. 綁定 `127.0.0.1` 隨機 port（不對外網開放），主控台印出 `nRF Factory: http://127.0.0.1:<port>/#token=<連線金鑰>`。`#token=` 之後是這次啟動才有效的連線金鑰；請用程式開啟的視窗，或複製主控台印出的完整網址（含 # 之後）。程式重啟後金鑰就換新，舊網址（包含書籤）會失效。
2. 找到 Chrome / Edge / Chromium / Brave 其一時，開獨立 app 視窗（專用 profile）；找不到時把網址交給系統的預設瀏覽器（Windows GUI 版不退回，以對話框報錯結束）；沒有看到分頁時，先回應系統跳出的視窗，或用主控台印出的完整網址（含 # 之後）自行開啟。退回的預設瀏覽器是 Edge 時，分頁開在使用者自己的 Edge 個人設定檔（profile），Edge 會還原上次的分頁，操作員可能看到自己的其他分頁（docs/TESTING.md）。
3. 關閉 app 視窗 → 服務自動停止；Ctrl+C 亦停止服務並關閉該 app 視窗。
4. 燒錄進行中關窗或按一次 Ctrl+C：等燒完才停止，結束碼 0，期間不再接受新的作業。等待期間關閉主控台視窗或收到系統的結束要求不算強制停止，程式不會中止 nrfutil（Windows 上關閉主控台視窗的後果見第 5 點）；只有再按一次 Ctrl+C（或 Ctrl+Break，Windows 上兩者相同）才會強制停止。再按一次 Ctrl+C 為強制停止：中止 nrfutil 及其子行程、刪除暫存韌體，結束碼 1；目標可能只寫入一部分，需重新燒錄，寫入已開始的那一筆下次啟動也會提示重燒（見第 5 點最後一段）。強制停止後 J-Link 會短暫從列舉中消失（實測 macOS 約 1 秒、Windows 約 4 秒，發生在停止後約 5 秒），不需拔插。燒錄開始時若列舉不到 J-Link，程式會自動重試列舉、最多等約 6 秒再繼續，所以真的沒接 J-Link 時要多等這幾秒才回報「找不到 J-Link」。強制停止後的頭幾秒 J-Link 列舉得到但連不上，這時燒錄會自動重試，畫面顯示「J-Link 尚未就緒，等待後重試…」；約 15 秒後仍連不上就回報錯誤（期間 J-Link 若又重新列舉，會再多等幾秒）。其他種類的燒錄失敗不會自動重試，排除原因後重燒。強制停止之後，`erase` 為 `ranges` 的專案可以直接重燒（2026-12-01 與 2026-12-02 在 macOS 累計實測 30 次都成功）；`erase` 為 `all` 的專案用 recover 等級的抹除，在同一個燒錄步驟內抹除與燒錄、不先重置；寫入被中止之後不先重置時，獨立的整片抹除指令有一定機率失敗，這種抹除在同樣的條件下沒有失敗（2026-12-01 在 macOS 經程式強制停止後重燒 30 次全部成功），見下方「燒錄時程式實際做的事」。萬一仍失敗，依訊息結尾的說明處理，見下方常見問題。另外，燒錄或抹除途中 J-Link 掉線或斷電時，目標可能進入讀取保護：`all` 的專案會直接抹除並燒錄，`ranges` 的專案與沒有專案設定檔時重燒會被拒，處置同樣見下方常見問題。
5. Windows 上燒錄進行中直接關閉主控台視窗：系統約 5 秒後一定會強制結束程式，無法延長，所以程式最多再等約 3 秒就自行結束，不中止 nrfutil。先按過一次 Ctrl+C、正在等待時才關閉主控台視窗，也是同樣的處理。這個約 3 秒的收尾只在 Windows 上收到有系統時限的結束要求時發生；macOS、Ctrl+C 與關 app 視窗照第 4 點等燒完。Windows 上燒錄中登出或關機時，系統可能先結束 nrfutil，程式先得到一般的燒錄失敗，不會走到這個收尾；這種失敗的標記會保留、下次啟動提示，見本點最後一段。
   - 這 3 秒內燒完：照常得到結果並寫進記錄檔，下次啟動不會提示（得到的是執行過寫入命令之後的失敗時例外，會提示，見本點最後一段）；程式像按一次 Ctrl+C 一樣正常停止、關閉 app 視窗，結束碼 0（畫面上的結果隨 app 視窗關閉而消失，計數照例隨程式結束歸零）。
   - 收到關閉時這一筆還沒執行過寫入命令（還在列舉 J-Link，或正在等待 J-Link 重新列舉）：這一筆不會開始寫入，以失敗結果「程式即將被系統結束，這一筆沒有開始寫入，目標沒有被改動；請重新啟動程式後再燒錄」收尾，寫進記錄檔，程式像按一次 Ctrl+C 一樣正常停止、關閉 app 視窗，結束碼 0。這個結果在畫面上可能看不到（app 視窗隨即關閉），只留在記錄檔，下次啟動也不提示；這一片沒有被寫入，計數沒有增加。還在列舉 J-Link 時，列舉要在這 3 秒內結束才會這樣收尾；列舉本身拖過 3 秒時，仍以下一條的「結果未確認」收尾。已經嘗試過寫入的那一筆（例如 J-Link 尚未就緒、正在等待後重試）不適用：收到停止之後照舊繼續重試，直到完成或來不及。這是刻意的設計：前一次嘗試可能已經把目標寫到一半，繼續寫完比停在一半好。來不及完成就以「結果未確認」收尾並保留提示；收尾那一刻正在兩次嘗試之間等待重試時（包括這段期間列舉 J-Link 與等待重新列舉），那一句是「程式即將被系統結束，這一筆燒錄的結果未確認：前一次嘗試失敗、正在等待重試，請重新啟動程式後重新燒錄這一片確認」，其餘與下一條相同。2026-12-02 在 Windows 11 虛擬機以主控台版實測：送出後約 0.1 秒內關閉與等待 J-Link 重新列舉時關閉，都沒有開始寫入、目標內容不變、下次啟動沒有提示。正在重試時關閉，2026-12-05 以修正前的版本在 Windows 11 虛擬機觀察過一次：關閉後約 3.4 秒結束、結束碼 1，當時印的是下一條的舊句「nrfutil 可能仍在寫入」（#146）；修正後的版本同日重測 2 次，印的是上面那一句、結束碼 1，細節見 docs/TESTING.md。
   - 寫入已開始而沒燒完：nrfutil 不會被中止，通常會寫完（2026-12-02 在 Windows 11 虛擬機以主控台版實測，程式自行結束後 nrfutil 寫完、以 nrfutil 獨立驗證是新映像）。畫面顯示「程式即將被系統結束，這一筆燒錄的結果未確認：nrfutil 可能仍在寫入，請重新啟動程式後重新燒錄這一片確認」，主控台與記錄檔印出同一句，再加一行「燒錄尚未完成，程式先行結束；下次啟動時會提示重新燒錄確認」，結束碼 1。app 視窗會保留，讓操作員看到這則訊息；畫面隨後顯示本機服務已停止。重新啟動前請先關閉留下的 app 視窗，否則程式會以「nRF Factory 已經在執行」拒絕啟動；重新啟動後依下面的提示重燒那一片確認。暫存韌體檔（nrfutil 可能還在讀）與畫面上傳的 nrfutil 所在的暫存目錄會留下；暫存韌體檔等之後某次正常啟動、檔案已超過燒錄逾時上限再加 1 分鐘時才清除。上傳的 nrfutil 所在的暫存目錄不會自動清除，需要時手動刪除系統暫存資料夾下以 nrf-factory-tool- 開頭的資料夾；這只影響開發者模式。
   - 燒錄中請改關 app 視窗或按一次 Ctrl+C。上述處理在 2026-12-02 以 Windows 11 虛擬機的主控台版實測過寫入已開始與剩餘時間短於 3 秒兩種情況，以及還沒執行過寫入命令時關閉的兩種情況，結果見 docs/INSTALL-AND-RUN.md 的「Windows 上各種停止方式」；正在重試時關閉在 2026-12-05 以修正前與修正後的版本實測（見上）；Windows 10 未驗證。

   程式在燒錄中被結束時（關閉主控台視窗、工作管理員結束、taskkill /F、當機），下次啟動會在主控台、記錄檔與畫面 log 提示「上次有一筆燒錄沒有得到結果」，並列出專案、側別、韌體檔名與開始時間：目標可能已經寫完也可能沒有，請重燒那一片確認。這一筆的計數不會補記。提示不擋任何操作，只在那次啟動期間顯示，重開程式後不再出現。這裡的「當機」指程式本身當掉或被結束；斷電或作業系統當機時，標記可能來不及寫到磁碟，不保證有提示。提示出現時先前的 nrfutil 可能還在寫入，立刻重燒可能遇到 J-Link 被佔用，請稍等再燒。收到關閉時還沒執行過寫入命令的那一筆以「沒有開始寫入」收尾，不留提示；已經嘗試過寫入、正在重試的那一筆來不及完成時照舊留下提示（兩者都已實測）。2026-12-02 實測過的結束方式（Windows 11 虛擬機，主控台版；GUI 版在 2026-12-03 以 v1.3.0 實機驗證，燒錄中關 app 視窗等燒完、結束碼 0、不留提示，燒錄中 taskkill /F 或工作管理員的結束工作之後重啟都有提示，見 docs/INSTALL-AND-RUN.md「Windows 上各種停止方式」的 GUI 版一段）：寫入中關閉主控台視窗、taskkill /F、Stop-Process、taskkill /F /T 與工作管理員「處理程序」頁的結束工作，之後啟動都有提示；正常燒完與燒錄中啟動的第二個程式不提示；macOS 實機燒錄中 kill -9 之後也有提示。細節見 docs/INSTALL-AND-RUN.md 的 B.2 節「啟動行為」第 5 點；Windows 10 未驗證。燒錄已經執行過寫入命令而沒有成功時，標記在失敗後保留 10 秒（失敗保留期，#131），這段時間內程式以任何方式停止，下次啟動都會提示；因為那一筆已經得到失敗的結果，提示改為「上次有一筆燒錄執行過寫入命令但沒有成功，程式隨後停止」，括號內同樣列出專案、側別、韌體檔名與開始時間，接著是「目標的內容不確定，請重新燒錄那一片確認」。程式開始停止之後才送到的失敗（包括再按一次 Ctrl+C 強制停止所中止的寫入）仍是「上次有一筆燒錄沒有得到結果」。出現提示時照提示重燒那一片；燒錄中請不要登出或關機，發生了的話，不論有沒有提示，回來後都把當時夾具上的那一片重燒確認。條件、例外與實測見 docs/INSTALL-AND-RUN.md 的 B.2 節「啟動行為」第 5 點。

| 旗標 / 變數 | 說明 |
|-------------|------|
| `-addr` | loopback 監聽位址，預設 `127.0.0.1:0`（隨機 port）；工廠可固定如 `127.0.0.1:17832`；只接受 IP 字面寫法的 loopback 位址或 `localhost`，其他位址會拒絕啟動；不可用埠 80；以 `localhost` 指定時，實際的位址與印出的網址是 `127.0.0.1`（或 `::1`），請用程式印出的網址開啟，手動輸入 `localhost` 的網址會被拒絕 |
| `-no-browser` | 只起服務、不開瀏覽器；複製主控台印的完整網址（含 # 之後的連線金鑰）自行開啟，Ctrl+C 停止。Windows GUI 版也照做，但沒有視窗可以停止程式，只能結束行程，記錄檔會寫一行警告；這是給無畫面測試用的，產線不要加 |
| `-version` | 印出版本（`nRF Factory <version> (<commit>, built <date>)`）後結束程式，不開瀏覽器。Windows 請用主控台版 |
| `-check` | 檢查 nrfutil、device 命令、J-Link 軟體與連接的 J-Link，逐項印出結果後結束；全部通過結束碼 0，否則 1。nrfutil 的來源規則與啟動時相同，並多印一行採用的來源。正式模式下會先執行與啟動時相同的 nRF Util 檢查，需要時安裝（全新工站第一次執行就會安裝，最多等上限 3 分鐘）：過程的訊息以 `[INFO] ` 開頭，接著印 `[INFO] nRF Util 安裝目錄：` 加路徑（找不到狀態目錄時沒有這一行），這次有安裝時再印本次已安裝的一行；被擋下時 nrfutil 一項為 `[FAIL]`、結束碼 1；按 Ctrl+C 立刻中止、結束碼 1，安裝已開始時印「nRF Util 安裝已中止，下次啟動會重新安裝」，還在檢查或等待時印「nRF Util 檢查已中止」。恰好一顆 J-Link 時經 SWD 實際連一次，結果與處置見安裝文件的 A.4 節。不啟動服務、不開瀏覽器。輸出的格式見 [docs/INSTALL-AND-RUN.md](docs/INSTALL-AND-RUN.md) 的 A.4 節。Windows 請用主控台版 |
| `-set-nrfutil <路徑>` | 設定正式模式要用的 nrfutil：解析符號連結取得實際路徑，確認是一般檔案與本平台的執行檔，以它執行與啟動時相同的 nRF Util 檢查、需要時安裝進專屬安裝目錄（套件檔仍從 `3rd` 找；過程的訊息直接印出，不加前綴），再執行一次取得版本，把路徑與 SHA-256 寫進本帳號的設定檔，印出路徑、雜湊與版本後結束（結束碼 0；這次有安裝時前面另印本次已安裝的一行）。任何一步失敗（包含安裝被擋下）都印出「未設定 nrfutil：」加原因、不寫設定檔、結束碼 1；按 Ctrl+C 立刻中止、結束碼 1、不寫設定檔，印「未設定 nrfutil：nRF Util 安裝已中止，下次啟動會重新安裝」（安裝已開始時）或「未設定 nrfutil：nRF Util 檢查已中止」（還在檢查或等待時）。路徑要寫絕對路徑，相對路徑的符號連結也不接受；Windows 上路徑必須是 .exe 檔。釘選的 nrfutil 請放在操作員帳號無法寫入的位置，因為釘選只在啟動時驗證一次。設定檔由程式維護，不要手動編輯。不啟動服務、不開瀏覽器；與 `-check`、`-version`、`-unset-nrfutil` 併用時視為用法錯誤（結束碼 2）。Windows 請用主控台版 |
| `-unset-nrfutil` | 清除設定的 nrfutil 後結束（結束碼 0）；本來就沒有設定時也以 0 結束並說明。併用規則同 `-set-nrfutil`。Windows 請用主控台版 |
| `-projects` | 專案根目錄；未指定時依序找執行檔旁與上一層的 `sample` 資料夾，見下方「多專案」 |
| `-dev` | 開發者模式，非生產設定，只給工程人員除錯用：啟動時主控台印「開發者模式：非生產設定」，畫面最上方常駐同一句的紅色橫幅；開放 `NRFUTIL_PATH`、畫面上傳 nrfutil 與 PATH 上的 nrfutil。燒錄照常可用。可與 `-check` 併用 |
| `NRFUTIL_PATH` | 只在 `-dev` 有效：指向要使用的 `nrfutil` 完整路徑。啟動時依 NRFUTIL_PATH、設定檔、內附、PATH 的順序決定；執行期間上傳成功則改用上傳的那一份，只在本次執行有效。設了這個變數時不讀設定檔，設定檔壞掉或雜湊不符都不會擋下它。沒有 `-dev` 而設了這個變數時，程式忽略它、照設定的 nrfutil、內附的 `3rd` 的順序找，主控台（含 `-check` 的輸出）與畫面的燒錄軌跡都會顯示「已忽略 NRFUTIL_PATH（需 -dev）」 |
| `NRFUTIL_HOME` | nrfutil 自己的環境變數，指定 nRF Util 安裝目錄。正式模式下程式改用專屬安裝目錄，外部設的值被覆寫，主控台、記錄檔與燒錄軌跡顯示「已忽略 NRFUTIL_HOME（需 -dev）」；開發者模式照外部的值使用 |
| `NRF_FACTORY_CONFIG_DIR` | 覆寫設定檔所在的目錄（預設為本帳號使用者設定目錄下的 `nrf-factory`），必須是絕對路徑；不是絕對路徑時比照取不到設定目錄處理：啟動與 `-check` 提示後當作沒有設定，`-set-nrfutil`、`-unset-nrfutil` 報錯結束。供測試隔離用，工站不需要設 |
| `NRF_FACTORY_PROFILE` | 覆寫 app 視窗使用的 Chrome profile 目錄（預設在系統暫存區） |

固定 port 範例：

```bash
./dist/nrf-factory-darwin-arm64 -addr 127.0.0.1:17832
```

需已安裝 Chrome、Edge、Chromium 或 Brave 其一才會走 app 視窗；否則把網址交給系統的預設瀏覽器開啟（Windows GUI 版不退回，以對話框報錯結束）。

#### 記錄檔

每次執行程式（含 `-version`、`-check`、`-set-nrfutil`、`-unset-nrfutil` 與用法錯誤；無法辨識的選項、選項的值格式不對與 `-h` 除外）都會另寫一個記錄檔，檔名含啟動的日期時間與行程編號。位置：Windows 在使用者的 LocalAppData 資料夾下的 `nrf-factory\logs`；macOS 在使用者資料夾的 Library 裡 Caches 下的 `nrf-factory/logs`。

- 內容：程式輸出的訊息（網址、工具檢查結果、載入的專案與警告、清除暫存檔的數量、錯誤、停止的過程），以及每次燒錄的開始（專案、側別、韌體檔名）與結果（成功、失敗訊息、逾時或中止）。正式模式真的開始安裝 nRF Util 時，另寫「安裝 nRF Util 開始：」（固定版本與原因）與「安裝 nRF Util 結果：」（完成、失敗與原因、逾時或已中止）兩行，同樣出現在主控台與畫面的燒錄軌跡；只檢查、沒有安裝時不寫。安裝失敗的細節在「安裝 nRF Util 結果：」之前的幾行。每行前面加上時間；主控台上的文字不變。不記錄韌體內容。程式異常終止時由執行環境直接印出的當機訊息不會進記錄檔。
- 保留：每次啟動時刪除超過 30 天的記錄檔（依檔案的修改時間）。另有 500 個的上限，只為了避免資料夾無限長大，超過時從最舊的刪起。資料夾裡其他檔案不動。
- 記錄檔建立不成時，主控台印一行警告，程式照常執行、不影響燒錄。
- 記錄檔含 J-Link 序號、韌體檔名與本機路徑（可能含使用者名稱），提供給公司以外的人之前請先檢查內容。

#### macOS Gatekeeper

本機 `go build` 的產物通常沒有 quarantine，可直接跑。若從下載／AirDrop 複製到別台 Mac，可能被擋。從 Finder 雙擊被擋時，系統跳出「未打開「nrf-factory-darwin-arm64」」的對話框，按鈕是「完成」、「丟到垃圾桶」（預設鈕）與說明鈕：請按「完成」，再到系統設定的「隱私權與安全性」按「仍要打開」放行，之後程式在一個終端機視窗裡執行（2026-12-05 在 macOS 26.3.1 實測；用的是 open 指令，與 Finder 雙擊走同一條 LaunchServices 路徑，不是實際雙擊；見 docs/INSTALL-AND-RUN.md B.2 節「macOS Gatekeeper」）。也可以在終端機先清掉隔離屬性：

```bash
xattr -d com.apple.quarantine nrf-factory-darwin-arm64
```

執行檔未簽章、未 notarize。

#### Windows 下載後解除封鎖

執行檔未簽章。從網路下載的 zip 帶有網路來源標記（Mark-of-the-Web），Windows 可能在啟動時攔下。**解壓之前**先對 zip 解除封鎖：檔案總管對 zip 右鍵 → 內容 → 勾選「解除封鎖」→ 套用，或在 PowerShell 用 `Unblock-File` 指定該 zip：

```powershell
Unblock-File .\nrf-factory-<version>-windows-amd64.zip
```

檔案總管內建的解壓會把 zip 的標記傳給裡面每個檔案（包含內附的 nrfutil.exe），所以要先處理 zip 再解壓；已經先解壓的話，刪掉解壓出來的資料夾，對 zip 解除封鎖後重新解壓。仍出現 SmartScreen 提示時選「其他資訊」→「仍要執行」；這個提示在一般操作員帳號上是否出現、長什麼樣子，尚未用真正下載的檔案驗證，以現場為準。經內部共享資料夾複製的檔案不帶標記，不需此步驟。完整說明見 [docs/INSTALL-AND-RUN.md](docs/INSTALL-AND-RUN.md) 的 B.2 節。

### 多專案（專案設定檔）

同一個程式可以服務多個韌體專案：專案根目錄下每個專案一個資料夾與一份 `project.json`，畫面在專案超過一個時顯示專案切換列，L/R 成功計數依專案分開。專案設定檔也可以為專案加上從 `.hex` 內容判定 L/R 的規則、版本號顯示與整片抹除，以及裝置識別設定（`identity`）：有這項設定的專案只接受共用檔，由程式在燒錄時配號、把裝置識別紀錄併進映像再燒，燒完讀回確認。專案根目錄用 `-projects` 指定，未指定時依序找執行檔旁與上一層的 `sample` 資料夾；都沒有時行為與 1.0 相同。

資料夾結構、欄位、各種判定結果的訊息、警告訊息與驗證步驟見 [docs/PROJECT-PROFILES.md](docs/PROJECT-PROFILES.md)；release zip 內也附了這份文件。

### 畫面操作（正常燒錄）

1. 確認右上狀態點為**綠**，並顯示類似：
   `nrfutil … · nrfutil-device … · SEGGER J-Link V9.60 OK`
   - 啟動後先顯示「正在檢查 nRF Util…」，第一次啟動或換版後顯示「正在安裝 nRF Util…」；這段期間燒錄與偵測按鈕停用，結束後自動轉為綠點或紅點。
   - 紅點：nrfutil 沒有就緒（找不到、被擋下、nRF Util 安裝失敗或版本不符）或缺 J-Link；依訊息與下方「常見問題」處理後**重開程式**。
2. 點選 **.hex** 韌體（僅支援 `.hex`；檔案只在本次燒錄暫存，結束後刪除，不寫進程式）。
3. 選 **L** 或 **R**（產品側別與成功計數分類；**不**對應不同 probe）。專案設有側別規則時，選檔後畫面自動判定並選好側別、停用另一側；判定不出來時兩側與開始燒錄都停用。
4. 確認「開始燒錄 L/R」可按後點下。
5. 右側 terminal 串流 nrfutil 輸出：
   - 一般過程：白
   - 成功：綠（例如「L 側燒錄成功」），該側計數 +1
   - 失敗：紅，計數**不**增加
6. **清除計數**：L/R 成功次數歸零（只存在記憶體，重開程式也會歸零）；專案超過一個時只清目前專案。

燒錄中會鎖定檔案選擇、側別、專案切換與清除；不可並行第二筆。nrfutil 燒錄時不輸出進度，燒錄中的按鈕顯示已經過的秒數，等滿 30 秒與到逾時上限的八成時各在 log 提示一次。

有裝置識別設定的專案由程式配號，畫面多出「流水號」與「成對核對」兩個區塊。第一次使用先在「流水號」區塊設定起始流水號，之後只選共用檔燒錄；燒錄按鈕上的「預定流水號」只是預定值，燒錄前程式先讀晶片上的裝置識別紀錄，已有這一側的號就沿用，實際用的號以燒錄軌跡為準。燒完讀回相符並寫進配號紀錄才算成功；沒有得到結果的那一號保留成尚未確認的那一筆，放回同一片重燒，或在板子報廢時放棄這一筆。要換號時用「開始重工」，L 與 R 是否成對用「核對」與「下載 CSV」檢查。各步驟、確認內容的意思、被擋下的情況與訊息見 [docs/INSTALL-AND-RUN.md](docs/INSTALL-AND-RUN.md) B.3 節的「有裝置識別設定的專案」各段與 B.4 節。

### 燒錄時程式實際做的事

1. 專案設有側別或版本規則時，先解析 `.hex`：側別判定不成功或與所選側別不符就拒絕燒錄；版本只寫進燒錄軌跡，不影響燒錄。
2. `nrfutil device list --traits jlink --json` — 必須剛好一顆 J-Link。
3. 只有專案設定檔把 `erase` 設為 `all` 時：燒錄軌跡在 J-Link 那一行之後顯示一次「整片抹除…」（程式自己寫的一行）。不先重置目標，也沒有獨立的整片抹除指令，抹除在下一步的燒錄指令內完成。
4. `nrfutil device program`，只執行這一個步驟，選項固定為：
   - `chip_erase_mode=ERASE_RANGES_TOUCHED_BY_FIRMWARE`（只清韌體觸及範圍）；`erase` 為 `all` 時改為 `chip_erase_mode=ERASE_CTRL_AP`（recover 等級的整片抹除，會清除晶片上所有內容並解除讀取保護）
   - `verify=VERIFY_READ`
   - `reset=RESET_SYSTEM`
5. 逾時上限 5 分鐘（含整片抹除）；上傳上限 64 MiB。

專案有裝置識別設定時，第 4 步前後各多一次讀取：在任何抹除之前以 `nrfutil device read` 讀晶片上的裝置識別紀錄，決定沿用、配號或擋下；第 4 步燒的是把裝置識別紀錄併進共用檔的暫存映像；燒完以同一顆 J-Link 讀回比對，相符並寫進配號紀錄才算成功。讀取、燒錄與讀回共用同一個 5 分鐘的逾時上限。

`erase` 為 `all` 的專案遇到已啟用讀取保護的晶片，會直接抹除並燒錄，不會停下來。燒錄以連不上 J-Link 與讀取保護以外的方式失敗時（包含逾時與強制停止），訊息結尾會加上「目標已開始整片抹除，目前沒有完整的韌體，請重新燒錄；重燒若仍失敗，可能需要由工程人員執行 nrfutil device recover」。各情況的訊息、改成單一步驟的原因與尚未實機確認的項目，見 [docs/PROJECT-PROFILES.md](docs/PROJECT-PROFILES.md) 的「erase 怎麼選」。

**注意**：燒錄會改寫目標 flash 並 reset 晶片。接上真機前請確認 `.hex` 與側別（L/R）正確。

### 建議驗收順序

| 步驟 | 是否改寫目標 | 說明 |
|------|--------------|------|
| 啟動後右上綠燈 | 否 | preflight 通過 |
| 只接一顆 J-Link | 否 | 可用 `-check` 的 J-Link 一項對照 |
| 選 L 側 `.hex` → 燒錄 | **是** | log 綠字成功、L 計數 +1、目標應重開 |
| 選 R 側 `.hex` → 燒錄 | **是** | 同上，R 計數 +1 |
| 拔掉 probe 再燒 | 否（應失敗） | 紅字、計數不變 |
| 清除計數 | 否 | L/R 皆 0 |

樣本韌體放在 `sample/<專案名>/`（例如 `sample/example-project/LEFT.hex`），該目錄已被 git 忽略；勿把專有韌體 commit 進版控。

### 常見問題

| 現象 | 可能原因 | 處理 |
|------|----------|------|
| 狀態紅：找不到 nrfutil；畫面顯示「找不到 nrfutil，請聯絡工程人員」，燒錄與偵測都被拒絕 | 沒有設定的 nrfutil，內附的 `3rd` 也不在執行檔旁或上一層（正式模式不採用 PATH 上的 nrfutil） | 重新解壓同一版 release zip，把 `3rd` 放回；或由工程人員以 `-set-nrfutil` 設定一份可信的 nrfutil；除錯時可改以 `-dev` 啟動，再設 `NRFUTIL_PATH`、在畫面上傳或使用 PATH 上的 nrfutil |
| 主控台或畫面的燒錄軌跡出現「PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev」 | 升級前靠 PATH 上的 nrfutil 運作的工站 | 工程人員對那個 nrfutil 執行一次 `-set-nrfutil`，或改用內附的 `3rd` |
| 狀態紅：「nrfutil 已被更換（雜湊不符），請工程師重新設定」 | 設定的 nrfutil 在設定之後被更新或替換；或正式版內附的 `3rd` nrfutil 與建置時記下的雜湊不符（記錄檔與 `-check` 輸出的「未採用」標明是釘選還是內附） | 設定的那份，工程人員確認檔案可信後重新執行 `-set-nrfutil`；內附的那份，重新解壓同一版 release zip，或以 `-set-nrfutil` 設定一份可信的 nrfutil；在這之前燒錄與偵測都會被拒絕 |
| 狀態紅：「nrfutil 設定檔無法讀取，請工程師重新設定」 | 設定檔被手動改壞或內容不完整 | 工程人員執行 `-unset-nrfutil` 後重新 `-set-nrfutil`；只要改用內附的 `3rd` 時，執行 `-unset-nrfutil` 即可 |
| 燒錄軌跡出現「設定的 nrfutil 不存在，已改用內附的 nrfutil」 | 設定的 nrfutil 被移走或解除安裝 | 可以照常燒錄；工程人員之後重新執行 `-set-nrfutil` 或 `-unset-nrfutil` |
| 主控台或燒錄軌跡出現「已忽略 NRFUTIL_PATH（需 -dev）」 | 沒有 `-dev` 時不採用 `NRFUTIL_PATH` | 改用 `-set-nrfutil` 或內附的 `3rd` 並移除這個變數；除錯時才加 `-dev` |
| 狀態點為灰色，顯示「正在檢查 nRF Util…」或「正在安裝 nRF Util…」，燒錄與偵測按鈕停用 | 正式啟動後程式先開啟頁面，再在背景檢查或安裝 nRF Util；全新工站或換版後第一次啟動會安裝 | 等它結束，畫面會自動轉為綠點或紅點 |
| 狀態紅：「nrfutil 無法執行（可能被 Windows 或防毒軟體擋下，或工站剛開機仍在掃描），請重新啟動程式；仍然如此請聯絡工程人員」 | nrfutil 或安裝出來的執行檔被 Windows 或防毒軟體擋下、工站剛開機仍在掃描而查詢逾時，或安裝目錄裡的檔案損毀 | 重新啟動程式；仍然如此，由工程人員依 docs/INSTALL-AND-RUN.md A.2 節「完成標記在、nrfutil 卻無法執行時」重新安裝 |
| 狀態紅：「nRF Util 安裝失敗，請重新啟動程式；仍然如此請聯絡工程人員」 | 從套件檔安裝失敗或超過上限 3 分鐘；詳細原因在「安裝 nRF Util 結果：」那一行之前的幾行，主控台與記錄檔都有 | 重新啟動程式；仍然如此請工程人員看記錄檔 |
| 狀態紅：「找不到內附的 nRF Util 套件檔，請放上完整的 release 資料夾」 | 需要安裝，而 `3rd` 裡沒有本平台的兩個套件檔 | 重新解壓同一版 release zip，放上完整的資料夾 |
| 狀態紅：「內附的 nRF Util 套件檔已被更換（雜湊不符），請重新解壓同一版的 release zip」 | 正式版內附的套件檔與建置時記下的雜湊不符或無法讀取（已經裝好也會擋下） | 重新解壓同一版的 release zip，蓋回整個資料夾 |
| 狀態紅：「另一個 nRF Factory 正在安裝 nRF Util，請稍候重新啟動程式」、「另一個 nRF Factory 正在燒錄或剛被結束，暫不安裝 nRF Util；請等燒錄結束後重新啟動」或「nRF Util 安裝目錄仍在使用中（可能有上一次沒有結束的 nrfutil），請稍候再重新啟動程式」 | 另一個實例正在安裝或燒錄，或上一次沒有結束的 nrfutil 還佔著舊的版本目錄 | 稍候、等燒錄結束後重開程式；細節見 docs/INSTALL-AND-RUN.md 的 B.4 節 |
| 狀態紅：「nRF Util 版本不符（core …、device …；應為 core 8.2.0、device 2.19.4），請聯絡工程人員」 | 安裝之後查到的版本不是程式固定的版本 | 重新啟動多半無效，請聯絡工程人員 |
| 狀態紅：「無法取得 nRF Util 安裝目錄：」或「這個版本的建置缺少內附套件檔的雜湊，無法安裝 nRF Util，請聯絡工程人員」 | 取不到狀態目錄；或執行檔不是以 `make dist` 建置的完整正式版 | 見 docs/INSTALL-AND-RUN.md 的 B.4 節 |
| 主控台或燒錄軌跡出現「已忽略 NRFUTIL_HOME（需 -dev）」 | 正式模式下設了 `NRFUTIL_HOME`；程式改用專屬安裝目錄 | 不影響燒錄；移除這個變數 |
| 狀態紅：缺少 nrfutil device 命令（只在開發者模式出現） | 開發者模式使用的 nRF Util 安裝目錄沒有 device 命令 | 工程人員在那個安裝目錄安裝，例如 `nrfutil install device=2.19.4` |
| 以腳本直接呼叫上傳 API 時回 403「上傳 nrfutil 只在開發者模式（-dev）開放」 | 沒有 `-dev` 時不接受上傳（畫面上不顯示選取項目） | 以 `-dev` 重新啟動，或改用 `-set-nrfutil` 或內附的 `3rd` |
| 指定 nrfutil 時出現「不是 nrfutil 執行檔」 | 上傳的不是本平台的執行檔，例如腳本、捷徑或另一個平台的 nrfutil | 改選本平台的 nrfutil（Windows 為 nrfutil.exe）；上傳的檔案存放在程式專用的暫存目錄，程式結束時刪除；強制結束時可能留下，可以手動刪除暫存目錄下 nrf-factory-tool 開頭的目錄 |
| 狀態紅：找不到 J-Link | 未裝 J-Link Software | 安裝 SEGGER 套件並確認 PATH |
| 燒錄失敗：找不到 J-Link | USB 未接或驅動異常 | 重插，以 `-check` 檢查 |
| 燒錄失敗：找到多個 J-Link | 同時接了兩顆以上 | 只留一顆再燒 |
| 開始燒錄按鈕灰的 | 尚未選 `.hex`、正在檢查或安裝 nRF Util、正在燒錄或偵測、其他視窗或腳本的作業進行中，或側別判定還沒完成 | 先選檔；等目前的作業、安裝或判定結束 |
| 開始燒錄與 L、R 全部灰的，log 有紅字 | 專案設有側別規則，韌體判定不出側別、規則衝突或不是有效的 Intel HEX | 改選這個專案的正確韌體；見 docs/PROJECT-PROFILES.md 的「side 規則」 |
| 燒錄失敗：目標的開機區受保護，需要整片抹除 | 板子先前燒過會把開機區上鎖的韌體 | 依訊息在專案設定檔把 `erase` 設為 `all` 後重新燒錄 |
| 失敗訊息結尾是「目標已開始整片抹除，目前沒有完整的韌體，請重新燒錄；重燒若仍失敗，可能需要由工程人員執行 nrfutil device recover」 | `erase` 為 `all` 的專案，燒錄步驟以連不上 J-Link 與讀取保護以外的方式失敗（包含逾時與強制停止）；抹除與燒錄在同一個步驟內，程式把它當成抹除已經開始 | 目標上可能已經沒有完整的韌體。確認接線與供電後，用 `erase` 為 `all` 的專案重燒；仍失敗而接線與供電都正常，就請工程人員執行 recover（會清除晶片上所有內容）。見 docs/PROJECT-PROFILES.md 的「整片抹除之後的失敗」 |
| 燒錄失敗：目標已啟用讀取保護，無法抹除或燒錄 | 晶片已啟用讀取保護，而專案的 `erase` 是 `ranges` 或沒有專案設定檔（`all` 的專案會直接抹除並燒錄，不會停下來）。燒錄或抹除途中 J-Link 掉線或斷電可能造成，量產韌體自己啟用保護時也會遇到 | 改用 `erase` 為 `all` 的專案重燒，或請工程人員以 nrfutil 執行 recover；兩種做法都會清除晶片上所有內容。見 docs/PROJECT-PROFILES.md 的「目標已啟用讀取保護」 |
| 非 `.hex` 被拒 | 第一版只收 hex | 換成 `.hex` |
| macOS 打不開 | Gatekeeper quarantine | 見上方「macOS Gatekeeper」：按「完成」後到系統設定的「隱私權與安全性」按「仍要打開」，或以 `xattr` 清掉隔離屬性 |
| Windows 被攔下或雙擊沒有反應 | 下載的 zip 帶網路來源標記（Mark-of-the-Web） | 見上方「Windows 下載後解除封鎖」 |
| 關掉 app 視窗後服務就停了 | 這是預設行為（關窗＝停服務） | 想保留服務改用 `-no-browser`，再自行開網址 |
| 畫面顯示連線金鑰不符 | 開的網址少了 # 之後的連線金鑰，或是程式重啟前的舊網址、書籤 | 改用程式開啟的視窗，或複製主控台這次印出的完整網址（含 # 之後）重新開啟 |
| 畫面顯示拒絕的請求：Host 不符 | 用 localhost 或其他名稱開啟，而不是程式印出的網址 | 改用程式印出的網址 |

### 安全與範圍（第一版）

- 只聽 loopback，不開對外 port。
- 每個請求的 Host 都必須與程式印出的網址相符；會改變狀態的請求（POST）還必須帶相符的來源（Origin），讀取狀態的 GET 不要求。其他網頁送來的跨站請求一律拒絕。
- 每次啟動產生新的連線金鑰，放在印出網址的 # 之後；`/api/` 下的所有請求（包含讀取狀態的 GET）都必須帶上它，金鑰不符一律拒絕。金鑰只在這次啟動期間有效，程式重啟後舊網址與書籤都會失效。
- 自行以腳本或 curl 送請求時，`/api/` 下的請求都要帶 `X-NRF-Factory-Token` 標頭，值為網址 `#token=` 之後的連線金鑰；POST 另外要帶與印出網址相同的 Origin 標頭（不含 # 之後），否則會得到 403。
- 連線金鑰的已知限制：在 macOS 上擋不住同一台電腦的其他帳號，所以它目前不能當成同機其他帳號的存取控制。Windows 上已在虛擬機實測：另一個標準帳號拿不到系統管理員帳號那次啟動的連線金鑰；虛擬機只有一個標準帳號，兩個標準帳號之間沒有測。退回系統預設瀏覽器開啟時，網址會留在該瀏覽器的歷史紀錄；金鑰每次啟動都換新，舊的沒有用處。
- 燒錄預設只清韌體涵蓋的範圍；專案設定檔把 `erase` 設為 `all` 時才整片抹除，用的是 recover 等級的抹除，會解除讀取保護並清除晶片上所有內容。沒有獨立的 recover 動作，也沒有獨立於燒錄之外的抹除操作。
- 不嵌入韌體、J-Link；nrfutil 不編入執行檔，但 release zip 內附 `3rd/` 的啟動器（nrfutil 執行檔）供開箱即用，另附該平台的 core 與 device 套件檔供程式安裝固定版本，清單與雜湊見 `3rd/MANIFEST.json`、授權聲明見 `3rd/NOTICE`；授權條款的查證與內附的決定見 `.docs/decisions/2026-12-01-nrfutil-redistribution.md`。
- 同時只允許一個燒錄工作。
- L/R 是產品側別與計數，不是雙 probe 對應；若治具改雙 probe，需另做 serial 對應。

---

## 開發指令

```bash
go mod tidy
go fmt ./...
go vet ./...
go test ./...
go build ./...
```

`make fmt` / `make vet` / `make test` 包裝上方對應指令；`make build` 建置本機平台執行檔到 `dist/`。交叉編譯與打包見上方「取得執行檔」。

以 `go run ./cmd/nrf-factory` 執行時，執行檔放在暫存目錄，執行檔旁與上一層都找不到 `3rd`，所以正式模式找不到內附的 nrfutil 與套件檔，會顯示「找不到 nrfutil，請聯絡工程人員」；加 `-dev` 時照開發者模式的來源規則（`NRFUTIL_PATH`、設定檔、PATH）與共用安裝目錄運作。要試正式模式的安裝流程，改用 `make build` 建出的執行檔：它在 `dist/`，上一層就是 repo 的 `3rd`。開發建置沒有記下雜湊，內附的啟動器與套件檔都不經比對直接使用。

原始碼入口：`cmd/nrf-factory/`（Go + 內嵌 `web/index.html`）。實作計畫見 `PLAN.md`。
