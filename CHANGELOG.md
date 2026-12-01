# Changelog

本專案採 SemVer；git tag 慣例 `vMAJOR.MINOR.PATCH`。版號與 bump 規則見 `tickets/release-01-versioning-policy.md`。

## [1.1.0]

新增專案設定檔：同一個程式可以服務多個韌體專案，並可為專案加上側別判定、版本號顯示與整片抹除。沒有專案設定檔時，畫面沒有專案切換列，操作流程和 1.0 相同。

### Added
- 專案設定檔：專案根目錄下每個子資料夾是一個專案，資料夾名稱是專案 id，裡面的 `project.json` 是該專案的設定檔；韌體檔可以放在同一個資料夾，仍由操作員選檔。專案根目錄用啟動旗標 `-projects` 指定，未指定時依序找執行檔旁與上一層的 `sample` 資料夾。寫法見 docs/PROJECT-PROFILES.md（release zip 內附），範例見 examples/project.example.json。
- 設定檔不合規定時整個專案被略過，並在啟動的主控台與畫面顯示警告與原因，包含未知或重複的頂層欄位、`side` 與 `version` 內層重複的欄位（包含名稱只差在大小寫）、任何欄位的值不合規定、資料夾或 `project.json` 是連結（符號連結或 junction）。不會以缺了某項設定的狀態載入。`side`、`version`、`erase` 寫成 `null` 視同沒寫。
- 專案切換列：專案超過一個時顯示，L / R 成功計數依專案分開；切換專案會清空已選的韌體，燒錄中不能切換；清除計數只清目前的專案。只有一個專案時不顯示切換列。
- 從韌體內容判定 L / R（`side`）：選檔後自動判定，選好判定出的側別並停用另一側；判不出來、規則衝突或檔案不是有效的 Intel HEX 時，兩側與開始燒錄都停用，不能燒錄；判定的請求本身失敗時維持手動選擇並提示燒錄時仍會檢查。燒錄前後端會再判定一次，判定不成功或與送出的側別不同就拒絕。`bytes` 規則的位址必須寫成以 `0x` 或 `0X` 開頭的十六進位，寫錯時警告直接指出位址的格式。
- 設有側別規則的專案會嚴格檢查 `.hex` 的結構：結束記錄之後還有內容（包含兩個 `.hex` 直接接在一起）、資料位址重疊、單筆記錄跨 64 KiB、記錄格式或檢查碼錯誤等都視為無效，不能燒錄。沒有側別規則的專案不因 `.hex` 的結構擋下燒錄。
- 從韌體內容讀出版本號（`version`）：1 到 4 條 RE2 樣式，各剛好一個擷取群組；擷取結果須為 1 到 32 個可見的 ASCII 字元，所有合格結果一致才算讀到。讀到時檔案提示與燒錄軌跡顯示版本號，結果不一致或沒有合格結果時顯示讀不到版本。比對超過約 2 秒時顯示版本判定逾時，同一個專案在這次程式執行期間不再判定版本（之後立即得到逾時，不再等待），主控台印一行說明，重新啟動程式後恢復；其他專案不受影響。版本判定不影響燒錄。
- 抹除策略（`erase`）：預設 `ranges` 只清韌體涵蓋的範圍，與 1.0 相同；`all` 在燒錄前先重置目標再整片抹除，燒錄軌跡顯示「整片抹除…」，適用於要清掉晶片上殘留的舊資料，或開機區受保護而燒不進去的板子。整片抹除已經動到目標之後的失敗，包含逾時與強制停止，訊息結尾會說明目標已開始整片抹除、目前沒有完整的韌體、需要重新燒錄，以及重燒若仍失敗可能需要由工程人員執行 nrfutil device recover；抹除從頭到尾連不上 J-Link 而放棄時沒有這段說明。重置以連不上 J-Link 以外的原因失敗時不抹除，訊息結尾說明目標重置失敗、尚未抹除，接線與供電正常仍失敗時可能需要由工程人員執行 nrfutil device recover。重置與抹除步驟遇到連不上 J-Link 時，與燒錄步驟一樣自動重試。
- 新的判定 API `/api/inspect`；`/api/state` 的回應新增專案清單（含各專案是否有側別、版本規則與抹除策略）、專案警告，以及燒錄與安裝的逾時上限秒數。載入的專案超過一個時，`/api/flash` 與 `/api/inspect` 必須帶 `project` 指定專案，否則回「請指定專案」；`/api/reset` 不帶 `project` 時清除所有專案的計數。

### Changed
- 燒錄與安裝 device 命令進行中，按鈕顯示已經過的秒數；等待 30 秒與到逾時上限的八成時各在 log 提示一次。
- nrfutil 回報寫入位址落在受保護區域而燒錄失敗時，訊息改為說明需要整片抹除與處理方式，不再只有 nrfutil 的原文；沒有專案設定檔時，訊息提示建立專案設定檔並把 `erase` 設為 `all`。
- nrfutil 回報目標已啟用讀取保護時，訊息改為指出原因與處置：由工程人員執行 nrfutil device recover 後再燒錄，並提醒 recover 會清除晶片上所有內容。不自動重試；`ranges`、`all` 與沒有專案設定檔都適用。重置或整片抹除步驟就被讀取保護擋下時，不附上「目標已開始整片抹除」的說明。程式本身仍不提供 recover。

### Fixed
- 忙碌狀態的互斥：前一筆作業收尾與下一筆作業開始之間的極短空檔內，下一筆作業的忙碌狀態可能被前一筆清掉，讓第三筆作業得以同時使用同一顆 J-Link；現在不會。

### Known issues
- 燒錄或整片抹除途中 J-Link 掉線或斷電，可能使晶片進入讀取保護（2026-12-01 在 macOS 以 nRF54L 系列目標實測，四次裡三次發生）。之後抹除與燒錄都在約 1 秒內被拒，把 `erase` 設為 `all` 也救不回來；掉線當下的訊息可能只是一般的失敗，重燒時才出現讀取保護的提示。需要由工程人員手動執行 nrfutil device recover（會清除晶片上所有內容），之後即可正常燒錄。追蹤於 tickets/flash-05。
- 前一筆寫入被中止（強制停止）之後，不先重置就整片抹除有一定機率失敗（2026-12-01 在 macOS 以 nRF54L 系列目標實測 52 次裡 8 次，與等待多久再燒、J-Link 是否掉線都無關）。失敗時整片抹除等待記憶體控制器就緒逾時，之後目標連不上，nrfutil 回報偵測不到支援的核心；這不是讀取保護，所以不會出現讀取保護的提示，重燒與整片抹除都無效，只有由工程人員執行 nrfutil device recover 才恢復。`erase` 為 `ranges` 的專案在同樣的條件下 10 次都成功。整片抹除之前先重置，手動下指令 20 次全過。程式因此在整片抹除之前先重置目標。加入這個步驟之後，同樣的條件在 macOS 經程式實測 30 次全部成功（停止後 2 秒重燒 20 次、10 秒重燒 10 次）。晶片內部的機制沒有查明。萬一仍失敗，處置順序：失敗訊息結尾是目標已開始整片抹除或目標重置失敗的說明時，先確認接線與供電再重燒；重燒仍失敗，就找工程人員執行 recover。程式本身仍不提供 recover。尚未實機確認：開機區受保護的板子在先重置的流程下是否正常、治具沒有把重置腳接到 J-Link 時重置的行為、燒錄逾時之後立即重燒是否同樣會觸發這個問題。追蹤於 tickets/flash-05。

## [1.0.1]

可靠性修補：停止與收尾。操作流程不變。

### Changed
- 「待燒錄裝置」與「nRF Util」兩個區塊移到頁面最上方，先確認工具與裝置狀態再選韌體。

### Fixed
- 終端機按一次 Ctrl+C 不再中斷燒錄：nrfutil 改在獨立的行程群組執行（Windows 為不共用 console），不會和程式一起收到終端機的中斷訊號；程式照訊息所說等燒完才停止。
- 強制停止（作業進行中第二次 Ctrl+C）現在會中止 nrfutil 的整個行程樹並刪除暫存韌體，不再留下孤兒行程繼續寫入、也不再把韌體檔留在暫存目錄；結束碼改為 1，畫面提示目標可能只寫入一部分、需重新燒錄。
- 燒錄逾時時一併結束 nrfutil 啟動的子行程，不只最上層的 launcher。
- 開始停止後不再接受新的作業：停止當下還在上傳的燒錄請求不會在程式結束前才啟動 nrfutil。
- 偵測裝置因逾時或強制停止而中斷時，畫面顯示「偵測逾時」或「偵測已被強制中止」，不再誤報為找不到 J-Link 或晶片未供電。
- 燒錄開始時若列舉不到 J-Link，會自動重試列舉、最多等約 6 秒再繼續。強制停止後 J-Link 會短暫從列舉中消失，先前這段時間送出的燒錄會直接回「找不到 J-Link」。真的沒接 J-Link 時，錯誤因此晚幾秒出現。
- 燒錄時 nrfutil 回報連不上 J-Link 會自動重試，約 15 秒後仍連不上才回報錯誤。強制停止後約 5 秒內 J-Link 列舉得到但開不了，先前這時重燒只會看到英文的 nrfutil 錯誤。重試執行的步驟與手動重燒相同。
- 程式啟動時清除先前殘留在暫存目錄的韌體檔（只清超過燒錄逾時上限的舊檔），處理程式被系統強制結束或當機後留下的檔案。
- 上傳 nrfutil 之後，回應的狀態不再誤報為忙碌中。

### Internal
- Windows 的行程隔離與整棵行程樹的終止有了自動測試，CI 新增在 Windows runner 上執行的測試 job。
- 新增 docs/TESTING.md，說明各項測試與驗證需不需要 Windows VM。

### Known issues
- Windows 上燒錄進行中關閉主控台視窗：系統約 5 秒後強制結束程式，nrfutil 仍會把燒錄寫完，但結果與計數遺失（先前的行為是寫到一半被中斷）；殘留的暫存韌體檔在下次啟動時清除。燒錄中請改關 app 視窗或按 Ctrl+C。追蹤於 tickets/run-04。
- 連不上 J-Link 以外的燒錄失敗（例如寫入途中接觸不良）不會自動重試。發版後的實測發現，寫入途中 J-Link 掉線可能使晶片進入讀取保護，這時重燒無效，處置見 1.1.0 的 Known issues。

## [1.0.0]

首個正式版。內容與 0.1.6 相同，宣告介面與操作流程穩定，0.1.x 系列的功能自此視為正式基線：

- 燒錄流程：外部 .hex 選取、L/R 側別、燒錄與成功計數、清除計數；燒錄期間 UI 鎖定、瀏覽器斷線不中斷硬體寫入、關窗前確認。
- 環境偵測：preflight 回報 nrfutil core / device 版本與 SEGGER J-Link 實際安裝版本；偵測裝置按鈕分別回報 J-Link 與 MCU 存在狀態；一鍵安裝 device 命令（已安裝自動灰化）。
- 交付：release zip 內附 nrfutil（3rd/），解壓即用；zip 佈局鏡射開發樹；SHA256SUMS 與內容驗證納入 release workflow。
- 品質：Go 單元測試與 Playwright UI 功能測試（CI 全跑），macOS 與 Windows（Parallels VM）雙平台實測驗證。

## [0.1.6]

### Fixed
- busy 狀態釋放改為 panic-safe：flash 與 install-device handler 補上與其他 handler 一致的 defer 安全網，避免極端情況下 busy 卡死導致所有操作回 409、需重啟才能恢復。

### Changed
- CI 警告清理（Go cache 與 Node 20 actions）。
- 文件：AGENTS.md 新增 prlctl Windows VM 驗證流程（實測過的 EncodedCommand、共享交換、host 端拍照與各坑）；README 補手動補發 release 流程；tickets 全面稽核校正（package-02/release-02/run-04/package-04/test-01 過時敘述、補交叉引用）。

## [0.1.5]

### Added
- 偵測裝置按鈕：一鍵回報兩個獨立狀態——J-Link 是否連接（`nrfutil device list`）與 MCU 是否存在（`nrfutil device device-info` 實際讀晶片），各自紅綠顯示；無探針或無晶片時給出明確指引，macOS 與 Windows 同流程。
- preflight 顯示 SEGGER J-Link 實際安裝版本（如 `SEGGER J-Link V9.60 OK`）：解析 SEGGER pack 目錄（V960、V924a 形式）、優先採 active install 或最新版；缺 J-Link 或讀不到版本時，訊息附上 nrfutil device 命令的 tested 版（如 V9.24a）指出該裝哪版。

### Changed
- 「安裝 device 命令」按鈕在 device 命令已安裝時灰化並顯示已安裝，不再可重複觸發。

## [0.1.4]

### Fixed
- 燒錄中的 UI 鎖定：先前 flash 送出後 UI 會短暫解鎖，操作員可能誤按清除計數或安裝等按鈕；現在整段燒錄期間確實鎖住，且燒錄中重新整理或關閉視窗會先跳確認。
- 燒錄／安裝不再被瀏覽器斷線中斷：重新整理、關閉視窗或連線瞬斷不會再腰斬正在進行的 nrfutil（避免半寫入的目標）；關閉視窗時若仍在燒錄，會等到完成才停止服務（可再按一次 Ctrl+C 強制停止）。

### Changed
- release 產物加上 SHA256SUMS 回驗與 zip 內容檢查；CI 升到 Node 22 並修正 go.sum 快取警告。

## [0.1.3]

### Fixed
- 後端斷線時的按鈕鎖定：離線（無法連線本機服務）時，除了 flash，清除計數與安裝 device 命令按鈕也一併停用，避免按下去才報錯；先前只有 flash 會停用。

### Added
- Playwright 功能測試套件：以 route mock 涵蓋 UI 的所有按鈕與輸入（firmware/tool 選檔、L/R 選側、燒錄成功/失敗/忙碌/離線、清除計數、安裝 device 命令），不需 nrfutil 或 J-Link 硬體即可執行；CI 新增 ui-test job 一併跑過。

## [0.1.2]

### Added
- 內附 nrfutil：release zip 依平台附上 `3rd/nrfutil`（macOS）/ `3rd/nrfutil.exe`（Windows），程式啟動自動採用（優先序 `NRFUTIL_PATH` > 內附 `3rd/` > PATH），macOS 並自動清除 quarantine 與補上執行權限；工站不必另裝或手動指定 nrfutil core。UI 的 nRF Util 選取項目會標示使用內附版本。

### Fixed
- J-Link 偵測改為同時掃 SEGGER 標準安裝路徑（Windows `C:\Program Files\SEGGER\JLink[_V*]`、macOS `/Applications/SEGGER/JLink*`）與 PATH：安裝 J-Link 後不必手動設 PATH 即可轉綠。缺 J-Link 時的訊息會附上 nrfutil 回報的 tested 版，指出該裝哪一版。

## [0.1.1]

### Fixed
- macOS 雙擊啟動：release zip 佈局改為鏡射開發樹（執行檔在 `dist/`），修正舊平整 zip 導致啟動器找不到執行檔的問題。

### Changed
- 移除 `exec.command`：執行檔本身即為雙擊啟動目標（macOS 由 Finder 以終端機執行 Unix 執行檔）。
- release zip 只附兩份文件：`CHANGELOG.md`（版本演進）與 `docs/INSTALL-AND-RUN.md`（安裝 toolchain 與執行）；`docs/INSTALL-TOOLS.md` 內容併入 INSTALL-AND-RUN 後移除。
- 文件修正：AGENTS.md 專案結構與建置指令對齊實際 flat 佈局。

## [0.1.0]

### Added
- Go 內建 browser app-window session：偵測 Chrome / Edge / Chromium / Brave，以獨立 profile 的 `--app` 視窗開啟；關窗或 Ctrl+C 即停止服務。
- App 內指定 nrfutil 執行檔（`/api/tool`，同 `.hex` 選檔 UX）與一鍵安裝 device 命令（`/api/install-device`，串流輸出到終端）。
- 版本戳記：`-version` 旗標、console 啟動 banner 與 UI footer 顯示版本（`-ldflags -X` 注入）。
- 多平台建置與打包 `Makefile`（`build` / `dist` / `package`），產出 per-platform zip 與 `SHA256SUMS`。
- GitHub Actions：CI（gofmt / vet / test / cross build）與 tag 觸發的 Release 流程。
- 文件：nRF Util 元件與版本管理、Windows / Parallels 驗證紀錄、build→run pipeline tickets。

### Changed
- 啟動改為單一自足執行檔：移除 `exec.sh` / `exec.bat` / `scripts/browser-app.sh`；README 改為「雙擊平台 exe」。
- J-Link 版本以 `nrfutil device --version` 報的 tested 版為準（現 V9.24a），不再以某台機器現裝版為基準。
- 移除 macOS Intel（darwin/amd64）目標；只出 Windows amd64 與 macOS Apple Silicon。
