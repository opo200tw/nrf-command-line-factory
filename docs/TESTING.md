# 測試與驗證分層

這份文件把 nRF Factory 的測試與驗證項目分成三層，用來在動手前判斷某項確認需不需要開 Windows VM。判斷原則：只檢查程式邏輯、編譯結果或網頁畫面的，在 Mac 上做；需要真的 Windows 核心與 Win32 行為、但不需要桌面或裝置的，交給 CI 的 Windows runner；需要互動桌面 session、真的主控台視窗、USB 裝置或安裝流程的，才需要本機 VM 或實機。

## 總表

| 項目 | 怎麼跑（指令或做法） | 哪一層 | 為什麼屬於這一層 |
|------|----------------------|--------|------------------|
| 格式檢查 | `gofmt -l .` 沒有輸出即通過；`make fmt` 會直接改寫 | 1 Mac | 純原始碼檢查，與作業系統無關 |
| go vet（本機平台） | `go vet ./...` 或 `make vet` | 1 Mac | 靜態檢查，只看 macOS 會編進來的檔案 |
| go vet（Windows 目標） | `GOOS=windows GOARCH=amd64 go vet ./...` | 1 Mac | 交叉檢查只在 Windows 編譯的檔案（build tag 為 windows 者），不需要執行 |
| go 單元與 handler 測試 | `go test ./...` 或 `make test`；加 `-short` 跳過要建置並執行真執行檔的測試；加 `-race` 開啟競態偵測 | 1 Mac | 硬體與 nrfutil 都以假物件取代，不碰 probe |
| 主控台 Ctrl+C 的行程層測試（Unix 版） | 包含在 `go test ./...` 內，不加 `-short` 才會跑 | 1 Mac | 以假的 nrfutil 腳本重現「對整個前景行程群組送 SIGINT」，只在非 Windows 編譯 |
| 以假 nrfutil 做的行程層整合 | 建置真的執行檔，把 nrfutil 換成假腳本，再對程式送訊號或打 API：一次與兩次 Ctrl+C、啟動時清除殘留暫存韌體、列舉不到 J-Link 時的等待與逾時、專案計數的 API 與畫面整合 | 1 Mac | 驗的是程式自己的流程，不需要 probe；真 nrfutil 的行程層數與訊號行為屬第三層 |
| `-check` 的 J-Link 連線一步（假 nrfutil） | 包含在 `go test ./...` 內：check_test.go 以假的 runner 涵蓋可連線、無法連線的兩種措辭與序號消失、逾時、目標沒有回應、無法啟動與沒見過的訊息（連線檢查失敗）各自的輸出行與結果，零顆、多顆 J-Link 與 nrfutil 未就緒時不執行 device-info，傳給 nrfutil 的序號正確，另有判斷函式的表格測試；startup_process_unix_test.go 以假 nrfutil 腳本跑真執行檔比對完整輸出與結束碼；pin_process_unix_test.go 確認正常啟動不執行 device-info。略過連線：check_test.go 涵蓋持有中的標記與夠新的殘留標記時不執行 device-info、印出略過那一行且結束碼不變，過期的殘留標記、已完成的標記與資料夾不存在時照常連線，檢查前後標記的檔名與內容不變、持有者之後仍能刪除、下次啟動的掃描仍對殘留標記提示；inflight_test.go 以表格測試判定函式的時間門檻、已完成內容與檔名過濾；inflight_process_unix_test.go 讓一個實例以假 nrfutil 停在寫入中，以同一個狀態目錄執行 `-check`，確認有略過（主控台與記錄檔都有那一行）、假 nrfutil 沒有收到 device-info、標記沒被動到，燒錄結束後再執行一次會連線；假燒錄只是等待，不碰 J-Link，所以「燒錄不受影響」要靠實機確認（第三層）；inflight_windows_test.go（只在 Windows 編譯，CI 跑）確認判定之後持有者仍能改寫與刪除開著的標記 | 1 Mac | 判斷只依 nrfutil 的結束狀態與輸出文字，不需要 probe；真 nrfutil 的實際措辭屬第三層 |
| 交叉編譯與打包 | `make dist`；`make package` 另產生 zip 與 SHA256SUMS | 1 Mac | 純 Go、不用 cgo，可在 Mac 產出 windows/amd64 執行檔 |
| Windows 執行檔的 PE subsystem | `make dist` 或 `make package` 之後跑 `make check-subsystem`（不自己建置，以 debug/pe 檢查 dist 裡的 GUI 版為 2 Windows GUI、主控台版為 3 Windows CUI）；CI 的 build-test 與 Release workflow 也跑 | 1 Mac | 只讀建置產物的檔頭，不需要執行；旗標只寫在 Makefile 一處，程式執行時讀的也是同一個欄位 |
| 網頁 UI 功能測試（Playwright） | 首次 `npm ci` 與 `npx playwright install chromium`（CI 的 ui-test 與 Release workflow 改用 `npx playwright install --only-shell chromium`，不另裝 Linux 系統相依，理由寫在 .github/workflows/ci.yml 的註解），之後 `npx playwright test` 或 `npm test` | 1 Mac | 測試攔截所有 API 請求，不需要 nrfutil、J-Link 或 Windows |
| 要送進 VM 的 PowerShell 指令預檢 | 在 Mac 的 pwsh 剖析或執行同一段文字；用 pwsh 解開 `-EncodedCommand` 的字串確認內容 | 1 Mac | 只檢查語法、引用與編碼，不能取代 Windows 上的執行結果 |
| Windows 上的 go vet 與整套 go 測試 | CI 的 `windows-test` job，在 GitHub 代管的 Windows runner 跑 `go vet ./...` 與 `go test ./...` | 2 CI | 需要真的 Windows 核心，但不需要桌面 session 或裝置 |
| Windows 行程樹處理 | 同上，包含在 `windows-test` 內 | 2 CI | 只在 Windows 編譯的測試：取消與逾時時結束整棵行程樹、以隱藏 console 啟動時輸出管線仍正常 |
| GUI 版的無畫面煙霧測試 | 同上，包含在 `windows-test` 內，加 `-short` 跳過：測試內只以 `-H windowsgui` 建置 GUI 版並檢查 PE subsystem 為 GUI，以 `-no-browser`、隨機埠與隔離的狀態目錄啟動，記錄檔有 GUI 版的 `-no-browser` 警告（表示程式從自己的檔頭判斷為 GUI 版），從記錄檔讀出網址，`/api/state` 回 200，最後結束行程；拿得到主控台行程清單時另檢查行程不在測試的主控台上，拿不到時在測試記錄註明沒有比對。測試行程的標準輸出入接在空裝置上，所以這個測試會走到接管當機輸出的呼叫，但不會觸發也不驗證對話框 | 2 CI | 驗 GUI 版在沒有主控台時能啟動與服務；看不到的視窗與對話框屬第三層，CI 不觸發真的對話框 |
| 致命錯誤出口與 GUI 版的瀏覽器處理 | 包含在 `go test ./...` 內：以注入的對話框函式檢查兩種變體（GUI 版顯示對話框、主控台版不顯示，訊息都進記錄檔；GUI 版的對話框附上啟動時掃描到的未確認燒錄提示，最多 5 則）、輸出被導向或在 session 0 時不跳對話框的判斷、GUI 版找不到瀏覽器與無法開啟 app 視窗時的訊息、命令列參數錯誤與用法衝突的結束碼與對話框、啟動時停止方式的提示行與 `-no-browser` 的警告、app 視窗在載入頁面前結束的判斷，以及開視窗到停止這一段（以假的視窗工作階段檢查舊視窗訊息與提示的傳遞）；另以建置的主控台版執行檔比對 `-h` 與未知參數的結束碼與 stderr 開頭（只在 Unix 執行） | 1 Mac | 對話框與結束都可注入，不需要 Windows |
| 燒錄中關閉主控台視窗後的自行收尾（只適用主控台版） | 接 J-Link 在 VM 的互動 session 燒錄中關閉主控台視窗（也做一次先按一次 Ctrl+C 再關）：程式約 3 到 4 秒自行結束，不是被系統在約 5 秒時結束；在剩餘時間短於約 3 秒時關閉，得到真正的結果、記錄檔有結果、下次啟動不提示；在寫入已開始、剩餘時間長於約 3 秒時關閉，畫面顯示「程式即將被系統結束，這一筆燒錄的結果未確認：nrfutil 可能仍在寫入，請重新啟動程式後重新燒錄這一片確認」、app 視窗保留、主控台與記錄檔有對應兩行、結束碼 1，nrfutil 仍寫完並以 nrfutil 獨立驗證映像相符；在還沒執行過寫入命令時（還在列舉 J-Link，或正在等待 J-Link 重新列舉）關閉，確認不會開始寫入、記錄檔的結果行是「這一筆沒有開始寫入，目標沒有被改動」的失敗結果（畫面上可能看不到）、app 視窗隨正常停止關閉、結束碼 0、目標維持原狀、計數沒有增加、下次啟動不提示；在 J-Link 尚未就緒、正在等待後重試時關閉，確認重試照舊繼續，來不及完成就是結果未確認、保留提示；寫入已開始而自行收尾時，畫面在結果未確認那一則之後不再多出「燒錄結果不明」；關掉留下的 app 視窗後重新啟動，出現未確認燒錄的提示。Windows 10 或以 conhost 為主控台主機的環境各做一次。已實測（2026-12-02，Windows 11 虛擬機，1.3.0 開發版的主控台版）：寫入已開始時關閉（Windows Terminal 2 次、conhost 1 次）、先按一次 Ctrl+C 再關、剩餘時間短於 3 秒時關閉、在 app 視窗內發起燒錄後關閉與之後的重啟提示，結果見 docs/INSTALL-AND-RUN.md 的「Windows 上各種停止方式」。這一輪也發現寫入開始前關閉時寫入仍會開始、停在等待 J-Link 重新列舉時關閉會誤報結果未確認，已修正；另外自行收尾後畫面多一行「燒錄結果不明」，也已修正。修正後重測（2026-12-02，Windows 11 虛擬機，main 9e635e5 建置的主控台版，內附 nrfutil）：送出燒錄後約 0.1 秒內關閉、請求已被接受的 5 次（關閉落在送出後 93 到 187 毫秒）都沒有啟動寫入命令，關閉後 0.15 到 0.28 秒結束、結束碼 0、結果是「沒有開始寫入」那一句，計數沒有增加、標記資料夾是空的、25 秒後驗證目標仍是原本的內容、下次啟動沒有提示；沒有 J-Link、在等重新列舉時關閉 2 次，22 與 123 毫秒後結束、結束碼 0、同一句結果、沒有留下標記與提示；對照組寫入已開始後關閉 1 次，3.12 秒後結束碼 1，nrfutil 關閉後 9.8 秒寫完、驗證為新映像，下次啟動有提示；回歸的一次 Ctrl+C 等燒完（結束碼 0）、連按兩次強制停止（結束碼 1），約 11 秒後重燒成功。macOS 回歸（同一版）：一般燒錄成功且驗證相符，一次 Ctrl+C 9.7 秒後結束碼 0、那筆成功，連按兩次 0.4 秒強制停止、結束碼 1、目標只寫入一部分、重燒後正常；macOS 沒有系統時限的結束方式，這項的主要行為只在 Windows 驗得到。還沒做的：畫面在收到最後結果後不再多出那一行（要看 app 視窗；自動測試有涵蓋）、正在等待後重試時關閉，以及 Windows 10 | 3 VM 或實機 | 主控台關閉事件無法在 CI 合成，系統時限、主控台主機與真 nrfutil 在管道斷掉後的行為都只有真的 Windows 與 J-Link 看得到；單元測試只以注入的時限判斷涵蓋程式流程 |
| 主控台 Ctrl+C、關閉主控台視窗與其他停止方式 | 在 VM 的互動 session 啟動程式，於主控台按 Ctrl+C、或關閉主控台視窗，閒置與燒錄中各做一次；燒錄中另以其他方式停止，事後以 nrfutil 驗證目標。燒錄中已實測的有關 app 視窗、一次與兩次 Ctrl+C、Ctrl+Break、關閉主控台視窗、taskkill /F、taskkill /F /T、Stop-Process、工作管理員「處理程序」頁對程式那一列的「結束工作」，以及這些方式之後下次啟動時「上次有一筆燒錄沒有得到結果」的提示（2026-12-02，都用主控台版；GUI 版的停止方式見下方「Windows GUI 版」一列，尚未實機驗證）；不帶 /F 的 taskkill 只實測過無效；未驗證的有登出或關機、對整個終端機群組那一列按結束工作，以及 Windows 10。結果見 docs/INSTALL-AND-RUN.md 的「Windows 上各種停止方式」 | 3 VM 或實機 | 需要真的主控台視窗；自動測試中 Ctrl+C 的行程層測試只在 Unix 編譯 |
| app 視窗開啟與關閉的生命週期 | 在 VM 的互動 session 雙擊執行檔，確認瀏覽器以 app 模式開啟，關閉 app 視窗後程式結束；畫面以 `prlctl capture` 取得 | 3 VM 或實機 | 需要互動桌面 session 與真的瀏覽器；`prlctl exec` 起的 GUI 落在看不到的 session 0 |
| Windows GUI 版（`nrf-factory-windows-amd64.exe`） | 在 VM 的互動 session 以一般操作員帳號（非系統管理員）執行：雙擊後沒有終端機視窗；啟動時高頻列舉可見視窗，沒有黑窗閃出；關 app 視窗後行程結束；燒錄中關 app 視窗會等燒完才結束，記錄檔有這一筆的結果；先以其他程式佔住固定埠再以 `-addr` 指定該埠啟動，跳出埠被佔用的對話框；留著舊的 app 視窗時再啟動，跳出「nRF Factory 已經在執行」或「請先關閉舊的 nRF Factory 視窗後再啟動」的對話框，並觀察已知限制：舊的瀏覽器行程若在新程式關閉監聽前就載入了新網址，不會跳對話框，舊瀏覽器留下一個連不上的視窗，記下實際出現的是哪一種；捷徑帶錯參數、用法衝突或 `-set-nrfutil` 失敗時跳出含「命令列用途請改用主控台版」的對話框，對話框在最上層；從互動的 cmd、PowerShell 與雙擊批次檔各執行一次帶錯誤參數的 GUI 版，三種都要跳出對話框（主控台 handle 不算導向）；以 `2>` 把錯誤輸出導向檔案執行同樣的錯誤時不跳對話框；沒有主控台時不 panic，記錄檔內容完整；盡力而為：GUI 版若 panic，panic 訊息寫進記錄檔（程式在建立記錄檔後把系統的標準錯誤導到記錄檔，失敗時不處理） | 3 VM 或實機 | 需要互動桌面、真的瀏覽器與對話框；CI 的煙霧測試只涵蓋 `-no-browser` 的服務路徑 |
| 雙擊啟動的視窗表現與 SmartScreen | 從檔案總管雙擊；分別測試經共享資料夾複製、檔案總管解壓、`Expand-Archive` 解壓的檔案 | 3 VM 或實機 | 牽涉 Mark-of-the-Web、SmartScreen 與主控台主機，只有真的桌面看得到 |
| Windows 上的工具偵測 | 在 VM 安裝 nrfutil（含 `nrfutil install device`）與 J-Link 後啟動程式，看狀態是否就緒 | 3 VM 或實機 | 需要真的安裝流程與 Windows 版工具 |
| Windows 上的實機燒錄 | 把 J-Link 切進 VM 後偵測、燒 L、燒 R、清除計數，並以 nrfutil 獨立驗證映像；強制停止與恢復也在這裡做 | 3 VM 或實機 | 需要 USB 裝置與 J-Link 驅動 |
| 真 nrfutil 與 probe 的行為（任一作業系統） | 接上 J-Link 與目標板實際燒錄：強制停止後 probe 重新列舉的空窗、以 nrfutil 獨立驗證映像、probe 被其他程式佔用時的錯誤 | 3 VM 或實機 | 假 nrfutil 重現不了真工具的多層行程、訊號行為與 probe 的 USB 行為 |
| `-check` 的 J-Link 連線一步（實機） | 恰好接一顆 J-Link，分別在接板子並上電、不接板子、接板子但沒上電、J-Link 被其他程式佔用（或切進 VM）、燒錄強制停止後立即執行 `-check`、另一個 nRF Factory 實例燒錄中執行 `-check`，各看一次輸出與結束碼：預期依序是「可連線，目標有回應」、兩次「目標沒有回應」的 `[INFO]`、「列得到但無法連線」的 `[FAIL]`、強制停止後立即檢查照實記錄、另一個實例燒錄中為略過連線的 `[INFO]` 且那筆燒錄不受影響；接板子時另確認目標沒有被重置或停住。要記下的：沒接板子、板子沒上電、J-Link 被其他程式或虛擬機佔用時，各自落在哪一類（若落在「連線檢查失敗」，記下那一行的訊息）與耗時；Windows 上「無法連線」與「找不到序號」時 nrfutil 的實際措辭。macOS 與 Windows 各做一次。已實測（2026-12-02，macOS，nrfutil-device 2.19.1）：板子接著且有電時 0.66 秒通過，之後重置原因暫存器仍為 0、目標未停住；J-Link 列得到但連不上（USB 埠斷電）時 0.66 秒判定無法連線；燒錄中以兩次 Ctrl+C 強制停止、程式結束後立刻執行，約 4.8 秒後判定無法連線，約 7 秒、12 秒、17 秒後再執行都通過（0.62 到 0.80 秒），2 輪結果相同；修正前另一個實例燒錄中執行 `-check`，3 次都約 10.6 秒後連線逾時、那筆燒錄失敗（目標兩次寫到一半，重燒即恢復），J-Link 被另一個行程使用時也可能約 14 秒後落在「目標沒有回應」。`-check` 只確認連得上、目標有回應，不檢查目標內容：強制停止後目標是寫到一半的映像時 `-check` 仍會通過。同一版（main a62f7cc，加上略過之前）在 Windows 11 虛擬機以主控台版實測：板子接著時 2 次都是「可連線，目標有回應」（1.02 與 1.11 秒），前後目標沒有被重置或停住；完全沒有 J-Link 時 0.58 秒印「找不到 J-Link」，沒有連線那一行；另一個只是開著、沒有在寫入的 J-Link 軟體佔用探針時仍通過（2 次）；「列得到但連不上」在虛擬機上做不出來。加上略過之後（main ae7ef0a，兩個實例用同一個狀態目錄）：macOS 上另一個實例燒錄中執行 6 次，每次都印略過那一行、結束碼 0、0.50 到 0.58 秒，那 6 筆燒錄都成功（12.61 到 12.77 秒，與平常相同）、驗證相符、標記資料夾是空的，略過之前的列舉與版本查詢沒有影響燒錄，燒錄結束後立刻檢查 5 次都通過（0.60 到 0.76 秒）；燒錄中把程式硬結束後立刻檢查與等 nrfutil 寫完再檢查都略過，正常啟動一次（出現未確認燒錄的提示）之後不再略過、通過；修正後「列得到但無法連線」的措辭實際看到一次（結束碼 1）。Windows 11 虛擬機（主控台版）上燒錄中執行 3 次都略過、結束碼 0（0.69 到 2.0 秒），三筆燒錄都成功（13.5 到 14.2 秒）、驗證相符，燒錄結束後立刻檢查 3 次都通過（0.85 到 1.19 秒），標記資料夾是空的、正常重啟沒有多餘的提示；燒錄中強制結束程式後約 0.9 秒檢查為略過，nrfutil 9.7 秒後做完之後仍略過，正常啟動一次出現提示之後不再略過、通過。未驗證：經 `-check` 的不接板子、板子沒上電，修正後「連線逾時」與「目標沒有回應」兩句的實際輸出，Windows 上的「列得到但無法連線」，Windows 10 與原生 x64 的 Windows | 3 VM 或實機 | nrfutil 對各種狀況的實際措辭、耗時與對目標的影響只有真的 J-Link 與目標板看得到 |
| 專案設定檔對真實韌體與目標板的結果（任一作業系統） | 用 `-projects` 指向放了專案設定檔的資料夾後啟動：`erase` 為 `all` 的專案實際燒錄，確認燒錄軌跡在 J-Link 那一行之後出現一次「整片抹除…」、單一步驟燒錄成功；`erase` 為 `all` 的專案在寫入途中強制停止後重燒，至少重複 20 次並記錄失敗率，中止的時間點要涵蓋抹除階段與寫入階段（基準與 1.1.0 流程的失敗率見 docs/PROJECT-PROFILES.md 的「實測：recover 等級的抹除」與「實測：寫入被中止之後的整片抹除」）；開機區受保護的板子在 `ranges` 下出現受保護區的提示、改成 `all` 後能燒；讀取保護狀態下，`all` 的專案直接抹除並燒錄成功，`ranges` 的專案與沒有專案設定檔時出現讀取保護的提示且計數不變；逐一選真實韌體檔，確認側別判定與版本樣式讀出的版本正確；燒錄中按鈕的秒數隨時間增加。各訊息的預期文字見 docs/PROJECT-PROFILES.md | 3 VM 或實機 | 抹除與受保護區需要真的 nrfutil 與目標板；側別與版本的結果取決於真實韌體檔的內容，自動測試只用人工產生的 `.hex` |

## 第一層：Mac 上就能做

- 一般開發指令與 make 目標的對應見 README.md 的「開發指令」一節，交叉編譯與版本戳記見 AGENTS.md。CI 的 build-test job 依序跑格式檢查、vet、`go test -race ./...`、`make dist`、`make check-subsystem` 與 `make package`，ui-test job 跑 Playwright，兩者都在 Linux runner 上，都不需要 Windows。
- 暫存目錄要隔離。程式把上傳的工具存在系統暫存目錄下、以 nrf-factory-tool 開頭的專用目錄（檔名隨機），啟動時會清理暫存目錄裡過期的韌體檔，以及舊版留下的固定檔名 nrf-factory-nrfutil 副本；設定工具的 handler 測試會在暫存目錄建立這種專用目錄。會建立這種專用目錄的測試都已用 main_test.go 的 isolateTemp 把暫存目錄改到測試專屬目錄；啟動清理與行程層測試仍可能碰到系統暫存目錄，所以同一台機器上若有正在執行的 nRF Factory，跑 go 測試前把 TMPDIR 指向一個臨時目錄。
- 設定檔要隔離。程式從使用者設定目錄下 `nrf-factory` 資料夾的 config.json 讀取設定的 nrfutil，環境變數 `NRF_FACTORY_CONFIG_DIR` 非空時改用它指定的目錄。所有會啟動真執行檔的 go 測試都把它指向測試自己的暫存目錄（startup_process_unix_test.go 的 appTestEnv）；Playwright 啟動的服務指向 tests/.bin/config，real-backend-jlink-count.spec.ts 啟動的實例指向它自己的暫存目錄。自己手動跑 go 測試或啟動程式試驗時，也先把它指向臨時目錄，避免讀到或寫到開發機上真正的設定。跑完可以確認使用者設定目錄下沒有多出 nrf-factory 資料夾。
- 設定 nrfutil 的行程層測試（pin_process_unix_test.go）會用 go build 編出一個假的 nrfutil 執行檔，因為 `-set-nrfutil` 要求本平台的執行檔頭，shell 腳本過不了；以設定的 nrfutil 啟動服務的測試則直接寫 config.json，可以用 shell 腳本。純函式的部分（設定檔讀寫、`-set-nrfutil` 的檢查、來源解析）在 config_test.go，Windows 上也會執行。
- 記錄檔目錄要隔離。程式每次執行都在狀態目錄（預設為使用者快取目錄下的 nrf-factory）的 logs 子目錄寫一個記錄檔，並在啟動時刪掉過舊的記錄檔；環境變數 NRF_FACTORY_STATE_DIR 非空時改用它當狀態目錄。會啟動程式的 go 行程層測試、Playwright 的 webServer 與 real-backend-jlink-count.spec.ts 都已把它指到測試自己的暫存目錄，新增會啟動程式的測試也要照做，否則測試會把記錄檔寫進開發者真實的快取目錄，還會在啟動時讀走並刪除開發者真實目錄裡 inflight 子目錄的未確認燒錄標記。在 handler 內的 go 測試不會寫記錄檔。
- `-short` 會跳過 stop_process_unix_test.go 裡建置並執行真執行檔的 Ctrl+C 測試，這幾項要確認主控台中斷行為時不要加 `-short`。
- Playwright 固定在 127.0.0.1 的 17832 埠啟動 `-dev -no-browser` 的服務（見 playwright.config.ts）；`-dev` 讓 real-backend.spec.ts 能經過真的上傳 handler。非 CI 環境下會重用已在該埠監聽的行程，所以本機若已有一個舊版 nRF Factory 或上一輪沒結束的服務佔著這個埠，測到的是那個舊行程，不是剛改的程式。跑之前先確認該埠沒有被佔用。
- 除了 real-backend.spec.ts，Playwright 的測試都攔截自己用到的 `/api/*`，不會進到 Go 的 handler；handler 行為由 go 測試負責。real-backend.spec.ts 不攔截，經過 17832 那個服務真的 handler，只涵蓋不需要 nrfutil 的路徑，不走到燒錄。real-backend-jlink-count.spec.ts 也不攔截，但自己另外以 `-dev` 啟動一個服務實例（隨機埠、暫存目錄獨立），以 NRFUTIL_PATH 指向測試產生的假 nrfutil（NRFUTIL_PATH 只在 `-dev` 有效），讓燒錄走到燒錄前的 J-Link 列舉，驗證零顆與多顆 J-Link 的錯誤從後端一路呈現到畫面；假 nrfutil 只回應版本查詢與 J-Link 列舉，其餘指令一律失敗並留下紀錄，所以不會真的燒錄。它的假 nrfutil 是 shell 腳本，在 Windows 上跳過。
- pwsh 預檢的限制：Mac 上的 pwsh 是 macOS 版的 PowerShell，不能執行 Windows 執行檔、taskkill 或任何 Win32 行為，檔案路徑、環境變數與行程模型也和 Windows 不同。另外 VM 內刻意使用 Windows 內建的 Windows PowerShell 5.1，不是 pwsh 7（見 .docs/reviews/windows-parallels-verification.md），在 pwsh 7 通過的語法不保證在 5.1 可用。預檢只能抓出語法錯誤、引用錯誤與 `-EncodedCommand` 的編碼錯誤，結果一律以 VM 上的執行為準。repo 內沒有 .ps1 腳本，要預檢的是準備送進 `prlctl exec` 的指令文字。

## 第二層：需要 Windows，交給 CI

- `windows-test` job 跑在 GitHub 代管的 Windows runner，是原生 x64；本機 VM 是 ARM64、x64 程式經模擬執行，兩者互補，不互相取代。
- 這一層只證明程式在 Windows 上能編譯、單元測試與行程樹處理正確。runner 沒有互動桌面、沒有 nrfutil 與 J-Link，所以第三層的項目不會因為 CI 通過而算數。
- 本機要在送出 PR 前先確認 Windows 端能編譯，用第一層的 Windows 目標 vet 即可；要看 Windows 上的測試結果就看 CI，不必為此開 VM。

## 第三層：一定要本機 VM 或實機

- VM 的操作方式與已知的坑在 `my-windows-parallels-verify` skill（repo 內的 .claude/skills 目錄），先前的驗證紀錄在 .docs/reviews/windows-parallels-verification.md 與 .docs/reviews/2026-12-01-hardware-test-and-gaps.md。
- GUI 相關項目要在 VM 的互動 session 執行。`prlctl exec` 在 service context（session 0）啟動的視窗不會出現在可見的桌面上。
- 「列舉不到 probe」與「列得到但被佔用」是兩種情況。J-Link 切進 VM 之後，Mac 端的 nrfutil 仍列得到它，只是用不了；要在 Mac 上測「沒有 J-Link」得實際拔線，或改用假 nrfutil（第一層）。反過來，probe 留在 Mac 時 VM 裡就是零顆。
- 預期的停止與強制停止行為（包含燒錄中關閉主控台視窗的結果）見 README.md 的「啟動」一節；Windows 上燒錄中各種停止方式的實測結果見 docs/INSTALL-AND-RUN.md 的「Windows 上各種停止方式」。驗證時以這兩處的描述為準。
- 本機 VM 和產線工站不同：它是 ARM64、x64 執行檔經模擬，測試帳號是已提權的系統管理員。2026-12-01 的實機紀錄列出尚未驗過的環境：Windows 10、以 conhost 為主控台主機、原生 x64 的 Windows；其中以 conhost 為主控台主機的關閉主控台視窗已在 2026-12-02 做過一次，其餘仍未驗過。這些差異要在結論裡寫明。
- 設定的 nrfutil 在 Windows 上要驗證的項目：以 `-set-nrfutil` 釘選一份內附以外的 nrfutil.exe；不加 `-dev` 正式啟動時採用它，畫面來源為「使用設定的 nrfutil」；替換那個檔之後重開程式，畫面顯示「nrfutil 已被更換（雜湊不符），請工程師重新設定」，燒錄、偵測與安裝 device 命令三個操作都被拒絕；執行 `-unset-nrfutil` 後重開程式回到內附的 nrfutil；`-set-nrfutil` 給沒有副檔名的路徑時被拒絕，印出「Windows 上 nrfutil 的路徑必須是 .exe 檔」。2026-12-02 在 Windows 11 虛擬機以主控台版實測，測的是下列三項修正之前的版本，三項修正之後重測的結果見本段最後：被擋下時 `-check` 與記錄檔標出未採用的路徑、PATH 的提示也顯示在畫面、`-set-nrfutil` 找不到檔案時不帶作業系統的原文：同一個檔的七種路徑寫法（大小寫不同、8.3 短檔名、正斜線、含相對片段）都被接受，並正規化成同一條路徑；沒有副檔名、.cmd、.bat 與目錄都被 .exe 規則拒絕；釘選後 `-check` 與實機燒錄通過；釘選的檔被換掉（改一個位元組、換成另一支執行檔）時，偵測、燒錄與安裝 device 命令都被拒絕，被換掉的檔沒有被執行；清除釘選後回到內附的 nrfutil。三項修正的重測（2026-12-02，main a0d57bd，不燒錄；macOS 以單獨的程式、沒有內附，設定與狀態目錄指到暫存處，Windows 11 虛擬機的結果與 macOS 相同）：釘選後把檔改一個位元組，`-check` 先印「[INFO] nrfutil 來源：釘選（設定檔），未採用：」加路徑再印雜湊不符的 `[FAIL]`，結束碼 1，記錄檔的工具檢查行開頭有同一段，頁面資料的工具訊息不帶路徑；設定檔內容壞掉時沒有來源那一行（Windows 上另確認之後 `-unset-nrfutil` 能把它清掉並可重新設定）；釘選的檔不存在、沒有內附時，`-check` 與主控台都有「設定的 nrfutil 不存在」與「找不到 nrfutil，請聯絡工程人員」，頁面資料的工具警告有「設定的 nrfutil 不存在」；PATH 上有 nrfutil、沒有內附與釘選時，主控台與頁面資料的工具警告都有「PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev」；`-set-nrfutil` 指到不存在的路徑時是「未設定 nrfutil：找不到檔案：」加路徑，沒有系統原文，沒有讀取權限時是「未設定 nrfutil：無法讀取檔案：」加原因（Windows 上這個原因刻意保留系統的英文訊息）。Windows 上另以 GUI 版加 `-no-browser` 啟動（沒有主控台），釘選的檔不存在與 PATH 的警告句仍在記錄檔裡。設定的檔不存在、旁邊有內附時改用內附，已在 2026-12-02 實測（Windows 11 虛擬機以 main 3e21c28 的主控台版，含一次燒錄；macOS 以 main ee10f22，不含燒錄），細節見 tickets/run-03-persist-nrfutil-path.md。還沒看的只剩要互動桌面的部分：PATH 的警告在頁面燒錄軌跡上的實際顯示、釘選來源在 app 視窗的顯示。
- 實機與虛擬機測試腳本的共同作法（手動的腳本；go 測試與 Playwright 的隔離見第一層的暫存目錄、設定檔與記錄檔目錄三條）：
  - 正式模式不採用環境變數指定的 nrfutil，也不採用 PATH 上的。腳本要用特定的 nrfutil 只有兩條路：從解壓後的 release zip 目錄啟動（用內附的），或先以 `-set-nrfutil` 設定；要用環境變數就得加 `-dev`。
  - 每次啟動都把暫存目錄（macOS 的 TMPDIR、Windows 的 TEMP 與 TMP）、`NRF_FACTORY_CONFIG_DIR`、`NRF_FACTORY_STATE_DIR` 指到這一輪自己的目錄，少一個就會動到使用者真實的資料。GUI 版同樣要做，啟動前先確認覆寫有生效：2026-12-02 有一次 GUI 版啟動沒有覆寫暫存目錄，程式啟動時的清理刪掉了真實暫存目錄下一個先前留下的 nrfutil 副本。
  - 啟動時把 PATH 縮到只剩系統目錄，確認沒有意外採用 PATH 上的 nrfutil；需要的外部工具先取絕對路徑。
  - 所有 POST 帶 Origin（等於程式印出的網址），位址用 127.0.0.1。
  - 要看「另一個實例燒錄中」的 `-check` 行為，兩個實例要用同一個 `NRF_FACTORY_STATE_DIR`。
  - Windows 上 `-set-nrfutil` 給絕對路徑、檔名必須是 .exe；名稱帶空白的長目錄可用。
  - release zip 的 dist 目錄下，不帶後綴的 exe 是 GUI 版，帶 -console 後綴的是主控台版；命令列測試一律用主控台版。
  - 同一顆 J-Link 上同時有兩個 nrfutil 行程時，進行中的燒錄會失敗；燒錄中不要另開任何會連 J-Link 的工具。
  - 要在別的 commit 上建置又不想動到既有目錄：另開一個 detached 的 git worktree，跑完移除；3rd 目錄下的 nrfutil 執行檔視情況另外準備。切目錄後先比對所在目錄與 HEAD 再執行建置：2026-12-02 有一次切目錄失敗後腳本沒有停，建置落在停在舊 commit 的目錄，產生了版本字樣與內容不符的 zip，已刪除。
- Mac 端測試腳本踩過的坑（2026-12-02）：
  - 一個腳本內把多個背景工作用 wait 等待會卡住；要並行的動作拆成獨立腳本。
  - 用行程名稱數殘留的 nrfutil 會把別的 session 的 go 測試假工具算進去，改用路徑過濾；把 ps 的輸出接到計數的搜尋指令會把自己算進去，改用 pgrep 加完整命令列比對。
  - zsh 沒有 bash 的 PIPESTATUS 陣列；要結束碼就不要接管線，先寫檔再讀。
  - curl 在連線被拒時不會產生回應檔，腳本讀它之前先確認檔案存在。
- 實測耗時（2026-12-02，供估時與設定 timeout）：
  - 建置（main ee10f22，Go 建置快取已熱）：`make package` 2.6 秒與 2.2 秒，`make check-subsystem` 0.33 秒；冷快取未量測。
  - macOS 實機（nrfutil 8.2.0、nrfutil-device 2.19.1）：燒錄一片 12.61 到 12.80 秒（7 筆，L 檔與 R 檔沒有差別）；`-check` 在板子接著時通過 0.50 到 0.76 秒；`-set-nrfutil` 0.06 秒；啟動到印出網址約 0.25 秒。
  - Windows 11 虛擬機（nrfutil 8.2.0、nrfutil-device 2.19.4）的耗時記在 `my-windows-parallels-verify` skill。
  - 未量測：把 zip 複製進虛擬機與啟動腳本的耗時、把 J-Link 切給虛擬機與切回的耗時。
- 依 AGENTS.md，這一層的結果在 PR 中要記錄 Windows 版本、裝置型號、燒錄工具與版本、以及觀察到的結果，並註明哪些測試需要接上 nRF 裝置。不要寫入裝置序號或專有韌體。

## Windows 自動測試中被跳過的範圍

以下在 Windows 的 go 測試中不會執行，對應的 Windows 行為只能靠第三層確認，除非另有註明。

| 範圍 | 跳過方式 | Windows 上的替代 |
|------|----------|------------------|
| proc_unix_test.go：子行程在獨立行程群組執行、取消與逾時結束整棵行程樹、後代行程佔住輸出管線時仍正常結束 | 檔頭 build tag 排除 Windows | 取消與逾時有只在 Windows 編譯的對應測試；輸出管線的對應測試改測以隱藏 console 啟動時輸出仍經管線送達（以上皆第二層）；獨立行程群組是 Unix 專屬機制，沒有對應 |
| stop_process_unix_test.go：建置真執行檔，以對整個行程群組送 SIGINT 的方式測試燒錄中按一次與兩次 Ctrl+C、閒置時按 Ctrl+C | 檔頭 build tag 排除 Windows | 無，主控台 Ctrl+C 與關閉主控台視窗屬第三層 |
| pin_process_unix_test.go：真執行檔的 `-set-nrfutil`、`-unset-nrfutil`、以設定的 nrfutil 啟動服務與內容被改後拒絕執行、`-check` 的來源與失敗輸出、正式模式找不到 nrfutil 時三個 handler 回 409 且 PATH 上的 nrfutil 不執行 | 檔頭 build tag 排除 Windows | config_test.go 的設定檔、`-set-nrfutil` 檢查（含 Windows 的 .exe 規則，以 goos 參數在各平台測）、來源解析與 handler 拒絕的測試在 Windows 上照常執行；Windows 上實際執行 `-set-nrfutil` 屬第三層 |
| config_unix_test.go：設定檔無法開啟、釘選檔無法讀取、父目錄無法進入、路徑中間是一般檔案時都 fail closed；probe_unix_test.go：試跑候選檔時留下握著輸出的子行程或不結束，都在逾時附近返回且不留下子行程 | 檔頭 build tag 排除 Windows；以 root 執行時權限類測試跳過 | 無；Windows 上的檔案權限與行程樹收尾屬第三層 |
| browser_test.go：app 視窗行程結束後服務跟著結束、強制結束 app 視窗行程 | 假瀏覽器是 /bin/sh 腳本，在 Windows 上執行期跳過 | 無，app 視窗生命週期屬第三層；app 視窗的啟動參數與瀏覽器候選清單的測試在 Windows 上仍會執行 |
| main_test.go：在多個安裝版本中挑最新的 J-Link、以假工具查詢 J-Link 狀態 | 測試用的假執行檔是 Unix 命名或腳本，在 Windows 上執行期跳過 | 無，Windows 上的 J-Link 偵測屬第三層 |
| main_test.go：J-Link 安裝提示採用 nrfutil 回報的 tested 版本 | 假 nrfutil 是 /bin/sh 腳本，在 Windows 上執行期跳過（隨加入 windows-test 的 PR 一起加入） | 無，屬第三層的工具偵測 |
| main_test.go：燒錄用的暫存韌體檔必須落在測試專屬暫存目錄 | 這一項斷言在 Windows 上不檢查，其餘斷言照常 | 燒完後暫存檔是否刪除在 Windows 上仍會檢查 |
| tempfiles_test.go：過期清理不跟隨符號連結 | 無法建立符號連結時跳過該子案例，不限作業系統；在 Windows 上是否跳過取決於執行帳號的權限 | 同一測試的其他子案例照常執行 |
