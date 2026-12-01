# nRF Factory 安裝與執行指南

本文件是**單一自足**的操作手冊：只靠這一份文件，工站操作者即可完成 toolchain 安裝與日常燒錄操作。分兩部分：

- **A. 安裝 toolchain** — nRF Util（core + device）與 SEGGER J-Link。
- **B. 執行** — 解壓 release zip 後如何啟動、操作畫面、常見問題。

nRF Factory 執行檔本身**不內嵌** Nordic / SEGGER 工具（授權限制），工站須依本文件自行安裝。

---

## A. 安裝 toolchain

> nrfutil 已內附於 release（`3rd/nrfutil` / `3rd/nrfutil.exe`），程式啟動會自動採用，通常**不需**手動安裝 nrfutil core。但仍需依 A.2 安裝 `device` 子命令（可用畫面上的「安裝 device 命令」按鈕），並依 A.3 安裝 SEGGER J-Link。正式啟動（沒有 `-dev`）時，nrfutil 只從工程人員以 `-set-nrfutil` 設定的那一份（見 A.5 節）與內附的 `3rd`（執行檔旁或上一層）依序採用，PATH 上的 nrfutil 不採用，操作員也不能在畫面上換工具；環境變數 `NRFUTIL_PATH` 會被忽略，畫面上也沒有指定 nrfutil 的選取項目，找不到 nrfutil 時改顯示「找不到 nrfutil，請聯絡工程人員」。工程人員除錯時若要改用自己的 nrfutil，以開發者模式 `-dev` 啟動（見 B.2 節），再設 `NRFUTIL_PATH`、用畫面上的選取項目指定，或使用 PATH 上的 nrfutil。畫面上傳的檔案必須是本平台的執行檔，程式把它存放在程式專用的暫存目錄，程式結束時刪除；強制結束時可能留下，可以手動刪除暫存目錄下 nrf-factory-tool 開頭的目錄。

### A.1 已驗證版本

下列版本為本專案開發機（macOS arm64）實測可用組合，作為工站安裝對齊基準：

| 元件 | 版本 | 查版指令 |
|------|------|----------|
| nRF Util（core） | **8.2.0** | `nrfutil --version` |
| nRF Util **device** command | **2.19.1** | `nrfutil device --version` |
| SEGGER J-Link Software | tested **V9.24a**（對應 device 2.19.1） | 見下方官方指令 |

Windows 11 測試機（ARM64 虛擬機，x64 執行檔以模擬執行）上實測使用的是 device 命令 2.19.4，core 用 release zip 內附的 nrfutil 8.2.0；device 版本與上表不同。

**J-Link 該裝哪一版，一律以 nrfutil 官方輸出報的 tested 版為準，不是以某台機器現裝版為準。** 這個對應關係綁在 device 命令版本上，device 升版後可能改變。用下列機器無關、可腳本化的方式取得：

```bash
# 人類可讀：同時印出本機現裝與 tested 兩個版本
nrfutil device --version

# 只取「對應的 J-Link 版本」（機器無關，適合寫進安裝腳本）
nrfutil device --version --json \
  | jq -r '.. | objects | select(.name=="JlinkARM") | .expectedVersion.version'
# 目前 device 2.19.1 對應 → V9.24a
```

tested 版**非強制**：裝較新版的 J-Link 通常照跑（本機以 V9.60 實測 list / program 皆正常）；只有出現 J-Link 相關異常時，才建議切回 tested 版。

啟動後右上狀態列成功時會顯示類似字串：

```text
nrfutil 8.2.0 … · nrfutil-device 2.19.1 … · SEGGER J-Link V9.60 OK
```

### A.2 安裝 nRF Util

1. 官方下載頁：[nRF Util](https://www.nordicsemi.com/Products/Development-tools/nRF-Util)，安裝說明：[Installing nRF Util](https://docs.nordicsemi.com/bundle/nrfutil/page/guides/installing.html)。
2. 依作業系統下載官方安裝包（Windows / macOS / Linux）。**產線 Windows 請走 Nordic 官網安裝包**；Homebrew cask 只是 mac 開發機的便利路徑，不要在產線依賴 brew。
3. 安裝 core 之後，**必須**再安裝 device 子命令：

```bash
nrfutil install device
nrfutil list
nrfutil device --version
```

目標輸出約為：

```text
nrfutil 8.2.0 …
nrfutil-device 2.19.1 …
```

若 core 版本低於 8.2.x，先依官方文件升級 nrfutil core，再執行 `nrfutil install device`（或視當下官方文件用 `nrfutil upgrade`）。

版本管理常用指令：

| 指令 | 作用 |
|------|------|
| `nrfutil list` | 列出已安裝子命令與版本 |
| `nrfutil search` | 列出可安裝子命令 |
| `nrfutil install device` | 安裝 device；可指定版本，如 `nrfutil install device=2.19.1` |
| `nrfutil upgrade` / `nrfutil upgrade device` | 升級全部／指定子命令到最新 |
| `nrfutil self-upgrade` | 升級 core；`--to-version 8.2.0` 可指定或降回特定 core 版 |

### A.3 安裝 SEGGER J-Link Software

1. 下載總覽：[SEGGER J-Link downloads](https://www.segger.com/downloads/jlink/)，接受 SEGGER 授權後下載 **Software and Documentation Pack**。
2. 版本以 A.1 節官方指令查出的 tested 版為準（目前 device 2.19.1 對應 V9.24a）；較新版通常可用，異常時再切回 tested 版。

| 平台 | 執行檔（程式自動偵測，不必在 PATH） |
|------|--------------------------------------|
| Windows | `JLink.exe`（`C:\Program Files\SEGGER\JLink` 或 `JLink_V*`） |
| macOS | `JLinkExe`（`/Applications/SEGGER/JLink*`） |

nRF Factory 會**自動偵測標準安裝路徑**（上表位置），同時也查 PATH；因此把 J-Link 裝到預設位置即可，**不必手動加進 PATH**。

mac 開發機可選：`brew install --cask segger-jlink`；**Windows 產線一律用 SEGGER 官網安裝包**，不要用第三方套件管理工具。

### A.4 安裝後驗證（必跑）

在**同一台**將跑 nRF Factory 的機器上，接上（僅接）一顆 J-Link 後執行：

```bash
nrfutil --version
nrfutil device --version
nrfutil device list --traits jlink --json
```

Windows（cmd / PowerShell，實際命令名依安裝結果為準）：

```text
nrfutil --version
nrfutil device --version
nrfutil device list --traits jlink --json
```

通過條件：

1. core / device 版本與 A.1 節一致或可接受（建議先對齊 8.2.0 + device 2.19.1）。
2. J-Link 為 nrfutil tested 版（現為 V9.24a）或經實測可用的較新版。
3. 只接一顆 probe 時，`device list` 能列出該 J-Link（serial 非空、`jlink: true`）。
4. 啟動 nRF Factory 後右上為**綠燈**，並顯示三項版本字串。

nrfutil 與 J-Link **無法**由 nRF Factory 一鍵代裝（授權與重散布限制），必須依本節手動安裝。

#### 用 -check 檢查工站

解壓 release zip（見 B.1 節）之後，可以在終端機以 `-check` 旗標執行 `dist` 下的執行檔，讓 nRF Factory 自己檢查這台工站，不必開畫面。Windows 上請用主控台版 `nrf-factory-windows-amd64-console.exe`；GUI 版在終端機裡看不到輸出。採用哪一個 nrfutil 的規則與正常啟動相同：設定的 nrfutil（A.5 節）、內附的 `3rd`，PATH 上的 nrfutil 只在 `-dev` 採用；以 `-dev -check` 執行時，`NRFUTIL_PATH` 排在最前面。沒有 `-dev` 而設了 `NRFUTIL_PATH` 時，開頭印出 `[INFO] 已忽略 NRFUTIL_PATH（需 -dev）`；加了 `-dev` 時，第一行是 `[INFO] 開發者模式：非生產設定`。找到要用的 nrfutil 時，在檢查項目之前多印一行 `[INFO] nrfutil 來源：`，後接釘選（設定檔）、內附（3rd/）、NRFUTIL_PATH 或 PATH。設定的 nrfutil 不存在而改用內附時，另印一行 `[INFO] 設定的 nrfutil 不存在，已改用內附的 nrfutil`；正式模式沒有可用的來源、但 PATH 上有 nrfutil 時，另印一行 `[INFO] PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev`；設定的 nrfutil 不存在、又沒有內附時，另印一行 `[INFO] 設定的 nrfutil 不存在`。設定的 nrfutil 雜湊不符或設定檔壞掉時，不執行任何 nrfutil，另印一行 `[INFO] nrfutil 來源：釘選（設定檔），未採用：` 後接設定檔記的路徑（設定檔壞掉時沒有冒號與路徑），nrfutil 一項為 `[FAIL]`，細節是 A.5 節列出的對應訊息，結束碼 1；正式模式找不到可採用的 nrfutil 時同樣不執行任何 nrfutil，細節是「找不到 nrfutil，請聯絡工程人員」。取不到使用者設定目錄時，開頭另印一行 `[INFO] 無法取得設定目錄，本次執行不採用釘選的 nrfutil：` 加上原因。

檢查的項目依序是：

- nrfutil：找得到並能執行。通過時印出採用的 nrfutil 路徑與 core 版本。
- nrfutil device：device 命令已安裝。通過時印出 device 命令的版本。
- J-Link 軟體：本機的 SEGGER J-Link 軟體找得到且讀得到安裝版本。通過時印出該版本。
- J-Link：以 `nrfutil device list --traits jlink --json` 列舉，必須剛好一顆。通過時印出這顆 J-Link 的序號。
- J-Link 連線：前面各項都通過、而且恰好列到一顆 J-Link 時，以 `nrfutil device device-info --serial-number` 加上這顆的序號實際連一次，最多等 10 秒。這一步會經 SWD 讀取目標的識別資訊，不重置、不停住目標，也不寫入目標。列到零顆或多顆、或 nrfutil 沒有就緒時不做這一步。發現另一個 nRF Factory 正在燒錄或剛被結束時也不做這一步，見下方「不要在燒錄進行中執行 -check」。

**不要在燒錄進行中執行 -check。** 兩個 nrfutil 同時使用同一顆 J-Link 會讓進行中的燒錄失敗：2026-12-02 在 macOS 實測，一個 nRF Factory 正在燒錄時另外執行 `-check`（或手動對同一顆 J-Link 下同一個 device-info 命令），那筆燒錄都失敗了，目標可能被寫到一半，之後直接重燒即可，不需要 recover。為了降低這個風險，`-check` 在連線之前會先看狀態目錄（記錄檔資料夾旁）的 `inflight` 資料夾：有開始時間還在燒錄逾時上限（5 分鐘）再加 1 分鐘以內的燒錄標記時，不執行連線（多的 1 分鐘涵蓋逾時後停止 nrfutil 的收尾，與殘留暫存韌體檔的清除門檻相同）。正在燒錄的實例留下的標記通常在這個範圍內；程式被硬結束後留下的標記也算，因為那時 nrfutil 可能仍在寫入；已經得到結果的標記不算。這時改印一行 `[INFO] 另一個 nRF Factory 正在燒錄或剛被結束，略過 J-Link 連線檢查；請等燒錄結束後再檢查一次`。這一行不影響結束碼，列舉等其他項目照常檢查；這項檢查只看資料夾內容，不改動、不刪除任何標記，下次啟動的未確認燒錄提示照常出現。這只是保護網，不是保證，下列情況 `-check` 看不到正在進行的燒錄，照常連線：
- `-check` 判斷完到實際連線之間，另一個實例剛好開始燒錄；這個窗口無法由 `-check` 消除，所以仍請等燒錄結束後再執行。
- 燒錄的實例寫不了標記（取不到狀態目錄或寫入失敗，這時程式照常燒錄），或系統時鐘在燒錄中被大幅調整。
- 程式被硬結束後，下一次正常啟動會認領並清掉殘留的標記；這之後即使 nrfutil 還在寫，`-check` 也不會再略過。
- 1.3.0 以前的版本不寫標記，同一台機器上的舊版實例看不到。
- 兩個實例使用不同的狀態目錄（例如另一個帳號）時看不到彼此。

輸出的格式：

- 每一項印一行，開頭是 `[PASS]` 或 `[FAIL]`，接著是項目名稱、全形冒號與細節。
- nrfutil 或 device 命令沒有就緒時，之後的項目不再檢查，都印成 `[FAIL]`，細節是「無法檢查（nrfutil 未就緒）」。
- J-Link 一項失敗時，細節是「找不到 J-Link」、「找到多個 J-Link，請只保留一個：」後接各顆的序號，或以「無法列舉 J-Link:」開頭的錯誤原因。
- device 命令就緒，而且 nrfutil 回報了 device 命令測試過的 J-Link 版本時，多印一行 `[INFO]`，內容是「J-Link 建議版本：」加上該版本（見 A.1 節的 tested 版）。
- J-Link 連線一項緊接在 J-Link 一行之後，只印一行，沒有項目名稱與冒號，依結果是下列六種之一（五種連線結果，加上略過）：
  - `[PASS] J-Link 可連線，目標有回應`。
  - `[FAIL] J-Link 列得到但無法連線：剛強制停止過燒錄的話，請等約 10 秒再檢查一次；仍然如此再重新插拔 J-Link 的 USB，並確認沒有其他程式正在使用它`。nrfutil 回報無法開啟 J-Link（例如 J-Link 被別的程式或虛擬機佔用、強制停止後短暫連不上），或列舉之後找不到這個序號時出現。照訊息處理後再執行一次 `-check`。2026-12-02 在 macOS 實測（2 輪結果相同）：燒錄中以兩次 Ctrl+C 強制停止，程式結束後立刻執行 `-check`，約 4.8 秒後得到這一行；約 7 秒後再執行就恢復通過。這種強制停止由程式自己收尾、標記已經釋放，所以不會走到上面的略過。
  - `[FAIL] J-Link 連線逾時：請確認沒有其他程式或另一個 nRF Factory 正在使用這顆 J-Link，再重新插拔它的 USB 後檢查一次`。10 秒內沒有結果時出現。2026-12-02 在 macOS 實測，另一個實例燒錄中執行 `-check` 時就是約 10.6 秒後得到這一行，那筆燒錄也因此失敗。
  - `[INFO] J-Link 可連線，但目標沒有回應（沒接板子、板子沒上電，或 J-Link 正被其他程式使用時會這樣）`。nrfutil 的訊息符合實測過的目標端措辭（板子沒上電時出現的 Coresight 或 LOW_VOLTAGE）時出現；這一行不影響結束碼，nrfutil 的原始錯誤不印出。2026-12-02 實測，J-Link 正被另一個行程使用時，nrfutil 也可能在約 14 秒後回報含 LOW_VOLTAGE 的錯誤而落在這一行。要燒錄時請確認板子已接上並上電，且沒有其他程式在使用這顆 J-Link。
  - `[INFO] 另一個 nRF Factory 正在燒錄或剛被結束，略過 J-Link 連線檢查；請等燒錄結束後再檢查一次`。見上方「不要在燒錄進行中執行 -check」；這一行不影響結束碼。
  - `[FAIL] J-Link 連線檢查失敗：` 後接 nrfutil 的原始訊息（壓成一行，過長時截斷）。不屬於上面任何一種的失敗都歸這一類，例如 nrfutil 無法啟動、device 命令當掉或沒見過的訊息。請照訊息排除，排除不了就聯絡工程人員。沒接板子或板子沒上電時，若顯示的不是「目標沒有回應」而是這一行，表示遇到程式沒見過的訊息，請把這一行訊息回報工程人員。
- 最後一行是「檢查通過」或「檢查未通過」。

全部通過時結束碼為 0，任一項失敗為 1，可以寫進工站的開機或架設腳本。`[INFO]` 行只是提示，`NRFUTIL_PATH` 被忽略、目標沒有回應或略過連線檢查都不會讓結束碼變成 1。

`-check` 只確認連得上 J-Link、目標有回應，不檢查目標裡的內容：強制停止燒錄後，目標裡是寫到一半的映像時 `-check` 仍會通過，那一片請重新燒錄。

`-check` 檢查完就結束：不啟動服務、不開瀏覽器、不載入專案設定檔，也不檢查 `-addr`。列舉最多等 30 秒。J-Link 連線一步會經 SWD 讀取目標的識別資訊：不重置、不停住目標（2026-12-02 以 nrfutil-device 2.19.1 與 2.19.4 實測）；這個命令的用途只是讀取識別資訊，所以也不寫入目標。沒接板子時顯示「目標沒有回應」屬正常。這一步只在恰好一顆 J-Link 時執行，只在 `-check` 做，正常啟動不做。同時指定 `-version` 時只印版本。

序號為虛構例子的輸出範例（目標有回應，結束碼 0）：nrfutil、nrfutil device、J-Link 軟體各一行 `[PASS]`，一行 `[INFO] J-Link 建議版本`，接著 `[PASS] J-Link：000123456789` 與 `[PASS] J-Link 可連線，目標有回應`，最後「檢查通過」。沒接板子時「J-Link 可連線，目標有回應」那一行換成上面的 `[INFO]` 一行，最後仍是「檢查通過」。

### A.5 設定工站採用的 nrfutil（-set-nrfutil）

正式模式採用的 nrfutil 由工程人員在架站時設定一次，程式記下那個檔的路徑與 SHA-256，之後每次啟動都先比對內容再執行。不設定時改用內附的 `3rd`；原本靠 PATH 上的 nrfutil 運作的工站，升級後必須設定一次或改用內附的版本，否則會顯示找不到 nrfutil。

架站步驟：

1. 依 A.2 節裝好 nRF Util 與 device 命令，確認要給產線用的 nrfutil 在哪裡（Windows 上通常是安裝程式放的 nrfutil.exe）。
2. 以要跑產線的那個操作員帳號開終端機，執行 `dist` 下的執行檔，加上旗標 `-set-nrfutil`，後面接 nrfutil 的完整絕對路徑。這一步要從終端機執行，雙擊看不到輸出。Windows 上請用主控台版 `nrf-factory-windows-amd64-console.exe` 執行 `-set-nrfutil`、`-unset-nrfutil` 與 `-check` 這些命令，GUI 版看不到輸出。
3. 成功時印出三行：「已設定 nrfutil：」加上實際路徑（符號連結會解析成實際的檔案；Windows 的捷徑檔不會）、「SHA-256：」加上雜湊、「版本：」加上 nrfutil 回報的版本，結束碼 0。
4. 失敗時印出「未設定 nrfutil：」加上原因，例如找不到檔案、不是本平台的執行檔、執行 `--version` 失敗，結束碼 1，設定檔不會被改動。
5. 以 A.4 節的 `-check` 確認：`[INFO] nrfutil 來源：釘選（設定檔）`，且 nrfutil 一項通過。

`-set-nrfutil` 會先實際執行一次那個檔的版本查詢（只執行 `--version`，不執行 device 命令），確認是 nrfutil；只有本平台的執行檔能通過，腳本或捷徑檔本身不行。路徑要寫絕對路徑，相對路徑的符號連結也不接受。Windows 上路徑必須是 .exe 檔，否則印出「Windows 上 nrfutil 的路徑必須是 .exe 檔」。釘選的 nrfutil 請放在操作員帳號無法寫入的位置，因為釘選只在啟動時驗證一次。設定檔由程式維護，不要手動編輯。它不啟動服務也不開瀏覽器，和 `-check`、`-version`、`-unset-nrfutil` 同時指定時視為用法錯誤（結束碼 2）。要取消設定，改回內附的 `3rd`，執行 `-unset-nrfutil`；本來就沒有設定時也以結束碼 0 結束並說明。

設定檔的位置與範圍：

- 設定檔是作業系統的使用者設定目錄下 `nrf-factory` 資料夾裡的 `config.json`。Windows 上是該帳號 AppData 下的 Roaming 資料夾，macOS 上是該帳號資源庫裡的 Application Support。
- 設定檔屬於帳號：每個操作員帳號各有一份，工站有多個操作員帳號時，每個帳號都要各執行一次 `-set-nrfutil`。
- macOS 與 Linux 上，程式建立的資料夾只有本人可讀寫，已存在的資料夾權限不改動；設定檔只有本人可讀寫。
- 環境變數 `NRF_FACTORY_CONFIG_DIR` 可以改用另一個目錄（供測試隔離用，工站不需要設），必須是絕對路徑；不是絕對路徑時比照取不到設定目錄處理，`-set-nrfutil` 與 `-unset-nrfutil` 報錯結束。
- 程式沒有任何畫面或網頁 API 能修改設定檔，瀏覽器改不了要執行哪個檔。
- `-set-nrfutil` 與 `-unset-nrfutil` 只改寫設定檔裡 nrfutil 這一項，其他項目原樣保留；設定檔無法讀取時則整個重寫。
- 只有 nrfutil 這一個啟動器執行檔在雜湊範圍內。它另外安裝的 device 等子命令與 SEGGER J-Link 不在比對範圍內，`nrfutil install device` 或升級 device 命令不需要重新設定。

畫面會顯示什麼，以及怎麼處置：

| 狀況 | 畫面與主控台 | 處置 |
|------|--------------|------|
| 設定的檔案內容變了（例如 nrfutil 被更新、被替換） | 狀態紅，「nRF Util」一欄顯示「nrfutil 已被更換（雜湊不符），請工程師重新設定」，不顯示來源；燒錄、偵測與安裝 device 命令都被拒絕；程式不會改用內附或 PATH 上的 nrfutil | 工程人員確認那個檔是可信的 nrfutil 之後重新執行 `-set-nrfutil`，或執行 `-unset-nrfutil` 清除設定改回內附，再重開程式 |
| 設定檔壞掉（不是合法的 JSON、欄位不對、路徑不是絕對路徑、雜湊不是 64 個十六進位字元） | 同上，訊息是「nrfutil 設定檔無法讀取，請工程師重新設定」 | 設定檔無法讀取時，執行 -unset-nrfutil 後重新 -set-nrfutil；只要改用內附的 `3rd` 時，執行 `-unset-nrfutil` 即可 |
| 設定的檔案不存在（被移走或解除安裝） | 改用內附的 nrfutil，主控台與畫面的燒錄軌跡顯示「設定的 nrfutil 不存在，已改用內附的 nrfutil」；沒有內附時另顯示「設定的 nrfutil 不存在」與「找不到 nrfutil，請聯絡工程人員」，燒錄、偵測與安裝 device 命令都被拒絕 | 有內附時可以照常燒錄；工程人員之後重新執行 `-set-nrfutil` 或 `-unset-nrfutil` |
| 取不到使用者設定目錄（例如帳號的家目錄沒有設定） | 主控台與畫面的燒錄軌跡顯示「無法取得設定目錄，本次執行不採用釘選的 nrfutil：」加上原因；這次執行當作沒有設定，改找內附的 nrfutil | 檢查啟動程式的帳號環境，修好後重開程式 |

更新 nrfutil core 之後（例如執行 `nrfutil self-upgrade`、重裝 nRF Util），設定的檔案內容會變，下次啟動會顯示雜湊不符；更新後請立刻重新執行一次 `-set-nrfutil`。

---

## B. 執行

### B.1 release zip 內容與解壓後結構

release zip 解壓後的結構與原始碼倉庫一致：執行檔在 `dist/`，文件在根層（`dist/nrf-factory-<version>-<os>-<arch>.zip` 展開後即得此佈局）。

```text
CHANGELOG.md
docs/INSTALL-AND-RUN.md
docs/PROJECT-PROFILES.md
examples/project.example.json        （專案設定檔的範例）
3rd/
  nrfutil.exe                        （Windows 版才有）
  nrfutil                            （macOS 版才有）
dist/
  nrf-factory-windows-amd64.exe          （Windows 版才有，GUI 版，產線雙擊這個）
  nrf-factory-windows-amd64-console.exe  （Windows 版才有，主控台版，除錯與命令列用途）
  nrf-factory-darwin-arm64               （macOS 版才有）
```

Windows zip 內有兩個執行檔：

- `nrf-factory-windows-amd64.exe` 是 GUI 版，沒有主控台視窗，雙擊後只看到 app 視窗。產線的捷徑與雙擊對象都用這個，檔名與先前的版本相同。
- `nrf-factory-windows-amd64-console.exe` 是主控台版，行為與 1.3.0 之前的 Windows 執行檔相同，有主控台視窗、可按 Ctrl+C。`-check`、`-version`、`-set-nrfutil`、`-unset-nrfutil` 這些命令列用途與除錯請用這個。

macOS 只有一個執行檔，行為與主控台版相同。

### B.2 啟動

執行檔為單一自足程式：啟動後綁定本機 loopback（`127.0.0.1`），並自動以獨立 profile 的 Chrome / Edge app 視窗開啟操作畫面。**關閉該 app 視窗，或在主控台按 Ctrl+C，都會停止服務。**

雙擊啟動：

| 平台 | 動作 |
|------|------|
| Windows | 進 `dist\` 資料夾，檔案總管雙擊 `nrf-factory-windows-amd64.exe`（GUI 版） |
| macOS | Finder 雙擊 `dist/nrf-factory-darwin-arm64`（Unix 執行檔，Finder 會用終端機執行；首次可能被 Gatekeeper 擋，見下方處理方式） |

Windows GUI 版的啟動與停止：

- 雙擊後沒有主控台視窗，只出現 app 視窗。
- 關閉 app 視窗即正常停止。燒錄中關 app 視窗時，畫面會先確認一次；確認後程式在背景等燒完才結束，結果寫進記錄檔。
- 沒有強制停止。緊急時用工作管理員結束程式：nrfutil 會把燒錄寫完，下次啟動依提示重燒那一片（見下方第 5 點）。
- 啟動失敗時跳出對話框說明原因，例如命令列參數錯誤、參數的用法衝突（例如 `-set-nrfutil` 與 `-check` 併用）、`-set-nrfutil` 或 `-unset-nrfutil` 失敗（這三種另附「命令列用途請改用主控台版」）、監聽位址不合法、埠被佔用、程式已經在執行、找不到 Chrome 或 Edge、無法開啟 app 視窗（「無法開啟 nRF Factory 視窗：」加上原因）、舊的 app 視窗還開著（「請先關閉舊的 nRF Factory 視窗後再啟動」）。結束碼：參數錯誤、用法衝突與監聽位址不合法為 2，其他啟動失敗為 1。`-check` 失敗不跳對話框。GUI 版找不到 Chrome 或 Edge 時不退回一般分頁，因為沒有 app 視窗就沒有方式停止程式。
- 標準錯誤輸出（stderr）導向到檔案或管線時（例如以腳本執行並以 `2>` 收下錯誤），以及在 session 0（服務或排程工作）裡執行時，不跳對話框，錯誤照樣寫到 stderr 與記錄檔。只導向標準輸出（`>`）不影響，仍會跳對話框。對話框會顯示在其他視窗的最上層。
- 這次啟動若有「上次有一筆燒錄沒有得到結果」的提示（見下方第 5 點），之後才發生的啟動失敗（找不到 Chrome 或 Edge、無法開啟 app 視窗、舊的 app 視窗還開著）會把提示附在對話框訊息後面，每則一行，最多 5 則，超過時加一行「另有 N 則，詳見記錄檔」。這些提示下次啟動不會再出現，請照提示重燒。
- 已知限制：GUI 版因伺服器錯誤而結束時，或兩次快速啟動讓舊的 app 視窗接手新網址時，未確認燒錄的提示只留在記錄檔，不會出現在對話框。
- 其他訊息（網址、工具檢查、燒錄結果、停止過程）看記錄檔，見下方「記錄檔」。
- 命令列用途（`-check`、`-version`、`-set-nrfutil`、`-unset-nrfutil`）請用主控台版。GUI 版也接受這些參數，輸出照樣寫到 stdout 與記錄檔，但在命令提示字元裡看不到，只有用 `>` 導向到檔案時拿得到。GUI 版的結束碼在互動式命令列裡通常拿不到，因為命令列不會等 GUI 程式結束；需要結束碼或輸出時請用主控台版。GUI 版加 `-h` 時不跳對話框，也看不到用法說明。
- 加上 `-no-browser` 時 GUI 版也只啟動服務，但沒有視窗可以停止程式，只能結束行程；記錄檔會寫一行警告。這是給無畫面測試用的，產線不要加。

本節以下提到主控台、Ctrl+C、關閉主控台視窗的內容，在 Windows 上只適用主控台版。

也可在終端機直接執行（以 macOS 為例）：

```bash
./dist/nrf-factory-darwin-arm64
```

啟動行為：

1. 綁定 `127.0.0.1` 隨機 port（不對外網開放），主控台印出 `nRF Factory: http://127.0.0.1:<port>`。
2. 找到 Chrome / Edge / Chromium / Brave 其一時，開獨立 app 視窗（專用 profile）；找不到時退回開系統預設瀏覽器分頁（Windows GUI 版不退回，以對話框報錯結束）。
3. 關閉 app 視窗即停止服務；Ctrl+C 亦停止服務並關閉該 app 視窗。
4. 燒錄進行中關窗或按一次 Ctrl+C，會等燒完才停止（結束碼 0）。等待期間關閉主控台視窗或收到系統的結束要求不算強制停止，只有再按一次 Ctrl+C（或 Ctrl+Break）才會強制停止。但 Windows 上燒錄中直接關閉主控台視窗時，系統約 5 秒後一定會強制結束程式，無法延長，所以程式最多再等約 3 秒就自行結束，不中止 nrfutil（先按過一次 Ctrl+C、正在等待時才關閉主控台視窗也一樣）。Windows 上登出或關機也以同樣有時限的結束要求送達，走同一個流程（未實機驗證；這時系統可能連 nrfutil 一起結束）；macOS、Ctrl+C 與關 app 視窗的行為不變。這 3 秒內燒完就照常得到結果並寫進記錄檔，下次啟動不會提示，程式像按一次 Ctrl+C 一樣正常停止、關閉 app 視窗，結束碼 0。沒燒完時，已經開始寫入的 nrfutil 不會被中止，通常會寫完；還停在列舉 J-Link 或等待 J-Link 就緒、寫入還沒開始的，之後不會再開始。畫面顯示「程式即將被系統結束，這一筆燒錄的結果未確認：nrfutil 可能仍在寫入，請重新啟動程式後重新燒錄這一片確認」，主控台與記錄檔印出同一句與「燒錄尚未完成，程式先行結束；下次啟動時會提示重新燒錄確認」，結束碼 1；app 視窗保留讓操作員看到訊息（之後畫面還可能顯示燒錄結果不明或本機服務已停止），重新啟動前請先關閉這個留下的 app 視窗，否則程式會以「nRF Factory 已經在執行」拒絕啟動，重新啟動後會出現第 5 點的提示，請重燒那一片確認。這時暫存韌體檔會留下，等之後某次正常啟動、檔案已超過燒錄逾時上限再加 1 分鐘時才清除；開發者模式下上傳的 nrfutil 所在的暫存目錄也會留下，而且不會自動清除，需要時手動刪除系統暫存資料夾下以 nrf-factory-tool- 開頭的資料夾，這只影響開發者模式。燒錄中請改關 app 視窗或按一次 Ctrl+C。這段關閉主控台視窗的處理尚未在 Windows 上實機驗證。再按一次 Ctrl+C 為強制停止：nrfutil 會被中止，結束碼 1，目標可能只寫入一部分，需重新燒錄。強制停止後 J-Link 會短暫從列舉中消失（實測 macOS 約 1 秒、Windows 約 4 秒，發生在停止後約 5 秒）。`erase` 為 `ranges` 的專案在強制停止後可以直接重燒（2026-12-01 與 2026-12-02 在 macOS 累計實測 30 次都成功）。`erase` 為 `all` 的專案用 recover 等級的抹除，在同一個燒錄步驟內抹除與燒錄；寫入被中止之後不先重置時，獨立的整片抹除指令有一定機率失敗，這種抹除在同樣的條件下沒有失敗（2026-12-01 在 macOS 經程式強制停止後重燒 30 次全部成功）。細節與尚未實機確認的項目見 PROJECT-PROFILES.md 的「all 的步驟與抹除模式」。萬一仍失敗，依訊息結尾的說明處理，見 B.4 節「目標已開始整片抹除」一列。另外，燒錄或抹除途中 J-Link 掉線或斷電時，目標可能進入讀取保護：`all` 的專案會直接抹除並燒錄，`ranges` 的專案與沒有專案設定檔時重燒會被拒，見 B.4 節「目標已啟用讀取保護」一列。
5. 程式在燒錄中被結束時（Windows 上關閉主控台視窗、工作管理員結束、taskkill /F、登出或關機、當機），下次啟動會在主控台、記錄檔與畫面 log 提示「上次有一筆燒錄沒有得到結果」，並列出專案、側別、韌體檔名與開始時間：目標可能已經寫完也可能沒有，請重燒那一片確認。這一筆的計數不會補記。提示不擋任何操作，只在那次啟動期間顯示，重開程式後不再出現。這裡的「當機」指程式本身當掉或被結束；斷電或作業系統當機時，標記可能來不及寫到磁碟，不保證有提示。提示出現時先前的 nrfutil 可能還在寫入，立刻重燒可能遇到 J-Link 被佔用，請稍等再燒。Windows 上這些結束方式的實機驗證尚未完成。

啟動旗標與環境變數：

| 旗標 / 變數 | 說明 |
|-------------|------|
| `-addr` | loopback 監聽位址，預設 `127.0.0.1:0`（隨機 port）；工廠可固定，如 `127.0.0.1:17832`；只接受 IP 字面寫法的 loopback 位址或 `localhost`，其他位址會拒絕啟動；不可用埠 80；以 `localhost` 指定時，實際的位址與印出的網址是 `127.0.0.1`（或 `::1`），請用程式印出的網址開啟，手動輸入 `localhost` 的網址會被拒絕 |
| `-no-browser` | 只啟動服務、不開瀏覽器；用主控台印出的網址自行開啟，Ctrl+C 停止。Windows GUI 版加這個參數時沒有視窗可以停止程式，產線不要加 |
| `-version` | 印出版本後結束程式，不開瀏覽器。Windows 請用主控台版 |
| `-check` | 檢查工具與 J-Link 後結束程式，不啟動服務、不開瀏覽器；恰好一顆 J-Link 時經 SWD 實際連一次，讀取目標的識別資訊，不重置、不停住目標（實測），也不寫入目標（只讀取識別資訊）；發現另一個 nRF Factory 正在燒錄或剛被結束時略過連線；結果分六種（五種連線結果加略過），見 A.4 節「用 -check 檢查工站」。不要在燒錄進行中執行。Windows 請用主控台版 |
| `-set-nrfutil <路徑>` | 設定正式模式採用的 nrfutil，寫入本帳號的設定檔後結束；見 A.5 節。Windows 請用主控台版 |
| `-unset-nrfutil` | 清除設定的 nrfutil 後結束，改回內附的 `3rd`；見 A.5 節。Windows 請用主控台版 |
| `-projects` | 專案根目錄（見下方「專案設定檔」） |
| `-dev` | 開發者模式，非生產設定，只給工程人員除錯用，產線不要加。啟動時主控台印「開發者模式：非生產設定」，畫面最上方常駐同一句的紅色橫幅；開放 `NRFUTIL_PATH`、畫面上傳 nrfutil 與 PATH 上的 nrfutil。啟動時依 NRFUTIL_PATH、設定檔、內附、PATH 的順序決定；執行期間上傳成功則改用上傳的那一份，只在本次執行有效，不寫進設定檔。設了 `NRFUTIL_PATH` 時不讀設定檔，設定檔壞掉或設定的 nrfutil 雜湊不符都不會擋下它。設定的檔案不存在、也沒有內附而改用 PATH 上的 nrfutil 時，主控台與燒錄軌跡顯示「設定的 nrfutil 不存在，已改用 PATH 上的 nrfutil」。燒錄照常可用。可與 `-check` 併用 |
| `NRFUTIL_PATH` | 只在 `-dev` 有效：指向要使用的 `nrfutil` 完整路徑。啟動時依 NRFUTIL_PATH、設定檔、內附、PATH 的順序決定；執行期間上傳成功則改用上傳的那一份，只在本次執行有效。設了這個變數時不讀設定檔，設定檔壞掉或雜湊不符都不會擋下它。沒有 `-dev` 而設了這個變數時，程式忽略它、照設定的 nrfutil、內附的 `3rd` 的順序找，主控台與畫面的燒錄軌跡都會顯示「已忽略 NRFUTIL_PATH（需 -dev）」 |
| `NRF_FACTORY_PROFILE` | 覆寫 app 視窗使用的 Chrome profile 目錄（預設在系統暫存區） |

固定 port 範例：

```bash
./dist/nrf-factory-darwin-arm64 -addr 127.0.0.1:17832
```

需已安裝 Chrome、Edge、Chromium 或 Brave 其一才會走 app 視窗；否則自動退回一般瀏覽器分頁（Windows GUI 版不退回，以對話框報錯結束）。

#### Windows 上各種停止方式

下表是燒錄進行中用各種方式停止程式的結果。該列另註日期，或註明未驗證、這一輪沒有重做、沒有另外實測的，不在以下所說的實測之內；其餘各列都是 2026-12-02 的實測：Windows 11（ARM64 虛擬機，x64 執行檔以模擬執行），內附 nrfutil 的 device 命令 2.19.4，沒有專案設定檔，停止後至少等 25 秒才以 nrfutil 驗證目標。這些 2026-12-02 實測的列中，除了「主控台按一次 Ctrl+C」那列在列內另註版本、次數與時間點之外，都以 v1.2.0 的程式內容各做 1 次，都在寫入途中、燒錄開始後約 4.2 到 4.4 秒執行。`erase` 為 `all` 的專案沒有在這張表的條件下量過。表中的實測都是用主控台程式做的。主控台按 Ctrl+C、Ctrl+Break、再按一次 Ctrl+C、關閉主控台視窗這幾列只適用主控台版；GUI 版沒有主控台，停止方式只有關 app 視窗，緊急時用工作管理員結束。GUI 版在工作管理員、taskkill、Stop-Process 下的結果尚未在 Windows 上實測。

| 停止方式 | 程式怎麼結束 | nrfutil 與目標 | 畫面與計數 | 處置 |
|----------|--------------|----------------|------------|------|
| 關 app 視窗（依程式的行為，這一輪沒有重做） | 等燒完才停止，結束碼 0 | 寫完，目標完整 | app 視窗已關，看不到這一筆；結果寫進記錄檔 | 不需處置；要看到結果請等燒完再關 |
| 主控台按一次 Ctrl+C | 等燒完才停止，結束碼 0（實測在燒錄開始後約 2.5 秒按下，11.5 到 12.3 秒後結束，v1.1.0 與 v1.2.0 的候選版各一次；這筆燒錄整筆約 14 到 16 秒，按下後多久結束取決於燒錄還剩多少） | 寫完，目標完整 | 畫面得到這一筆的結果 | 建議的做法，不需處置 |
| 主控台按 Ctrl+Break | 與按一次 Ctrl+C 相同：印出收到 interrupt 與等待完成的訊息，等燒完後結束，結束碼 0（實測在燒錄開始後約 4.3 秒按下，約 9 秒後結束；同樣取決於燒錄還剩多少） | 寫完，目標完整 | 畫面得到成功的結果；沒有留下暫存韌體檔 | 不需處置 |
| 再按一次 Ctrl+C（強制停止） | 中止 nrfutil，結束碼 1 | 目標可能只寫入一部分 | 見「啟動行為」第 4 點 | 重新燒錄，見「啟動行為」第 4 點 |
| 關閉主控台視窗（2026-12-01 以 1.2.0 實測；1.3.0 起改為最多約 3 秒後自行結束，見「啟動行為」第 4 點，新行為的實機驗證尚未完成） | 約 5.2 到 5.6 秒後被系統結束，結束碼是系統的 0xC000013A | nrfutil 自己把燒錄寫完，事後驗證相符 | 收不到這一筆的結果，計數不更新；app 視窗留著並顯示「本機服務已停止 — 請重新啟動程式」，燒錄按鈕停在進行中 | 關掉留下的 app 視窗，重新啟動程式，重燒那一片確認 |
| taskkill /F（只結束程式本身） | 立刻結束（約 0.1 秒），結束碼 1 | nrfutil 與它的子行程不受影響，約 8.6 秒後自己結束；燒錄完成，驗證相符 | 畫面的連線被重置，最後一行停在 J-Link 那一行，收不到結果，計數不更新 | 重新啟動程式，重燒那一片確認 |
| 工作管理員「詳細資料」頁的「結束處理序」 | 視為與 taskkill /F 相同，沒有另外實測 | 同 taskkill /F | 同 taskkill /F | 同 taskkill /F |
| taskkill /F /T（連同整棵行程樹） | 程式與 nrfutil 的整棵行程樹約 0.3 秒內全部結束 | 目標停在寫到一半，兩側驗證都不符；沒有進入讀取保護，連得上 | 收不到結果，計數不更新 | 不要使用。用了就重燒那一片；這次實測直接重燒一次成功，不需要等待或 recover |
| taskkill（不帶 /F，2026-12-01 實測） | 無效，系統回覆只能強制終止，程式繼續執行 | 不受影響 | 不受影響 | 改用上面建議的做法 |
| PowerShell 的 Stop-Process（帶不帶 -Force 相同） | 幾毫秒內結束，結束碼 -1 | nrfutil 繼續約 9 秒把燒錄做完，驗證相符 | 畫面的連線被重置，收不到結果，計數不更新 | 重新啟動程式，重燒那一片確認 |
| 工作管理員「處理程序」頁的「結束工作」 | 未驗證：對主控台程式實際走哪一條路沒有實測 | 未驗證；量到的相近情況是關閉主控台視窗那一列 | 未驗證 | 燒錄進行中不要用 |
| 登出或關機 | 未驗證 | 未驗證 | 未驗證 | 燒錄進行中不要登出或關機 |

共同規則：

- 只要程式本身被結束、nrfutil 沒有被一起結束（關閉主控台視窗、taskkill /F、Stop-Process），燒錄都會完成、目標完整，但畫面拿不到結果、計數不更新，暫存韌體檔留在系統暫存目錄。taskkill /F /T 會連 nrfutil 一起結束，是上表中唯一留下不完整目標的方式。
- 重新啟動時，同一個固定埠可以正常啟動（2026-12-02 實測）。
- 殘留的暫存韌體檔在之後某次正常啟動時清除，條件是檔案的修改時間已超過燒錄逾時上限（5 分鐘）再加 1 分鐘；清除時主控台印出「已清除 N 個先前殘留的暫存韌體檔」（N 為清除的個數）。較新的檔留到之後的啟動。2026-12-02 在 Windows 上實測：7 分鐘前的檔被刪、5 分鐘前的保留。
- 從 1.3.0 起，程式在燒錄中被結束時，下次啟動會提示「上次有一筆燒錄沒有得到結果」，見「啟動行為」第 5 點。這個提示在 Windows 上的實機驗證尚未完成。

建議：燒錄進行中要停止程式，關 app 視窗或在主控台按一次 Ctrl+C，等燒完。不要用 taskkill /T，燒錄進行中也不要登出或關機。

#### 記錄檔

每次執行程式（含 `-version`、`-check`、`-set-nrfutil`、`-unset-nrfutil`，以及 `-set-nrfutil` 或 `-unset-nrfutil` 與其他模式同時給的用法錯誤、`-addr` 不合法）都會另寫一個記錄檔，檔名含啟動的日期時間與行程編號，多個程式同時執行也各寫各的。無法辨識的選項、選項的值格式不對與 `-h` 在建立記錄檔之前就結束，不寫記錄檔。位置：

- Windows：使用者的 LocalAppData 資料夾下的 `nrf-factory\logs`。
- macOS：使用者資料夾的 Library 裡 Caches 下的 `nrf-factory/logs`。

記錄檔的內容是程式輸出的訊息（網址、工具檢查結果、載入的專案與警告、清除暫存檔的數量、錯誤、停止的過程），以及每次燒錄的開始（專案、側別、韌體檔名）與結果（成功、失敗訊息、逾時或中止）。每行前面加上時間；主控台上看到的文字不變。不記錄韌體內容。程式異常終止時由執行環境直接印出的當機訊息不會進記錄檔；Windows GUI 版例外，標準錯誤輸出沒有導向到檔案或管線時，程式盡力把這類訊息導進記錄檔（尚未在 Windows 上實測）。

一般啟動（不帶 `-check` 等會直接結束的選項）在完成工具檢查之後，記錄檔含一行以「工具檢查：」開頭的工具檢查結果，只寫進記錄檔、不印到主控台：採用的 nrfutil 來源、nrfutil 與 device 命令的版本（檢查有取得的才寫）、J-Link 軟體的狀態，以及畫面上顯示的工具狀態訊息；nrfutil 被擋下或找不到時寫那則訊息；設定的 nrfutil 雜湊不符或設定檔壞掉而被擋下時，開頭另寫「nrfutil 來源：釘選（設定檔），未採用：」加上設定檔記的路徑（設定檔壞掉時沒有冒號與路徑）。開發者模式上傳 nrfutil 成功，或按「安裝 device 命令」後重新檢查時，再寫一行以「工具檢查（更新）：」開頭的同樣內容。`-check` 的結果照它在主控台印出的內容進記錄檔。

每次啟動時刪除超過 30 天的記錄檔（依檔案的修改時間）。另有 500 個的上限，只為了避免資料夾無限長大，超過時從最舊的刪起；`-version`、`-check`、`-set-nrfutil` 與 `-unset-nrfutil` 也會產生記錄檔，所以保留期以天數為準，不以個數為準。資料夾裡其他檔案不動。記錄檔建立不成時（例如資料夾不可寫），主控台印一行警告，程式照常執行、不影響燒錄。Windows GUI 版沒有主控台，這種情況下不會有任何提示，app 視窗照常開啟、可以燒錄，只是這次執行沒有記錄檔。無法辨識的選項與選項的值格式不對發生在建立記錄檔之前，所以不會寫進記錄檔（GUI 版以對話框顯示）。

記錄檔含 J-Link 序號、韌體檔名與本機路徑（可能含使用者名稱），提供給公司以外的人之前請先檢查內容。

#### 專案設定檔

工站要燒多個韌體專案時，可以為每個專案準備一份專案設定檔 `project.json`，放在專案根目錄下各專案自己的資料夾。專案根目錄用 `-projects` 指定；未指定時程式依序找執行檔旁的 `sample` 資料夾、上一層的 `sample` 資料夾（release zip 解壓後執行檔在 `dist\`，因此就是解壓目錄根層的 `sample`）。都找不到時沒有專案設定檔，畫面沒有專案切換列，操作流程和 1.0 相同。

啟動時主控台會列出載入的專案；被略過的專案會在主控台與畫面 log 顯示警告與原因。

專案設定檔可能讓操作員看到的變化：

- 專案超過一個時，畫面上方有專案切換列，L / R 成功計數依專案分開。切換專案會清空已選的韌體；燒錄中不能切換。
- 專案設有側別規則時，選檔後畫面自動判定並選好 L 或 R，另一側的按鈕停用。判定不出來時兩側按鈕與開始燒錄按鈕都停用，log 以紅字說明原因，請改選正確的韌體檔。
- 專案設有版本樣式時，檔案提示與燒錄軌跡會顯示韌體版本，或顯示讀不到版本、版本判定逾時；這些都不影響燒錄。
- 專案設為整片抹除時，燒錄軌跡在 J-Link 那一行之後顯示一次「整片抹除…」，抹除、燒錄與驗證在同一個步驟內完成。這種抹除會清除晶片上所有內容；晶片已啟用讀取保護時也會直接抹除並燒錄，不會停下來。

設定檔的寫法、各種判定結果的訊息與警告訊息的處理方式見 [PROJECT-PROFILES.md](PROJECT-PROFILES.md)，release zip 內也附了這份文件。

#### macOS Gatekeeper

未簽章、未 notarize 的執行檔從下載或 AirDrop 複製到別台 Mac 時，可能被 Gatekeeper 擋下：

```bash
xattr -d com.apple.quarantine nrf-factory-darwin-arm64
```

或在 Finder 中右鍵點擊執行檔後選「開啟」。

#### Windows 下載後解除封鎖

執行檔未簽章。從網路下載的 zip 帶有網路來源標記（Mark-of-the-Web），Windows 可能在啟動時攔下這類執行檔。請在解壓之前先對 zip 解除封鎖，再解壓。兩種做法擇一：

- 檔案總管：對下載的 zip 按右鍵選「內容」，勾選「解除封鎖」後按「套用」。
- PowerShell：用 `Unblock-File` 指定該 zip。

```powershell
Unblock-File .\nrf-factory-<version>-windows-amd64.zip
```

要在解壓之前做，是因為用檔案總管內建的解壓時，zip 的標記會傳給 zip 內的每個檔案，包含內附的 nrfutil.exe；先對 zip 解除封鎖，就沒有標記可以傳下去。

如果已經先解壓了：把解壓出來的資料夾刪掉，對 zip 解除封鎖後重新解壓。這比逐一處理解壓出來的檔案可靠。

仍然被 Windows 攔下時：若出現 SmartScreen 的提示，選「其他資訊」再選「仍要執行」。這個提示在產線的一般操作員帳號上是否會出現、長什麼樣子，目前還沒有用真正從網路下載的檔案驗證過，以現場實際看到的為準。

經內部共享資料夾複製的檔案實測不帶標記，不需要這個步驟；經隨身碟複製（不是從瀏覽器下載）的檔案通常也不帶，但尚未實測。

### B.3 狀態燈與畫面操作

啟動後確認右上角狀態點：

- **綠燈**：nrfutil、`device` 命令、J-Link 三者皆偵測正常，顯示類似 `nrfutil … · nrfutil-device … · SEGGER J-Link V9.60 OK`（**必須**讀到本機安裝版號；讀不到會紅燈並要求重新安裝 J-Link）。
- **紅燈**：缺 nrfutil、缺 `device` 命令、或缺 J-Link，畫面會標明缺哪一項；依訊息安裝後**重開程式**。正式啟動（沒有 `-dev`）時，nRF Util 一欄仍顯示目前採用的 nrfutil 檔名與來源（「使用設定的 nrfutil」或「使用內附的 nrfutil」；開發者模式另有 NRFUTIL_PATH、上傳與 PATH 三種）與「安裝 device 命令」按鈕，但沒有指定 nrfutil 的選取項目，操作員不需要也不能在畫面上換工具；找不到 nrfutil 執行檔時不顯示來源，改為顯示「找不到 nrfutil，請聯絡工程人員」；設定的 nrfutil 雜湊不符或設定檔壞掉時也不顯示來源，改為顯示 A.5 節列出的對應訊息；找得到但缺 `device` 命令或 J-Link 時只顯示原本的狀態說明。
- **紅色橫幅「開發者模式：非生產設定」**：程式以 `-dev` 啟動，只用於工程人員除錯。這時 nRF Util 一欄有指定 nrfutil 的選取項目。產線上看到這條橫幅時請聯絡工程人員。

正常燒錄操作順序：

1. 確認狀態為綠燈。
2. 點選 **.hex** 韌體檔（僅支援 `.hex`；檔案只在本次燒錄暫存，結束後刪除，不會寫進程式或程式目錄）。
3. 選擇 **L** 或 **R**（產品側別與成功計數分類；不對應不同 probe）。
4. 確認「開始燒錄 L/R」按鈕可按後點下。
5. 右側 terminal 即時串流 nrfutil 輸出：一般過程白字；成功綠字（該側計數 +1）；失敗紅字（計數不增加）。
6. **清除計數**：L/R 成功次數歸零（僅存在記憶體，重開程式也會歸零）；專案超過一個時只清目前專案的計數。

燒錄進行中會鎖定檔案選擇、側別切換、專案切換與清除計數，不可並行第二筆。

nrfutil 燒錄時不輸出進度，所以燒錄進行中的按鈕會顯示已經過的秒數（例如「正在燒錄 L · 12 秒」）。等待滿 30 秒時 log 顯示一次「已等待 30 秒，nrfutil 仍在執行…」；到逾時上限的八成時再顯示一次「即將逾時（上限 5 分鐘），逾時後會自動停止」。安裝 device 命令時按鈕同樣顯示秒數，提示的上限是安裝的 10 分鐘。

燒錄開始時若列舉不到 J-Link，程式會等約 6 秒讓它重新列舉；列舉得到但連不上時，畫面顯示「J-Link 尚未就緒，等待後重試…」並自動重試，約 15 秒後仍連不上才回報錯誤。

**注意**：燒錄會改寫目標 flash 並重置晶片。接上真機前請務必確認 `.hex` 與側別（L/R）正確。

### B.4 常見問題

| 現象 | 可能原因 | 處理 |
|------|----------|------|
| 狀態紅：找不到 nrfutil；畫面顯示「找不到 nrfutil，請聯絡工程人員」，燒錄、偵測與安裝 device 命令都被拒絕 | 沒有設定的 nrfutil，內附的 `3rd` 也不在執行檔旁或上一層（正式模式不採用 PATH 上的 nrfutil） | 由工程人員依 A.5 節以 `-set-nrfutil` 設定，或把 nrfutil 放回內附的 `3rd`；除錯時可改以 `-dev` 啟動，再設定 `NRFUTIL_PATH`、在畫面上傳或使用 PATH 上的 nrfutil |
| 主控台或畫面的燒錄軌跡出現「PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev」 | 升級前靠 PATH 上的 nrfutil 運作的工站 | 工程人員依 A.5 節對那個 nrfutil 執行一次 `-set-nrfutil`，或改用內附的 `3rd` |
| 狀態紅：「nrfutil 已被更換（雜湊不符），請工程師重新設定」 | 設定的 nrfutil 在設定之後被更新或替換 | 見 A.5 節：確認檔案可信後重新執行 `-set-nrfutil`；在這之前燒錄、偵測與安裝 device 命令都會被拒絕 |
| 狀態紅：「nrfutil 設定檔無法讀取，請工程師重新設定」 | 設定檔被手動改壞或內容不完整 | 見 A.5 節：執行 `-unset-nrfutil` 後重新 `-set-nrfutil`；只要改用內附的 `3rd` 時，執行 `-unset-nrfutil` 即可 |
| 燒錄軌跡出現「設定的 nrfutil 不存在，已改用內附的 nrfutil」 | 設定的 nrfutil 被移走或解除安裝 | 可以照常燒錄；工程人員之後重新執行 `-set-nrfutil` 或 `-unset-nrfutil` |
| 主控台或燒錄軌跡出現「已忽略 NRFUTIL_PATH（需 -dev）」 | 沒有 `-dev` 時不採用 `NRFUTIL_PATH` | 改用 `-set-nrfutil` 或內附的 `3rd` 並移除這個變數；除錯時才加 `-dev` |
| 狀態紅：缺少 device command | 只裝了 core | `nrfutil install device` |
| 以腳本直接呼叫上傳 API 時回 403「上傳 nrfutil 只在開發者模式（-dev）開放」 | 沒有 `-dev` 時不接受上傳（畫面上不顯示選取項目） | 以 `-dev` 重新啟動，或改用 `-set-nrfutil` 或內附的 `3rd` |
| 指定 nrfutil 時出現「不是 nrfutil 執行檔」 | 上傳的不是本平台的執行檔，例如腳本、捷徑或另一個平台的 nrfutil | 改選本平台的 nrfutil（Windows 為 nrfutil.exe）；或在 `-dev` 下設定 `NRFUTIL_PATH` |
| 狀態紅：找不到 J-Link | 未裝 J-Link Software | 依 A.3 節安裝並確認 PATH |
| 燒錄失敗：找不到 J-Link | USB 未接或驅動異常 | 重新插拔、以 `nrfutil device list --traits jlink` 檢查 |
| 燒錄失敗：找到多個 J-Link | 同時接了兩顆以上 probe | 只留一顆再燒 |
| 開始燒錄按鈕是灰的 | 尚未選 `.hex`、正在燒錄中，或專案的側別判定還沒完成 | 先選檔；等目前燒錄或判定結束 |
| 開始燒錄與 L、R 按鈕全部是灰的，log 有紅字 | 專案設有側別規則，選的韌體判定不出側別、規則衝突，或不是有效的 Intel HEX | 確認選的是這個專案的韌體；改選正確的檔。訊息的意思見 PROJECT-PROFILES.md 的「side 規則」一節 |
| 燒錄失敗：目標的開機區受保護，需要整片抹除 | 板子先前燒過會把開機區上鎖的韌體 | 依訊息在專案設定檔把 `erase` 設為 `all` 後重新燒錄，見 PROJECT-PROFILES.md 的「erase 怎麼選」 |
| 失敗訊息結尾是「目標已開始整片抹除，目前沒有完整的韌體，請重新燒錄；重燒若仍失敗，可能需要由工程人員執行 nrfutil device recover」 | `erase` 為 `all` 的專案，燒錄步驟以連不上 J-Link 與讀取保護以外的方式失敗（包含逾時與強制停止）；抹除與燒錄在同一個步驟內，程式把它當成抹除已經開始 | 目標上可能已經沒有完整的韌體。先確認接線與供電，再用 `erase` 為 `all` 的專案重燒。重燒仍失敗，而接線與供電都正常，就找工程人員以 nrfutil 執行 recover，recover 會清除晶片上所有內容。詳見 PROJECT-PROFILES.md 的「整片抹除之後的失敗」 |
| 燒錄失敗：目標已啟用讀取保護，無法抹除或燒錄 | 晶片已啟用讀取保護，而專案的 `erase` 是 `ranges` 或沒有專案設定檔（`all` 的專案會直接抹除並燒錄，不會停下來）。燒錄或整片抹除途中 J-Link 掉線或斷電可能使晶片進入讀取保護，掉線當下的訊息可能只是一般的失敗；量產韌體自己啟用保護時，下一次燒錄也會遇到 | 改用 `erase` 為 `all` 的專案重燒，或找工程人員以 nrfutil 執行 recover。兩種做法都會清除晶片上所有內容。本程式沒有獨立的 recover 動作。詳見 PROJECT-PROFILES.md 的「目標已啟用讀取保護」 |
| 非 `.hex` 檔被拒 | 目前版本僅收 `.hex` | 換成 `.hex` 檔 |
| macOS 執行檔打不開 | Gatekeeper quarantine | 見 B.2 節 `xattr` 或右鍵開啟 |
| Windows 執行檔被攔下或雙擊沒有反應 | 下載的 zip 帶網路來源標記（Mark-of-the-Web） | 見 B.2 節「Windows 下載後解除封鎖」 |
| 關掉 app 視窗後服務就停了 | 這是預設行為（關窗即停服務） | 想保留服務可改用 `-no-browser`，再自行開啟印出的網址 |

---

安全與範圍：nRF Factory 只聽 loopback、不開對外 port；每個請求的 Host 都必須與程式印出的網址相符，會改變狀態的請求（POST）還必須帶相符的來源（Origin），讀取狀態的 GET 不要求；燒錄預設只清韌體涵蓋的範圍，專案設定檔把 `erase` 設為 `all` 時才整片抹除，用的是 recover 等級的抹除，會解除讀取保護並清除晶片上所有內容；沒有獨立的 recover 動作，也沒有獨立於燒錄之外的抹除操作；不嵌入韌體、nrfutil、J-Link；同時只允許一個燒錄工作進行。
