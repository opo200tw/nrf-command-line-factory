# run-04 與 package-01 設計方案：Windows 關閉主控台的收尾與 GUI 變體

這是設計方案。記錄檔（PR 70）、未確認燒錄的標記（PR 71）與關閉主控台後的自行收尾（PR5，PR 73）已實作，關閉主控台的收尾已做 VM 驗證並有後續修正（見 PR5 的狀態）；GUI 變體（PR6）已合併於 PR 75，VM 驗證尚未進行。

- 對應 ticket：`tickets/run-04-windows-console-close.md`（GitHub issue #10）、`tickets/package-01-windows-gui-subsystem.md`（GitHub issue #3）
- 日期：2026-12-01
- 狀態：產品負責人 2026-12-02 已就文末「需要決定的事項」第 1 到 8 點定案，全部採建議

設計依據的是 `chore-release-v1.1.0` worktree 當時的程式（設計報告沒有記下 commit）。每段的「依據」標明證據類別：

- 程式：讀碼所得。
- 實測：引用 `.docs/reviews/2026-12-01-hardware-test-and-gaps.md`。
- 文件：Microsoft 或 Go 官方文件。
- 推論：沒有實測也沒有讀到程式，由機制推得。

## 結論

1. 現況有一個違反最高優先順序（不留下寫到一半的目標）的漏洞：操作員先按一次 Ctrl+C 進入等待，之後再關閉主控台視窗（設計時認為在工作管理員按結束工作也一樣；2026-12-02 實測對程式按結束工作是立即結束，與 taskkill /F 相同，不走這條路），這次關閉會被當成「第二次 Ctrl+C」，程式因此強制中止 nrfutil，目標只寫入一部分。如果程式不中止、直接被系統結束，nrfutil 反而會把燒錄寫完。這是程式碼可以直接推得的結果，還沒有實測。建議最先修。（這段描述的是 PR 73 之前的行為；PR 73 之後先 Ctrl+C 再關主控台已實測，不再強制中止 nrfutil，見 PR5 的 VM 驗證結果。）
2. 收到 CTRL_CLOSE_EVENT 後約 5 秒，系統一定會結束程式，無法延長或擋下。在這 5 秒內唯一能讓收尾跑完的做法是中止 nrfutil，正好違反最高優先。所以 run-04 的方向是讓燒錄寫完，同時讓操作員一定知道這次結果未確認：燒錄開始時在磁碟寫下「未確認燒錄」標記，下次啟動時提示；關閉當下也在畫面上提示。
3. 計數本來就只存在記憶體（`docs/INSTALL-AND-RUN.md` B.3 寫明「重開程式也會歸零」），每次結束都會歸零。真正遺失的只有「這一片的結果」，補救方式是請操作員重燒這一片。
4. GUI 變體會讓「關閉主控台視窗」這條路徑在預設交付中消失，但工作管理員結束、taskkill /F、登出或關機、當機這幾條路徑仍在。所以未確認燒錄的標記兩種變體都需要。（補註：登出或關機在 2026-12-05 實測時，修正前的建置不會留下標記，因為系統先結束 nrfutil、程式先得到一般的燒錄失敗而移除了標記；#131 之後，執行過寫入命令而失敗的那一筆標記保留 10 秒，這段時間內程式以任何方式停止都會留下，修正後的登出與關機已在同日實測留下提示，條件與實測見 `docs/INSTALL-AND-RUN.md` B.2「啟動行為」第 5 點。）另外 GUI 變體有一個必改項：preflight 啟動的子行程目前沒有隱藏主控台，換成 GUI 版後每次啟動都會跳出黑窗。

## 現況分析：Windows 上各種結束方式

### 共用的程式路徑

依據：程式。

- `main.go` 的 `main()`：
  - 用 `signal.Notify` 把 `os.Interrupt` 與 `syscall.SIGTERM` 註冊到 `sigCh`。
  - 以 `select` 等三件事之一：app 視窗結束（`session.done`）、訊號、server 錯誤。
  - 之後依序：呼叫 `stopAccepting()`；若 `isBusy()` 就進 `waitUntilIdle`，等待上限是 `shutdownWaitLimit`（11 分鐘），期間仍監聽 `sigCh`。
  - 等待期間 `sigCh` 再來任何訊號，就把 `forced` 設成 true 並呼叫 `abortOperations()`（取消 `opCtx`，`execCommand` 的 `cmd.Cancel` 接著呼叫 `killCommandTree`，也就是 `taskkill /T /F`），再用 `abortGrace` 等 handler 收尾。
  - 最後呼叫 `session.kill()`、`server.Shutdown`（5 秒），在 forced 時 `os.Exit(1)`。
- `waitUntilIdle` 收到訊號通道的任何訊號都一樣處理，不分訊號種類。這就是結論 1 那個漏洞的位置。
- Go 怎麼對應 Windows 的主控台事件：
  - Go runtime 的 `ctrlHandler` 把 CTRL_C、CTRL_BREAK 對應成 SIGINT（也就是 `os.Interrupt`），把 CTRL_CLOSE、CTRL_LOGOFF、CTRL_SHUTDOWN 對應成 SIGTERM。對 SIGTERM，處理執行緒會停住不返回，讓程式有時間收尾。`os/signal` 的文件寫明：收到這三個事件「the process will still get terminated unless it exits」。
  - 設計者讀的是本機 go1.27.1 的 `runtime/os_windows.go`。`go.mod` 和 CI 用的是 1.22。停住處理執行緒這個行為據設計者記憶在 1.17 加入，1.22 應已包含，屬推論，可在 1.22 原始碼確認。12-01 實測閒置時關主控台會印出停止訊息並以 0 結束，與這個行為一致。
- Microsoft 的 HandlerRoutine 文件（依據：文件）：
  - CTRL_CLOSE_EVENT 的時限是 `SPI_GETHUNGAPPTIMEOUT`，預設 5000 ms。
  - 設計時依文件認為工作管理員的「結束工作」送的也是 CTRL_CLOSE_EVENT。2026-12-02 的實測（Windows 11 虛擬機，main 41784b3 建置的主控台版）與此不符：在「處理程序」頁對程式那一列按結束工作，沒有確認對話框，程式立即結束、結束碼 1，與 taskkill /F 相同，nrfutil 繼續做完。對整個終端機群組那一列按結束工作沒有測。
  - CTRL_LOGOFF 和 CTRL_SHUTDOWN 只有服務收得到，互動程式在登出或關機時直接被結束，收不到事件。（補註：2026-12-05 在 Windows 11 虛擬機以 GUI 版實測，燒錄中登出與關機時程式都收到了結束要求，記錄檔有「收到 terminated，停止服務」，見 #131。）
- 子行程隔離與暫存檔：
  - nrfutil 透過 `proc_windows.go` 的 `isolateCommand` 以 `CREATE_NEW_PROCESS_GROUP` 加 `CREATE_NO_WINDOW` 啟動，有自己的隱藏主控台，收不到我們主控台的事件。
  - 我們的程式被結束時，nrfutil 不會跟著結束（實測：關主控台後燒錄寫完）。
  - 暫存韌體在 `handleFlash` 建立，靠其中的 `defer` 呼叫 `os.Remove` 刪除。下次啟動時呼叫的 `removeStaleFirmware`（`tempfiles.go`）只刪超過 `staleFirmwareAge`（6 分鐘）的舊檔。
- 瀏覽器：`browser.go` 的 `startAppWindow` 以一般子行程啟動 Chrome。只有 `session.kill()` 會結束它，所以程式被系統硬結束時 app 視窗會留著（推論）。
- 畫面端：燒錄串流中斷時，`web/index.html` 顯示 `networkHint`，並以「本機服務已停止」呼叫 `markOffline`。

### 各結束方式

表中「訊號分支」指 `main()` 的 `select` 收到訊號的那一支；「強制中止」指等待期間收到第二個訊號時中止整棵行程樹的那段；「收尾」指從 `session.kill()` 起的步驟。

| 結束方式 | 程式收到什麼、走哪段 | nrfutil 與目標板 | 暫存韌體 | 瀏覽器 | 結束碼 | 依據 |
|---|---|---|---|---|---|---|
| 關 app 視窗 | `session.done`；忙碌時進 `waitUntilIdle` 等到燒完 | 寫完，結果正常記錄（但畫面已關） | handler 的 defer 刪除 | 已自行結束 | 0 | 程式；macOS 實測。Windows 忙碌時關 app 視窗沒有獨立紀錄 |
| Ctrl+C 一次 | SIGINT，走訊號分支，等待 | 寫完，正常 | 刪除 | 收尾時結束 | 0 | 實測（Windows 與 macOS） |
| Ctrl+C 兩次 | 強制中止整棵行程樹 | 寫到一半 | handler 收尾時刪除 | 結束 | 1 | 實測 |
| Ctrl+Break | Go 也對應成 SIGINT，行為同 Ctrl+C | 同 Ctrl+C | 同 | 同 | 同 | 程式（Go runtime）；未實測 |
| 關閉主控台視窗，閒置 | SIGTERM，走正常收尾 | 無 | 無 | 結束 | 0 | 實測 |
| 關閉主控台視窗，燒錄中 | SIGTERM，進 `waitUntilIdle`，約 5 秒後被系統結束，收尾都沒跑到 | 寫完，但結果與這次計數遺失 | 留下，下次啟動且超過 6 分鐘才清 | 推論為留著，畫面顯示離線 | 不明（被終止） | 實測（寫完、結果遺失、暫存檔留下）。寫完後沒有用 fw-verify 獨立驗證，verify 與 reset 是否走完仍待驗。瀏覽器的部分是推論 |
| 先 Ctrl+C，再關主控台 | 關閉送來的 SIGTERM 被當成第二個訊號，觸發強制中止 | 寫到一半 | 刪除 | 結束 | 1（若在被系統結束前跑完） | 程式推得，未實測，是結論 1 的漏洞（這是 PR 73 之前的行為；PR 73 之後已實測，見 PR5 的 VM 驗證結果） |
| 工作管理員「處理程序」頁對程式那一列的「結束工作」 | 沒有確認對話框，程式立即結束，與 taskkill /F 相同，收尾都沒跑到 | nrfutil 繼續做完，目標是新映像 | 未記錄，推論為留下 | 未記錄 | 1 | 實測（2026-12-02，Windows 11 虛擬機，main 41784b3 建置的主控台版；下次啟動有未確認燒錄的提示）。設計時依文件認為等同關閉主控台，與實測不符。對整個終端機群組那一列按結束工作沒有測 |
| 工作管理員「結束處理程序」（詳細資料頁） | TerminateProcess，任何收尾都沒跑 | 寫完，結果遺失 | 留下 | 留著 | 1 | 推論 |
| taskkill（不帶 /F） | 無效，系統回覆只能強制終止 | 不受影響 | 不受影響 | 不受影響 | 程式繼續跑 | 實測 |
| taskkill /F | TerminateProcess | 寫完，結果遺失 | 留下 | 留著 | 1 | 推論，需 VM 驗證 |
| taskkill /F /T | 依父行程結束整棵樹，包含 Chrome 和 nrfutil 的四層行程 | 寫到一半 | 留下 | 結束 | 1 | 推論。機制與 `killCommandTree` 相同，而那條實測在約 0.1 秒內殺掉整棵樹 |
| 登出或關機 | 互動程式收不到事件，直接被結束 | nrfutil 也是互動行程，推論會被結束，目標可能寫到一半 | 留下 | 被結束 | 不明 | 文件加推論，未實測（補註：2026-12-05 在 Windows 11 虛擬機以 GUI 版實測，程式收到了結束要求，記錄檔有「收到 terminated，停止服務」，見 #131） |

還有兩點：

- 文件缺口：README 的「啟動」第 5 點寫了燒錄中關主控台的後果，但交付給操作員的 `docs/INSTALL-AND-RUN.md` B.2 只有 4 點，缺這一條，也沒有 taskkill 的說明。
- 留著的 app 視窗可能讓下次啟動失敗（推論）：新實例用同一個 profile 目錄啟動 Chrome，Chrome 可能把網址轉交給舊的 app 視窗後立刻結束，新實例因此以為 app 視窗已關而跟著停止。這和 run-02 的 profile 共用問題有關。

## run-04 的選項

| 選項 | 5 秒內做得到什麼 | 對目標板的後果 | 操作員體驗 | 實作量與風險 |
|---|---|---|---|---|
| A. 在時限內走既有收尾（中止後清掉） | 5 秒內能完成的收尾只有中止 nrfutil | 寫到一半，違反最高優先 | 立即得知「需重燒」 | 小。不採用 |
| A'. 在時限內等待但不中止（建議） | 等約 3 秒：燒完了就走正常收尾（結果、計數、刪暫存）；沒燒完就推一則訊息到畫面、留下標記、自行結束 | 寫完 | 當下看到「結果未確認，請重燒」，下次啟動再提醒一次 | 小到中。風險是 3 秒預算在 Windows 10 的 conhost 還沒驗證 |
| B. 阻止或延後關閉 | 做不到：文件寫明逾時就結束。改 `SPI_SETHUNGAPPTIMEOUT` 會影響整台機器，不適當 | 無 | 無 | 不採用 |
| C. 停用主控台的關閉按鈕 | 只對 conhost 有效（`GetSystemMenu`、`EnableMenuItem`）。Windows 11 實測的主控台是 Windows Terminal，`GetConsoleWindow` 拿到的不是看得到的那個視窗，推論無效；工作管理員和 taskkill 也擋不住 | 擋不住的情況仍有 | 不一致 | 不採用 |
| D. 維持現況只補文件 | 無 | 寫完、結果遺失 | 要靠操作員記得 | 小。AC1 本來就要求，但單獨不滿足 AC4 |
| E. 未確認燒錄標記加下次啟動提示 | 燒錄開始時就寫入磁碟，不依賴 5 秒時限 | 不影響 | 任何被硬結束的情況下次啟動都會提醒 | 中。各作業系統各需一小段鎖定程式 |
| F. 第二個 Ctrl+C 才算強制（修結論 1） | 不需要時限 | 移除寫到一半的路徑 | 不變 | 小，最優先 |
| G. GUI 變體（package-01） | 預設交付不再有主控台視窗 | 同 A' | 好 | 見「package-01 的方案」 |

建議：F 加 E 加 A' 加 D，結構上的解法交給 G。

- F 直接對應最高優先，而且不需要 VM 就能測。
- E 處理的是遺失結果。登出、工作管理員、taskkill /F、當機這些在時限內什麼都做不了的情況，只有 E 涵蓋得到，GUI 版也需要它。（補註：登出的部分見結論 4 的補註，2026-12-05 實測修正前不會留下標記，#131 之後失敗保留期內停止時會留下。）
- A' 是 console 版的補強，讓「最後 3 秒內燒完」的情況拿到真正結果，並讓程式自行有序地結束。
- 回應 AC4：程式被截斷的那次燒錄，以「當下畫面訊息、下次啟動的提示、記錄檔」三處告知，處置一律是重燒那一片。重燒執行的步驟和手動重燒相同，可以安全重複。GUI 變體沒有主控台視窗，所以這條路徑在預設交付中消失；但硬結束的路徑仍在，因此 E 不能省。

A' 遇到 SIGTERM 時要不要保留 app 視窗，是一個需要決定的取捨，列在文末「需要決定的事項」。

## package-01 的方案

### 建置

- 在 `Makefile` 新增 `LDFLAGS_GUI`：在既有的 `LDFLAGS` 之外加上 `-H windowsgui` 與 `-X main.subsystem=gui`。用 `-X` 在建置時標記變體，比在執行時用 `GetConsoleWindow` 判斷更確定，也延用現有的版本戳記做法。（實作改為只加 `-H windowsgui`、程式讀自己的 PE 檔頭，見 PR6 的狀態。）
- `dist` 目標同時產出兩個執行檔。

### 檔名與 zip（建議，需要產品負責人決定）

- GUI 版沿用現有檔名 `nrf-factory-windows-amd64.exe`，這樣現場捷徑和雙擊對象不變。
- console 版改名為 `nrf-factory-windows-amd64-console.exe`，兩個放在同一個 zip。
- 需要同步更新：`Makefile` 的 `package`、`release.yml` 的「verify package contents」清單、README、`docs/INSTALL-AND-RUN.md` 的 B.1 與 B.2、`AGENTS.md` 的建置說明。

### 必改：子行程隱藏主控台

- GUI 父行程啟動 console 子行程時，Windows 會幫子行程另開一個看得到的主控台視窗（推論，依 Windows 行為）。以下呼叫目前都沒有 `CREATE_NO_WINDOW`：
  - `firstOutputLine`
  - `testedJLinkVersion`
  - `installedJLinkVersion`（兩處呼叫）
  - `versionFromJLinkExe`（執行 JLink.exe）
- 在 `proc_windows.go` 和 `proc_unix.go` 加 `hideConsole`（Windows 設 `CREATE_NO_WINDOW` 與 `HideWindow`，Unix 不做事），上面幾處都改用它。`rundll32` 和瀏覽器是 GUI 程式，不需要改。

### 主控台輸出改寫到哪裡（兩種變體都寫）

- 記錄檔放在 `os.UserCacheDir()` 下的 `nrf-factory/logs/`，Windows 上就是 `%LocalAppData%\nrf-factory\logs\`；可用 `NRF_FACTORY_STATE_DIR` 覆寫，供測試使用。
- 每次執行一個檔，檔名 `nrf-factory-<日期時間>-<pid>.log`，多個實例同時執行也不會互搶。
- 輪替：啟動時保留最新 20 個，刪除超過 30 天的。
- 內容：網址、工具檢查、專案警告、清除暫存檔的數量、錯誤，以及每次燒錄的開始與結果。
- 實作注意：不能用 `io.MultiWriter`。它遇到第一個寫入失敗就停，GUI 版的 stdout 是無效 handle，會連帶把記錄檔也擋掉。要自己寫一個會忽略個別錯誤的 tee。
- Go 對無效的 std handle 寫入只會回錯誤，不會 panic（依 `os/file_windows.go` 與 `syscall.getStdHandle`）。仍需 VM 驗證才能勾選該條 AC。
- 不建議寫 Windows 事件記錄：要有管理員權限註冊事件來源，操作員也不會去看。

### `-version` 與 `-check`

- 兩種變體都照樣寫到 stdout（用 `>` 導向到檔案時仍拿得到）並寫進記錄檔，結束碼照舊。
- 文件寫明命令列用途請改用 console 版。不做 `AttachConsole`：父 shell 不會等 GUI 程式，輸出會和提示字元交錯。

### GUI 版如何停止

- 關 app 視窗即正常停止。燒錄中有 `beforeunload` 的確認對話框擋一次；確認後程式在背景等到燒完才結束。
- 不提供強制停止。緊急情況用工作管理員結束：nrfutil 會寫完，下次啟動時由標記提示。
- 不做停止用的 API 端點。這種端點會多出一個能結束程式的 API，真要做也必須等 security-01 的存取控制完成。

### 啟動失敗時讓操作員看得到

- 新增 `fatal`（參數為訊息）：寫記錄檔，GUI 版再透過 `syscall.NewLazyDLL` 載入 `user32.dll`、呼叫 `MessageBoxW` 顯示原因，然後以 1 結束。只在 GUI 版載入 user32，維持只用標準函式庫。
- 適用情況：
  - 埠被佔用時的 `log.Fatal`，訊息文字和 run-02 共用。
  - GUI 版找不到 Chromium：直接報錯結束，不退回一般分頁。原因是 `session` 為 nil 時只有訊號能結束 `main()`，GUI 版沒有任何方式停止它。Windows 10 和 11 都內建 Edge，這個情況很少見。
  - app 視窗還沒載入頁面就結束（新增一個在 `handleIndex` 設定的 atomic 旗標），通常是舊的 app 視窗還佔著 profile：提示「請先關閉舊的 nRF Factory 視窗」。
- GUI 版收到 `-no-browser` 仍照做，只寫一行警告到記錄檔，供 CI 的無畫面測試使用。

### 與 run-04 的關係

- 預設交付不再有主控台視窗，「關閉主控台視窗」和 Ctrl+C 兩條路徑消失。
- 工作管理員結束（沒有視窗的 GUI 行程，推論為直接 TerminateProcess）、taskkill /F、登出或關機、當機仍在，由標記涵蓋。（補註：登出或關機見結論 4 的補註，2026-12-05 實測修正前不會留下標記，#131 之後失敗保留期內停止時會留下。）
- A' 的時限路徑只對 console 版有意義，所以它可以延後，F 和 E 不能。

### macOS

- 不做 .app 包裝。macOS 是開發和驗證平台，而且包裝會牽動 package-03 的 Gatekeeper。
- 對應 run-04 的同類問題（推論）：`signal.Notify` 沒有註冊 SIGHUP。從 Finder 雙擊時程式跑在 Terminal 裡，燒錄中關掉 Terminal 視窗會送 SIGHUP，Go 的預設行為是立即結束。nrfutil 在自己的行程群組，推論會繼續寫完，但它的輸出管線就斷了。
- 建議在 Unix 把 SIGHUP 加入「正常停止」的訊號。註冊前先用 `signal.Ignored` 判斷，避免讓 nohup 失效。記錄檔和標記在 macOS 上自動適用。

## PR 切分順序

### PR1 `docs(run): document how to stop the program on Windows`

- 先在 VM 實測 taskkill /F、taskkill /F /T、工作管理員兩種結束方式和 Ctrl+Break，再寫文件。
- 修改：README 的「啟動」一節、`docs/INSTALL-AND-RUN.md` 的 B.2（補上第 5 點，再加一張停止方式表；明寫「不要用 /T」以及登出或關機前要先等燒錄結束）、`docs/TESTING.md` 第三層的表。
- 完成 run-04 的 AC1。
- 狀態（2026-12-02）：`docs/INSTALL-AND-RUN.md` B.2 的「Windows 上各種停止方式」與 `docs/TESTING.md` 第三層的表已寫於 `docs/run/stop-methods` 分支。依據是 2026-12-02 在 Windows 11 VM 的實測（關 app 視窗、一次 Ctrl+C、Ctrl+Break、taskkill /F、taskkill /F /T、Stop-Process），關閉主控台視窗與不帶 /F 的 taskkill 沿用 2026-12-01 的實測。工作管理員「處理程序」頁的「結束工作」與登出或關機沒有實測，文件標為未驗證。README 的「啟動」一節沒有在這個分支更新。上方「各結束方式」表是設計當時的推論，保留原樣；實測結果以 `docs/INSTALL-AND-RUN.md` 為準。

### PR2 `fix(run): only a second Ctrl+C forces a stop`

- 把 `main()` 從等待結束條件到決定結束碼的停止流程抽成 `runStop`，參數為 app、session、server、`interrupts` 與 `terms` 兩個訊號通道及設定，回傳結束碼，由 `main` 呼叫 `os.Exit`。
- 分成兩個訊號通道：`interrupts` 只收 `os.Interrupt`，`terms` 收 SIGTERM（Unix 再加 SIGHUP）。
  - 實際做法（PR 67）：維持單一訊號通道，不拆。拆成兩個通道會讓 Ctrl+C 與其他結束訊號的先後順序遺失，或讓待處理的訊號變多，兩者都會改變現有行為；訊號種類仍可在 `runStop` 內判斷。
- 註：本節的行為規則（等待中只有 Ctrl+C 會強制停止，其他結束訊號只提示一次）在 main 上已是現況；`runStop` 的抽出見 PR 67。
- `waitUntilIdle` 只把 `interrupts` 當成強制。SIGTERM 在等待中不會觸發中止。
- Unix 上的行為變更：連送兩次 SIGTERM 不再強制停止，要寫進 CHANGELOG。
- 測試：
  - `stop_test.go` 補單元測試：先 interrupt 再 term 不會中止；連兩次 interrupt 會中止。這些在 Mac 與 CI 都會跑。
  - `stop_process_unix_test.go` 新增兩項：「SIGINT 送整個群組後再對程式送 SIGTERM，燒錄寫完，結束碼 0」，以及「SIGHUP 時等燒完」。
- VM 驗證：燒錄中先 Ctrl+C 再關主控台，用 fw-verify 確認映像相符。

### PR3 `refactor(run): log to a file and keep tool probes off the console`

- 新增 `logfile.go`：`stateDir`、`openRunLog`、`pruneLogs`、tee writer。
- 修改：`main()` 的 `fmt.Print*` 與 `log.*` 改走 logger；`handleFlash` 記錄燒錄開始與結果；加上 `hideConsole` 並套用到「必改：子行程隱藏主控台」列出的呼叫。
- 測試：
  - 輪替保留數量與天數。
  - 第一個 writer 失敗時 tee 仍寫入其他 writer。
  - windows-test：沿用 `proc_windows_test.go` 的視窗檢查，確認 `hideConsole` 啟動的子行程沒有主控台視窗。
  - 測試以 `NRF_FACTORY_STATE_DIR` 隔離。

### PR4 `feat(run): report an unconfirmed flash on the next start`

- 新增 `inflight.go`，加上各作業系統的鎖定。
- `handleFlash` 在 `beginFlash` 成功後寫入 `inflight/flash-<pid>-<ns>.json`（專案、側別、檔名、時間），整個燒錄期間保持開啟；收到結果並寫進記錄檔後刪除，成功、失敗、逾時、中止都一樣。
- 判斷持有者是否還活著：
  - Windows：Go 開檔不帶 `FILE_SHARE_DELETE`（Go 標準函式庫的 `syscall_windows.go`），所以持有者還在時其他行程刪不掉。
  - Unix：`syscall.Flock` 加 `LOCK_EX` 與 `LOCK_NB`。
- 啟動時掃描這個目錄：持有者已不在的就讀出內容、刪檔、印出並記錄，同時放進 `snapshot.Notices`。畫面比照 `index.html` 中 `projectWarnings` 的呈現方式。
- 標記寫入失敗只記警告，不擋燒錄。
- 測試：
  - 單元測試：同一行程內就能驗證鎖定（`flock` 綁在開檔描述上；Windows 同一行程刪檔也會被拒）。
  - Unix 行程層：燒錄中 SIGKILL 程式，重啟後 `/api/state` 帶有提示。
  - windows-test：輔助子行程持有標記；子行程存活時掃描會略過它，被終止後會回報。
  - Playwright：提示的呈現。
- VM 驗證：燒錄中用工作管理員結束程式，重啟後看到提示；用 fw-verify 確認目標實際狀態。

### PR5 `feat(run): finish on our own before Windows ends a closed console`

- 新增 `termDeadline`（參數為訊號）：`proc_windows.go` 對 SIGTERM 回傳 5 秒與 true，`proc_unix.go` 一律回 false。
- `runStop` 遇到有時限的 SIGTERM 且仍在燒錄時：
  1. 透過新增的 `a.activeStream` 推一則錯誤事件到畫面。
  2. 以 `waitUntilIdle` 等待，不傳訊號通道，時限為 `closeGrace`（3 秒，宣告成 var 方便測試）。
  3. 若已閒置：走正常收尾，`Shutdown` 的時限縮為 1 秒，以 0 結束。
  4. 若仍在燒錄：不中止、不呼叫 `Shutdown`，留下標記，以 1 結束。
- 測試：注入 `termDeadline` 的單元測試，在 Mac 與 CI 都會跑。
- VM 驗證（Windows 11 的 Windows Terminal，以及 Windows 10 或改用 conhost 的環境）：
  - 程式在約 3 到 4 秒時自行結束，fw-verify 相符。
  - 畫面看得到提示訊息。
  - 依文末決策事項 5 的決定確認 app 視窗是否保留；保留的話，再確認重新啟動時的提示正常。
- 狀態：決策事項 5 已決定（保留 app 視窗），已在 PR 73 實作。VM 驗證已在 2026-12-02 進行（Windows 11 虛擬機，main 41784b3 建置的主控台版，內附 nrfutil 與 device 命令 2.19.4，沒有專案設定檔），結果與找到的問題記在本節末尾；找到的問題已在 PR 79 修正，同一天以 main 9e635e5 建置的主控台版在同一台虛擬機重測，結果記在 tickets/run-04-windows-console-close.md 與 docs/INSTALL-AND-RUN.md 的「Windows 上各種停止方式」；仍未驗證：等待重試時關閉、畫面不再多出「燒錄結果不明」、Windows 10。實作與上面的差異：
  - 畫面的錯誤事件改在 `closeGrace` 用完、確定等不到結果時才推，這樣在時限內燒完的那一筆得到真正的結果（送到畫面與記錄檔、刪除標記；補註：#131 之後，執行過寫入命令而失敗的結果不刪除標記，因為停止已經開始，標記留到下次啟動，見結論 4 的補註），不會先出現「結果未確認」；之後照正常收尾關閉 app 視窗。事件串流以先送到的最後事件為準，handler 的結果與這則事件不會同時出現在畫面。
  - 先按過一次 Ctrl+C、正在等待時收到有時限的 SIGTERM，同樣從收到那一刻起進入這個流程；`waitUntilIdle` 會把「收到有時限的訊號」回報給 `runStop`。
  - 時間用完時除了不中止、不呼叫 `Shutdown`，也不結束瀏覽器、不刪暫存韌體與上傳的 nrfutil 所在的目錄，因為 nrfutil 可能還在讀。
  - `termDeadline` 只回報有沒有系統時限（布林），5 秒的系統時限另以具名常數記錄；它透過 `runStop` 的時限設定注入，`main` 傳入各平台的實作。
  - 時間用完時忙碌的不是燒錄（安裝 device 命令、偵測、上傳工具）：沒有畫面串流可推，主控台印「作業尚未完成，程式先行結束」，結束碼 1。
  - 已知限制：推送最後事件時若瀏覽器端卡住、連線緩衝已滿，`runStop` 會卡在寫入，最後由系統在時限到時結束，退化成 1.2.0 的行為。
- VM 驗證結果（2026-12-02）：
  - 寫入已開始時關閉主控台 3 次（Windows Terminal 2 次、conhost 1 次）：關閉後 3.03 到 3.07 秒自行結束、結束碼 1，主控台與記錄檔最後兩行是那兩句訊息、記錄檔完整；nrfutil 在輸出管道斷掉後繼續，關閉後約 9.6 到 10 秒結束、結束碼 0，獨立驗證是新映像。
  - 先按一次 Ctrl+C 再關：3.07 秒結束、結束碼 1，同樣兩行，新映像，下次啟動有提示。
  - 剩餘時間短於 3 秒時關閉 2 次：1.09 與 1.30 秒後結束、結束碼 0，畫面最後是燒錄成功，記錄檔有結果行，沒有留下標記與暫存韌體，重啟沒有提示。
  - 在 app 視窗內發起燒錄後關閉：3.35 秒後結束，app 視窗保留並顯示本機服務已停止，瀏覽器行程還在；舊視窗沒關就重啟時約 0.5 秒後以結束碼 1 拒絕啟動；關掉舊視窗後重啟，主控台、記錄檔與畫面都有正確的提示，再重啟不再出現。
- VM 驗證找到的問題與修正（PR 79；修正後的重測見本節開頭的狀態）：
  - 送出燒錄後約 0.1 秒內關閉（2 次都重現）：收到結束要求之後 112 到 126 毫秒寫入用的 nrfutil 才被建立，目標被寫成新映像，與「寫入還沒開始的不會再開始」相反。
  - 停在等待 J-Link 重新列舉時關閉：沒有寫入、3.11 秒後以結束碼 1 結束、目標維持原狀，卻報結果未確認並留下標記，下次啟動多一次重燒提示。
  - 自行收尾時頁面收到最後結果之後連線被重置，又多一行「燒錄結果不明」。
  - 修正：收到有時限的結束要求時，`runStop` 在印出「收到…，停止服務」之前就設定「不再開始新的寫入」（量到的間隔只有 112 到 126 毫秒）。`program` 只在這一筆還沒執行過任何 `device program`（兩種抹除方式的第一個、也是唯一改動目標的命令）時檢查它：啟動 `device program` 之前，以及在那之前等待 J-Link 重新列舉的期間，已設定就不啟動寫入，回傳專用錯誤。handler 把它當成一般失敗送出「程式即將被系統結束，這一筆沒有開始寫入，目標沒有被改動；請重新啟動程式後再燒錄」、寫記錄檔、釋放標記，`runStop` 在寬限期內看到作業結束，照正常收尾以結束碼 0 結束；這個結果在畫面上可能看不到（app 視窗隨即關閉），只留在記錄檔，這一片沒有被寫入、計數沒有增加。正在執行的唯讀列舉不被中止，列舉在寬限期內結束才會在下一個檢查點停下；列舉本身拖過寬限期時仍是結果未確認。一旦執行過一次 `device program`（不論怎麼失敗，包括 probe 開啟失敗），之後的重試等待、等 J-Link 與再次啟動 `device program` 都照原本的行為繼續、不檢查這個狀態，來不及完成就是結果未確認並保留標記：無法確定失敗的那次寫入嘗試沒有動到目標。頁面在收到最後結果之後的讀取錯誤不再追加「燒錄結果不明」。

### PR6 `feat(package): build a Windows GUI variant`

- 修改：`Makefile`、`release.yml`、`ci.yml`。
- 新增 GUI 版的變體判斷（原計畫為 `-X main.subsystem`，實作改讀 PE 檔頭，見下方狀態）、`dialog_windows.go`（`MessageBoxW`）、`dialog_unix.go`（不做事）、`fatal()`、「頁面從未被載入」的偵測、GUI 版找不到 Chromium 的處理。
- 文件：README、`docs/INSTALL-AND-RUN.md`、`AGENTS.md`、`docs/TESTING.md`、CHANGELOG。
- 測試：
  - 用 `debug/pe` 檢查 PE subsystem：GUI 版為 2、console 版為 3。在 CI 的 `make dist` 之後執行，避免旗標在測試和 Makefile 各寫一份而漂移。
  - windows-test 煙霧測試：以 `-no-browser` 執行 GUI 版，從記錄檔讀出網址，`/api/state` 回 200，最後結束它。
  - `fatal` 以注入的對話框函式做單元測試。不要在 CI 觸發真的對話框，可能卡住 runner。
  - 選做：CI 用 `GenerateConsoleCtrlEvent` 送 CTRL_BREAK。runner 可能沒有主控台（既有測試已有無主控台的分支），不列入必要。CTRL_CLOSE 無法合成，只能在第三層測。
- VM 或實機驗證：
  - 雙擊後沒有終端機視窗。
  - 啟動時高頻列舉可見視窗，沒有黑窗閃出。
  - 關 app 視窗後行程結束。
  - 燒錄中關 app 視窗會等燒完，記錄檔有結果。
  - 埠被佔用時跳出對話框。
  - 留著舊 app 視窗時重新啟動會跳出提示。
  - 沒有主控台時不 panic。
  - 在一般操作員帳號下測。
- 狀態（2026-12-02）：已合併於 PR 75，VM 驗證尚未進行。實作與上面的差異：
  - PE subsystem 的檢查是 `tools/pesubsystem` 小工具，由 `make check-subsystem` 執行。這個目標不依賴 `dist`、不自己建置，檢查 `dist/` 裡現有的執行檔：CI 的 build-test 在 `make dist` 之後跑，Release workflow 在 `make package` 之後、上傳之前跑，各只多一次檢查、不多建置。
  - `fatal` 的參數多了結束碼：監聽位址不合法的兩處維持原本的結束碼 2，其他啟動失敗為 1。原本的 `log.Fatal` 改走 `fatal`，訊息文字相同，但 stderr 上不再有 log 套件加的日期前綴（記錄檔照常有時間）。
  - `-check` 失敗的結束與 `runStop` 回傳的結束碼不走 `fatal`，不跳對話框，避免以腳本執行 GUI 版時卡住。
  - 「頁面從未被載入」的判斷只在 app 視窗自己結束時成立（瀏覽器行程不是被程式結束的），在 `runStop` 正常收尾之後才跳對話框。啟動時的設定檔使用中檢查與開 app 視窗之間隔著監聽與工具檢查，兩次快速雙擊都可能通過檢查，所以推論這個判斷仍有作用；這是讀碼推得，尚未在 VM 驗證。限制：舊的瀏覽器行程接手新網址時，可能在新程式關閉監聽前就載入頁面，這時旗標已設、不跳對話框，舊瀏覽器留下一個連不上的視窗。
  - GUI 版 app 視窗啟動失敗時，找不到瀏覽器以「找不到 Chrome 或 Edge，無法開啟 nRF Factory 視窗」結束；無法建立設定檔目錄或瀏覽器行程無法啟動以「無法開啟 nRF Factory 視窗：」加上原因結束，原因是既有錯誤的文字經記錄檔用的安全化處理，對話框與記錄檔同文。
  - 掃描未確認燒錄標記之後才發生的致命錯誤（找不到瀏覽器、無法開啟視窗、頁面從未載入），GUI 版的對話框在訊息後面附上這次掃描到的提示，每則一行，因為標記在掃描時已刪除；stderr 與記錄檔只寫訊息本身（提示已在啟動時寫過）。標記與掃描的邏輯不變。
  - 命令列參數改以 `flag.ContinueOnError` 自行處理：主控台版與 macOS 的輸出與結束碼不變（`-h` 為 0、其他錯誤為 2，錯誤與用法說明寫到 stderr），GUI 版在解析錯誤時另以對話框顯示那一行錯誤與「命令列用途請改用主控台版」，`-h` 不跳對話框。解析在建立記錄檔之前，所以這個錯誤不進記錄檔。
  - GUI 版啟動時的停止方式提示改為「關閉 nRF Factory 視窗即可停止」；GUI 版加 `-no-browser` 時不寫 Ctrl+C 的提示。訊號處理流程裡的文字不變。
  - 記錄檔建立失敗時 GUI 版沒有任何提示，不處理（app 視窗照常開啟），只寫在文件。
  - windows-test 的煙霧測試只以 `-H windowsgui` 建置 GUI 版，檢查 PE subsystem 與記錄檔裡 GUI 版的 `-no-browser` 警告，並以「行程不在測試的主控台上」作為沒有主控台視窗的代理檢查（拿不到主控台行程清單時只在測試記錄註明）；看得到的視窗仍屬第三層。
  - 變體判斷改為只有一個事實來源，不用上面「建置」一節的 `-X main.subsystem=gui`：`LDFLAGS_GUI` 只加 `-H windowsgui`，程式在 Windows 上讀自己執行檔（`os.Executable`）PE 檔頭的 subsystem，2 為 GUI 版，讀不到時當主控台版；其他平台一律不是 GUI 版。讀檔頭的函式放在 `internal/pesubsystem`，`tools/pesubsystem` 與程式共用，`make check-subsystem` 檢查的欄位就是程式據以判斷的欄位。
  - 對話框加上 MB_TOPMOST。stderr 被導向到檔案或管線（GetFileType 為 DISK 或 PIPE；主控台 handle 與 NUL 都是 CHAR，不算導向，所以互動命令列與只導向 stdout 時仍跳對話框）或行程在 session 0 時不跳對話框，訊息照樣寫到 stderr 與記錄檔；接管當機輸出用同一個判斷。已知限制：讀自己的 PE 檔頭失敗時退回主控台版的行為（不跳對話框、找不到瀏覽器時退回一般分頁），不另外處理。附在對話框的未確認燒錄提示最多 5 則，超過時加一行「另有 N 則，詳見記錄檔」。
  - 用法衝突（例如 `-set-nrfutil` 與 `-check` 併用）與 `-set-nrfutil`、`-unset-nrfutil` 失敗時，GUI 版另以對話框顯示那一行錯誤與「命令列用途請改用主控台版」；輸出與結束碼不變，成功時不跳對話框。`-check` 失敗仍不跳對話框。GUI 版加 `-h` 時不跳對話框，用法說明寫到無效的 stderr，看不到。
  - GUI 版在原本的 stderr 沒有被導向到檔案或管線時，建立記錄檔後以 SetStdHandle 把系統的標準錯誤指到記錄檔，讓 Go runtime 的 panic 輸出留在記錄檔；`os.Stderr` 不變，一般輸出不會重複寫入。失敗時不處理，屬盡力而為，列在 TESTING 第三層待驗。
  - 已知限制：GUI 版因伺服器錯誤而結束時，或兩次快速啟動讓舊的 app 視窗接手新網址時，未確認燒錄的提示只留在記錄檔。

### 可選 PR7

如果 PR2 沒有一併處理 macOS 的 SIGHUP，就單獨補。

### 關單條件

- run-04：PR1、PR2、PR4、PR5 合併，並記錄決策之後。
- package-01：PR6 合併且 VM 驗證完成之後。
- 兩張單都在 v1.3.0 milestone，請從 main 開分支，不要從 `chore-release-v1.1.0` 開。

## 實作的關鍵檔案

設計者列出的關鍵檔案：

- `cmd/nrf-factory/main.go`
- `cmd/nrf-factory/proc_windows.go`
- `cmd/nrf-factory/browser.go`
- `Makefile`
- `docs/INSTALL-AND-RUN.md`

## 不值得做的部分

- 停用主控台的關閉按鈕。
- 修改 HungAppTimeout。
- 嘗試延後或擋下關閉。
- `FreeConsole` 或自我重新啟動之類的技巧。
- 用隱藏視窗配合 `ShutdownBlockReasonCreate` 阻擋關機。
- 寫入 Windows 事件記錄。
- 用 `AttachConsole` 讓 GUI 版輸出 `-version`。
- macOS 的 .app 包裝。
- 在 CI 合成 CTRL_CLOSE。

## 需要決定的事項

產品負責人 2026-12-02 已決定以下第 1 到 8 點全部採建議。

1. 產線預設交付哪個變體：建議 GUI 版當作預設雙擊對象，console 版放在同一個 zip 供除錯與 `-check` 使用。狀態：已決定，GUI 版當預設；已合併於 PR 75（PR6），VM 驗證尚未進行。
2. 檔名：建議 GUI 版沿用現有檔名，console 版加 `-console`；另一個選項是 GUI 版另取新檔名。狀態：已決定，GUI 版沿用現有檔名、console 版加 `-console`；已合併於 PR 75（PR6），VM 驗證尚未進行。
3. GUI 版的強制停止：建議不提供。替代選項有畫面上的停止按鈕（必須等 security-01 完成）或系統匣圖示（工作量大）。狀態：已決定，GUI 版不提供強制停止；已合併於 PR 75（PR6），VM 驗證尚未進行。
4. 燒錄被截斷後如何處置：建議只提示「請重燒」，不擋操作。另一個選項是在操作員確認提示之前不允許燒錄。狀態：已決定，只提示不擋操作；實作於 PR 71（未確認燒錄的標記與下次啟動的提示）。
5. A' 遇到 SIGTERM 時要不要保留 app 視窗：
   - 保留：提示當下就看得到，但重新啟動時可能遇到舊視窗佔用 profile 的問題，需要 PR6 的偵測。
   - 關閉：沒有殘留視窗，提示要等下次啟動才看得到。
   - 設計者的建議是保留，以結果不遺失為優先。
   - 狀態：已決定（產品負責人 2026-12-02），照建議保留 app 視窗；已在 PR 73 實作（PR5）。
6. 記錄檔的位置與保留期：建議 `%LocalAppData%\nrf-factory\logs`，保留 20 次執行或 30 天。狀態：已決定，位置照建議；保留規則實作為 30 天，另加數量上限防止資料夾無限長大，實作於 PR 70。
7. 計數要不要跨次保存：建議維持只存在記憶體，記錄檔已足以追查；要保存請另開 ticket。狀態：已決定，計數只存在記憶體，維持現況。
8. 登出或關機：建議只在文件寫明燒錄中不得登出或關機，不實作阻擋關機。狀態：已決定，只寫文件、不實作阻擋關機。
