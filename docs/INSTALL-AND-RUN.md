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

解壓 release zip（見 B.1 節）之後，可以在終端機以 `-check` 旗標執行 `dist` 下的執行檔，讓 nRF Factory 自己檢查這台工站，不必開畫面。採用哪一個 nrfutil 的規則與正常啟動相同：設定的 nrfutil（A.5 節）、內附的 `3rd`，PATH 上的 nrfutil 只在 `-dev` 採用；以 `-dev -check` 執行時，`NRFUTIL_PATH` 排在最前面。沒有 `-dev` 而設了 `NRFUTIL_PATH` 時，開頭印出 `[INFO] 已忽略 NRFUTIL_PATH（需 -dev）`；加了 `-dev` 時，第一行是 `[INFO] 開發者模式：非生產設定`。找到要用的 nrfutil 時，在檢查項目之前多印一行 `[INFO] nrfutil 來源：`，後接釘選（設定檔）、內附（3rd/）、NRFUTIL_PATH 或 PATH。設定的 nrfutil 不存在而改用內附時，另印一行 `[INFO] 設定的 nrfutil 不存在，已改用內附的 nrfutil`；正式模式沒有可用的來源、但 PATH 上有 nrfutil 時，另印一行 `[INFO] PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev`。設定的 nrfutil 雜湊不符或設定檔壞掉時，不執行任何 nrfutil，nrfutil 一項為 `[FAIL]`，細節是 A.5 節列出的對應訊息，結束碼 1；正式模式找不到可採用的 nrfutil 時同樣不執行任何 nrfutil，細節是「找不到 nrfutil，請聯絡工程人員」。取不到使用者設定目錄時，開頭另印一行 `[INFO] 無法取得設定目錄，本次執行不採用釘選的 nrfutil：` 加上原因。

檢查的項目依序是：

- nrfutil：找得到並能執行。通過時印出採用的 nrfutil 路徑與 core 版本。
- nrfutil device：device 命令已安裝。通過時印出 device 命令的版本。
- J-Link 軟體：本機的 SEGGER J-Link 軟體找得到且讀得到安裝版本。通過時印出該版本。
- J-Link：以 `nrfutil device list --traits jlink --json` 列舉，必須剛好一顆。通過時印出這顆 J-Link 的序號。

輸出的格式：

- 每一項印一行，開頭是 `[PASS]` 或 `[FAIL]`，接著是項目名稱、全形冒號與細節。
- nrfutil 或 device 命令沒有就緒時，之後的項目不再檢查，都印成 `[FAIL]`，細節是「無法檢查（nrfutil 未就緒）」。
- J-Link 一項失敗時，細節是「找不到 J-Link」、「找到多個 J-Link，請只保留一個：」後接各顆的序號，或以「無法列舉 J-Link:」開頭的錯誤原因。
- device 命令就緒，而且 nrfutil 回報了 device 命令測試過的 J-Link 版本時，多印一行 `[INFO]`，內容是「J-Link 建議版本：」加上該版本（見 A.1 節的 tested 版）。
- 最後一行是「檢查通過」或「檢查未通過」。

全部通過時結束碼為 0，任一項失敗為 1，可以寫進工站的開機或架設腳本。開頭的 `[INFO]` 行只是提示，`NRFUTIL_PATH` 被忽略不會讓結束碼變成 1。

`-check` 檢查完就結束：不啟動服務、不開瀏覽器、不載入專案設定檔，也不檢查 `-addr`。J-Link 只列舉，不連線目標，也不讀寫目標；列舉最多等 30 秒。已知限制：因為只列舉、不實際開啟 J-Link，J-Link 列得到但連不上時（例如被別的程式佔用，或 USB 供電異常），`-check` 仍顯示通過，要到第一次燒錄才會失敗（2026-12-01 在 macOS 實測）。同時指定 `-version` 時只印版本。

### A.5 設定工站採用的 nrfutil（-set-nrfutil）

正式模式採用的 nrfutil 由工程人員在架站時設定一次，程式記下那個檔的路徑與 SHA-256，之後每次啟動都先比對內容再執行。不設定時改用內附的 `3rd`；原本靠 PATH 上的 nrfutil 運作的工站，升級後必須設定一次或改用內附的版本，否則會顯示找不到 nrfutil。

架站步驟：

1. 依 A.2 節裝好 nRF Util 與 device 命令，確認要給產線用的 nrfutil 在哪裡（Windows 上通常是安裝程式放的 nrfutil.exe）。
2. 以要跑產線的那個操作員帳號開終端機，執行 `dist` 下的執行檔，加上旗標 `-set-nrfutil`，後面接 nrfutil 的完整絕對路徑。這一步要從終端機執行，雙擊看不到輸出。
3. 成功時印出三行：「已設定 nrfutil：」加上實際路徑（符號連結會解析成實際的檔案；Windows 的捷徑檔不會）、「SHA-256：」加上雜湊、「版本：」加上 nrfutil 回報的版本，結束碼 0。
4. 失敗時印出「未設定 nrfutil：」加上原因，例如找不到檔案、不是本平台的執行檔、執行 `--version` 失敗，結束碼 1，設定檔不會被改動。
5. 以 A.4 節的 `-check` 確認：`[INFO] nrfutil 來源：釘選（設定檔）`，且 nrfutil 一項通過。

`-set-nrfutil` 會先實際執行一次那個檔取得版本，確認是 nrfutil；只有本平台的執行檔能通過，腳本或捷徑檔本身不行。它不啟動服務也不開瀏覽器，和 `-check`、`-version`、`-unset-nrfutil` 同時指定時視為用法錯誤（結束碼 2）。要取消設定，改回內附的 `3rd`，執行 `-unset-nrfutil`；本來就沒有設定時也以結束碼 0 結束並說明。

設定檔的位置與範圍：

- 設定檔是作業系統的使用者設定目錄下 `nrf-factory` 資料夾裡的 `config.json`。Windows 上是該帳號 AppData 下的 Roaming 資料夾，macOS 上是該帳號資源庫裡的 Application Support。
- 設定檔屬於帳號：每個操作員帳號各有一份，工站有多個操作員帳號時，每個帳號都要各執行一次 `-set-nrfutil`。
- macOS 與 Linux 上，資料夾只有本人可讀寫、設定檔只有本人可讀寫。
- 程式沒有任何畫面或網頁 API 能修改設定檔，瀏覽器改不了要執行哪個檔。
- `-set-nrfutil` 與 `-unset-nrfutil` 只改寫設定檔裡 nrfutil 這一項，其他項目原樣保留；設定檔無法讀取時則整個重寫。
- 只有 nrfutil 這一個啟動器執行檔在雜湊範圍內。它另外安裝的 device 等子命令與 SEGGER J-Link 不在比對範圍內，`nrfutil install device` 或升級 device 命令不需要重新設定。

畫面會顯示什麼，以及怎麼處置：

| 狀況 | 畫面與主控台 | 處置 |
|------|--------------|------|
| 設定的檔案內容變了（例如 nrfutil 被更新、被替換） | 狀態紅，「nRF Util」一欄顯示「nrfutil 已被更換（雜湊不符），請工程師重新設定」，不顯示來源；燒錄、偵測與安裝 device 命令都被拒絕；程式不會改用內附或 PATH 上的 nrfutil | 工程人員確認那個檔是可信的 nrfutil 之後重新執行 `-set-nrfutil`，再重開程式 |
| 設定檔壞掉（不是合法的 JSON、欄位不對、路徑不是絕對路徑、雜湊不是 64 個十六進位字元） | 同上，訊息是「nrfutil 設定檔無法讀取，請工程師重新設定」 | 設定檔無法讀取時，執行 -unset-nrfutil 後重新 -set-nrfutil；只要改用內附的 `3rd` 時，執行 `-unset-nrfutil` 即可 |
| 設定的檔案不存在（被移走或解除安裝） | 改用內附的 nrfutil，主控台與畫面的燒錄軌跡顯示「設定的 nrfutil 不存在，已改用內附的 nrfutil」；沒有內附時顯示「找不到 nrfutil，請聯絡工程人員」，燒錄、偵測與安裝 device 命令都被拒絕 | 有內附時可以照常燒錄；工程人員之後重新執行 `-set-nrfutil` 或 `-unset-nrfutil` |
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
  nrf-factory-windows-amd64.exe      （Windows 版才有）
  nrf-factory-darwin-arm64           （macOS 版才有）
```

### B.2 啟動

執行檔為單一自足程式：啟動後綁定本機 loopback（`127.0.0.1`），並自動以獨立 profile 的 Chrome / Edge app 視窗開啟操作畫面。**關閉該 app 視窗，或在主控台按 Ctrl+C，都會停止服務。**

雙擊啟動：

| 平台 | 動作 |
|------|------|
| Windows | 進 `dist\` 資料夾，檔案總管雙擊 `nrf-factory-windows-amd64.exe` |
| macOS | Finder 雙擊 `dist/nrf-factory-darwin-arm64`（Unix 執行檔，Finder 會用終端機執行；首次可能被 Gatekeeper 擋，見下方處理方式） |

也可在終端機直接執行（以 macOS 為例）：

```bash
./dist/nrf-factory-darwin-arm64
```

啟動行為：

1. 綁定 `127.0.0.1` 隨機 port（不對外網開放），主控台印出 `nRF Factory: http://127.0.0.1:<port>`。
2. 找到 Chrome / Edge / Chromium / Brave 其一時，開獨立 app 視窗（專用 profile）；找不到時退回開系統預設瀏覽器分頁。
3. 關閉 app 視窗即停止服務；Ctrl+C 亦停止服務並關閉該 app 視窗。
4. 燒錄進行中關窗或按一次 Ctrl+C，會等燒完才停止（結束碼 0）。等待期間關閉主控台視窗或收到系統的結束要求不算強制停止，只有再按一次 Ctrl+C（或 Ctrl+Break）才會強制停止。再按一次 Ctrl+C 為強制停止：nrfutil 會被中止，結束碼 1，目標可能只寫入一部分，需重新燒錄。強制停止後 J-Link 會短暫從列舉中消失（實測 macOS 約 1 秒、Windows 約 4 秒，發生在停止後約 5 秒）。`erase` 為 `ranges` 的專案在強制停止後可以直接重燒（2026-12-01 在 macOS 實測 10 次都成功）。`erase` 為 `all` 的專案，寫入被中止之後的下一次整片抹除有一定機率失敗（2026-12-01 在 macOS 實測，不先重置時 52 次裡 8 次，與等待多久再燒無關）；失敗之後若先存取過目標記憶體，就只剩 recover 能恢復。程式因此在整片抹除之前先重置目標。加入這個步驟之後，同樣的條件在 macOS 經程式實測累計 40 次沒有失敗。細節見 PROJECT-PROFILES.md 的「all 的步驟與為什麼先重置」。萬一仍失敗，依訊息結尾的說明處理，見 B.4 節「目標已開始整片抹除」與「目標重置失敗」兩列。另外，燒錄或抹除途中 J-Link 掉線或斷電時，目標可能進入讀取保護，重燒也不會好，見 B.4 節「目標已啟用讀取保護」一列。

啟動旗標與環境變數：

| 旗標 / 變數 | 說明 |
|-------------|------|
| `-addr` | loopback 監聽位址，預設 `127.0.0.1:0`（隨機 port）；工廠可固定，如 `127.0.0.1:17832`；只接受 IP 字面寫法的 loopback 位址或 `localhost`，其他位址會拒絕啟動；不可用埠 80；以 `localhost` 指定時，實際的位址與印出的網址是 `127.0.0.1`（或 `::1`），請用程式印出的網址開啟，手動輸入 `localhost` 的網址會被拒絕 |
| `-no-browser` | 只啟動服務、不開瀏覽器；用主控台印出的網址自行開啟，Ctrl+C 停止 |
| `-version` | 印出版本後結束程式，不開瀏覽器 |
| `-check` | 檢查工具與 J-Link 後結束程式，不啟動服務、不開瀏覽器、不連線目標；見 A.4 節「用 -check 檢查工站」 |
| `-set-nrfutil <路徑>` | 設定正式模式採用的 nrfutil，寫入本帳號的設定檔後結束；見 A.5 節 |
| `-unset-nrfutil` | 清除設定的 nrfutil 後結束，改回內附的 `3rd`；見 A.5 節 |
| `-projects` | 專案根目錄（見下方「專案設定檔」） |
| `-dev` | 開發者模式，非生產設定，只給工程人員除錯用，產線不要加。啟動時主控台印「開發者模式：非生產設定」，畫面最上方常駐同一句的紅色橫幅；開放 `NRFUTIL_PATH`、畫面上傳 nrfutil 與 PATH 上的 nrfutil。啟動時依 NRFUTIL_PATH、設定檔、內附、PATH 的順序決定；執行期間上傳成功則改用上傳的那一份，只在本次執行有效，不寫進設定檔。設了 `NRFUTIL_PATH` 時不讀設定檔，設定檔壞掉或設定的 nrfutil 雜湊不符都不會擋下它。設定的檔案不存在、也沒有內附而改用 PATH 上的 nrfutil 時，主控台與燒錄軌跡顯示「設定的 nrfutil 不存在，已改用 PATH 上的 nrfutil」。燒錄照常可用。可與 `-check` 併用 |
| `NRFUTIL_PATH` | 只在 `-dev` 有效：指向要使用的 `nrfutil` 完整路徑。啟動時依 NRFUTIL_PATH、設定檔、內附、PATH 的順序決定；執行期間上傳成功則改用上傳的那一份，只在本次執行有效。設了這個變數時不讀設定檔，設定檔壞掉或雜湊不符都不會擋下它。沒有 `-dev` 而設了這個變數時，程式忽略它、照設定的 nrfutil、內附的 `3rd` 的順序找，主控台與畫面的燒錄軌跡都會顯示「已忽略 NRFUTIL_PATH（需 -dev）」 |
| `NRF_FACTORY_PROFILE` | 覆寫 app 視窗使用的 Chrome profile 目錄（預設在系統暫存區） |

固定 port 範例：

```bash
./dist/nrf-factory-darwin-arm64 -addr 127.0.0.1:17832
```

需已安裝 Chrome、Edge、Chromium 或 Brave 其一才會走 app 視窗；否則自動退回一般瀏覽器分頁。

#### 專案設定檔

工站要燒多個韌體專案時，可以為每個專案準備一份專案設定檔 `project.json`，放在專案根目錄下各專案自己的資料夾。專案根目錄用 `-projects` 指定；未指定時程式依序找執行檔旁的 `sample` 資料夾、上一層的 `sample` 資料夾（release zip 解壓後執行檔在 `dist\`，因此就是解壓目錄根層的 `sample`）。都找不到時沒有專案設定檔，畫面沒有專案切換列，操作流程和 1.0 相同。

啟動時主控台會列出載入的專案；被略過的專案會在主控台與畫面 log 顯示警告與原因。

專案設定檔可能讓操作員看到的變化：

- 專案超過一個時，畫面上方有專案切換列，L / R 成功計數依專案分開。切換專案會清空已選的韌體；燒錄中不能切換。
- 專案設有側別規則時，選檔後畫面自動判定並選好 L 或 R，另一側的按鈕停用。判定不出來時兩側按鈕與開始燒錄按鈕都停用，log 以紅字說明原因，請改選正確的韌體檔。
- 專案設有版本樣式時，檔案提示與燒錄軌跡會顯示韌體版本，或顯示讀不到版本、版本判定逾時；這些都不影響燒錄。
- 專案設為整片抹除時，程式先重置目標（不顯示在燒錄軌跡），重置成功後燒錄軌跡顯示「整片抹除…」，再燒錄。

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
| 主控台出現「PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev」 | 升級前靠 PATH 上的 nrfutil 運作的工站 | 工程人員依 A.5 節對那個 nrfutil 執行一次 `-set-nrfutil`，或改用內附的 `3rd` |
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
| 失敗訊息結尾是「目標已開始整片抹除，目前沒有完整的韌體，請重新燒錄；重燒若仍失敗，可能需要由工程人員執行 nrfutil device recover」 | 整片抹除已經動到目標之後燒錄沒有完成 | 目標上已經沒有完整的韌體。先排除原因後，用同一個專案重燒；不要在這之前改用 `erase` 為 `ranges` 的專案或沒有專案設定檔去燒（推論會讓晶片進到只剩 recover 能恢復的狀態）。重燒仍失敗（不論訊息是讀取保護提示、重置失敗的說明，或 nrfutil 回報連不上目標、偵測不到支援的核心），而接線與供電都正常，就找工程人員以 nrfutil 執行 recover，recover 會清除晶片上所有內容。2026-12-01 在 macOS 實測：抹除途中 J-Link 掉線或斷電，出現過重燒救不回來的讀取保護；寫入被中止之後不先重置的整片抹除失敗時，第一個指令是重置就能直接燒錄成功，先存取過記憶體則只剩 recover 能恢復。後者程式的對策是在整片抹除前先重置目標，見 B.2 節第 4 點與 PROJECT-PROFILES.md 的「實測：整片抹除失敗之後的狀態」 |
| 失敗訊息結尾是「目標重置失敗，尚未抹除；接線與供電正常仍失敗時，可能需要由工程人員執行 nrfutil device recover」 | `erase` 為 `all` 的專案，整片抹除之前的重置步驟失敗；這一次的燒錄還沒抹除目標。先前的整片抹除失敗之後又被存取過記憶體、nrfutil 回報偵測不到支援的核心的晶片，也會出現這則訊息 | 確認 J-Link 與目標板的接線、供電後重燒。仍失敗，或燒錄軌跡是偵測不到支援的核心，就找工程人員以 nrfutil 執行 recover，recover 會清除晶片上所有內容。本程式不提供 recover |
| 燒錄失敗：目標已啟用讀取保護，無法抹除或燒錄 | 晶片已啟用讀取保護。2026-12-01 在 macOS 實測：燒錄或整片抹除途中 J-Link 掉線或斷電，可能使晶片進入讀取保護；掉線當下的訊息可能只是一般的失敗，要到重燒時才出現這個提示 | 重燒、把 `erase` 設為 `all` 都救不回來。請找工程人員以 nrfutil 執行 recover，recover 會清除晶片上所有內容，之後即可正常燒錄。重燒失敗時若沒有這個提示，而是 nrfutil 回報偵測不到支援的核心，處置相同，見「目標已開始整片抹除」一列。本程式不提供 recover。詳見 PROJECT-PROFILES.md 的「目標已啟用讀取保護」 |
| 非 `.hex` 檔被拒 | 目前版本僅收 `.hex` | 換成 `.hex` 檔 |
| macOS 執行檔打不開 | Gatekeeper quarantine | 見 B.2 節 `xattr` 或右鍵開啟 |
| Windows 執行檔被攔下或雙擊沒有反應 | 下載的 zip 帶網路來源標記（Mark-of-the-Web） | 見 B.2 節「Windows 下載後解除封鎖」 |
| 關掉 app 視窗後服務就停了 | 這是預設行為（關窗即停服務） | 想保留服務可改用 `-no-browser`，再自行開啟印出的網址 |

---

安全與範圍：nRF Factory 只聽 loopback、不開對外 port；每個請求的 Host 都必須與程式印出的網址相符，會改變狀態的請求（POST）還必須帶相符的來源（Origin），讀取狀態的 GET 不要求；燒錄預設只清韌體涵蓋的範圍，專案設定檔把 `erase` 設為 `all` 時才在燒錄前整片抹除；不提供 recover，也沒有獨立於燒錄之外的抹除操作；不嵌入韌體、nrfutil、J-Link；同時只允許一個燒錄工作進行。
