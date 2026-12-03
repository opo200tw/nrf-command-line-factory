# test-02: 測試覆蓋缺口

- 階段: Test
- 優先: P2
- 狀態: done

## 背景
test-01 的 route-mock 套件涵蓋主要 UI 路徑,但仍有數條與硬體、逾時、串流中斷與後端分支相關的路徑未覆蓋。這些是三方審查(見 .docs/reviews/2026-07-23-improvement-review.md)點出的缺口。

2026-12-01 實測補充了審查沒列到的缺口:
- 完全沒有測試的:main 的等待燒錄完成流程、nrfutil 選用順序、preflight、首頁的安全標頭、燒錄路徑的零顆與多顆 J-Link 分支。
- Playwright 全部攔截 API,UI 測試不會進到 Go handler。
- CI 與 release 流程都沒有 race detector;PR 期間不會試跑打包;release 流程不要求同一個 commit 先通過格式、vet 與 UI 測試。
- 這次是第一份實機燒錄紀錄,且只涵蓋 macOS。CHANGELOG 的 1.0.0 所寫的雙平台實測,在 repo 內找不到對應紀錄。

## 驗收條件
- [x] Playwright:多個 J-Link 與零個 J-Link 的錯誤訊息經 handleFlash 整條路徑呈現
- [x] Playwright:逾時訊息(燒錄逾時 / 安裝逾時)前端呈現
- [x] Playwright:串流中途錯誤(送出部分 NDJSON 後連線中斷)與 JSON 解析保護
- [x] Playwright:非 .hex 檔在前端即被擋(不必等後端 400)
- [x] Go 表格測試:handleReset/handleTool/handleInstallDevice 的 409 分支、各 handler 的 405、handleTool 缺檔與超限
- [x] Go 表格測試:parseJLinkSerials 全空與全非法輸入
- [x] 補逾時分支測試(原條件寫「逾時常數改為可注入」;測試改以已過期的作業期限觸發逾時,常數不必改)
- [x] CI 與 release 流程都加 `go test -race`,並補並行 flash/reset/tool/install 競態測試
- [x] browser_test.go 補 clearSingletonLocks 與 findBrowser 直接測試
- [x] Go 測試:main 的等待燒錄完成流程、nrfutil 選用順序、preflight、首頁的安全標頭、燒錄路徑的零顆與多顆 J-Link 分支
- [x] 至少一組 UI 測試不攔截 API,實際經過 Go handler
- [x] PR 期間試跑打包
- [x] release 流程要求同一個 commit 先通過格式、vet 與 UI 測試
- [x] 對 release candidate 做有限度 HIL 驗收並記錄(不進每個 PR)

## 進度

- 零顆與多顆 J-Link 經 handleFlash：tests/real-backend-jlink-count.spec.ts 的 zero J-Links 與 several J-Links 兩案跨過兩層。這支 spec 自己以 -dev 啟動第二個服務實例（NRFUTIL_PATH 只在 -dev 有效），以 NRFUTIL_PATH 指向測試產生的假 nrfutil，畫面按下燒錄後經真的 handleFlash 走到燒錄前的 J-Link 列舉，斷言後端訊息以紅字出現在燒錄軌跡、計數不變、畫面解鎖，且假 nrfutil 沒有收到列舉以外的裝置指令。後端訊息另由 cmd/nrf-factory/flash_jlink_count_test.go 的 TestFlashEndpointReportsJLinkCountErrors 驗證，畫面呈現另由 tests/flash-errors.spec.ts 的「no J-Link」與「multiple J-Links」兩案以攔截的資料驗證。這支 spec 的假 nrfutil 是 shell 腳本，在 Windows 上跳過。
- 燒錄逾時與安裝逾時的畫面：tests/flash-errors.spec.ts 的 flash timeout message 與 install timeout message 兩案。
- 串流中途錯誤與 JSON 解析保護：串流沒有結果就結束，由 stream that ends without a done event 的兩案驗證；連線在送出一行半之後中斷（讀取失敗），由新增的 a connection that drops mid-stream 驗證；無法解析的行由 an unparsable stream line 驗證。以上都在 tests/flash-errors.spec.ts。
- 非 .hex 檔在選檔時就擋下：tests/flash-errors.spec.ts 的 a firmware file without the .hex extension 與 picking a .hex file after a rejected .bin，真後端的同一行為另見 tests/real-backend.spec.ts。
- 409、405 與工具上傳：409 由 main_test.go 的 TestRunningFlashRejectsEveryOtherRequest 與 stop_test.go 的 TestStopAcceptingRejectsNewOperations 驗證；405 由 handlers_method_test.go 的 TestHandlersRejectWrongMethod 驗證，這次把 /api/inspect 補進表格；缺檔與超限由 tool_upload_test.go 的 TestToolUploadWithoutFileField 與 TestToolUploadOverSizeLimit 驗證。
- parseJLinkSerials 全空與全非法：parse_jlink_test.go 的 TestParseJLinkSerialsRejectsInputWithoutJSONLines 與 TestParseJLinkSerialsIgnoresNonJLinkEntries。
- 逾時分支：逾時常數維持常數，測試改以已過期的 opCtx 讓操作直接逾時，不需改產品程式。燒錄逾時由 stop_test.go 的 TestFlashTimeoutKeepsItsOwnMessage 與 erase_test.go 的 TestFlashTimeoutDuringEraseAllProgramReportsErase 驗證，偵測逾時由 TestDetectTimeoutHasItsOwnMessage 驗證，安裝逾時由新增的 TestInstallTimeoutHasItsOwnMessage 驗證。
- race detector 與並行測試：ci.yml 的 build-test job 與 release.yml 的 check job 的 test 步驟都跑 go test -race；並行測試是 concurrency_test.go 的 TestConcurrentOperationsAreMutuallyExclusive。ci.yml 的 windows-test job 的 go test 沒有加 -race。
- clearSingletonLocks 與 findBrowser：放在 browser_locks_test.go，不是 browser_test.go，分別是 TestClearSingletonLocksRemovesStaleLocks、TestClearSingletonLocksToleratesMissingProfile 與 TestFindBrowser。
- main 的等待燒錄完成流程：stop_test.go 的 TestWaitUntilIdle 與 stop_process_unix_test.go 建置真執行檔的行程層測試（Ctrl+C、SIGTERM、SIGHUP 與輸出管道被關閉）；nrfutil 選用順序：resolve_nrfutil_test.go 的 TestResolveNRFUtil 系列測試；preflight：preflight_test.go，另有 startup_process_unix_test.go 在行程層確認埠已被使用時在 preflight 之前就結束、`-check` 不啟動服務也不開瀏覽器（PR #64）；首頁的安全標頭：security_headers_test.go 的 TestIndexSecurityHeaders；燒錄路徑的零顆與多顆 J-Link：flash_jlink_count_test.go 與 program_retry_test.go。
- 不攔截 API 的 UI 測試有兩支。tests/real-backend.spec.ts 經過 Playwright 啟動的服務，涵蓋初始狀態、清除計數、首頁與一次操作不觸發 Content-Security-Policy 錯誤、不帶首頁 Origin 的 POST 在進到 handler 之前被拒、非 .hex 檔被後端以 400 拒絕，以及上傳腳本當工具被以 400 拒絕。tests/real-backend-jlink-count.spec.ts（PR #63）另外啟動一個服務實例並以假 nrfutil 讓燒錄經真的 handleFlash 走到 J-Link 列舉，見本節第一條。偵測裝置、安裝 device 命令與實際寫入仍只有攔截 API 的 UI 測試。
- PR 期間試跑打包：ci.yml 的 build-test job 的 package dry run 步驟。
- release 要求同一個 commit 先通過格式、vet 與 UI 測試：release.yml 的 release job 以 needs 等待 check（gofmt、vet、go test -race）與 ui-test（Playwright）兩個 job。
- release candidate 的有限度 HIL 驗收：2026-12-02 對 v1.2.0 的 release candidate（commit 56c0c37）完成，做法依 docs/TESTING.md 第三層的實機燒錄與專案設定檔兩列。目標為 nRF54L 系列，probe 為 J-Link EDU Mini。兩個平台都用 make package 產出的同一份 zip 解開後執行。
  - macOS arm64：內附的 nrfutil（安裝目錄裡的 core 8.2.0）、device 命令 2.19.1，J-Link 軟體 V9.78。-version 印出 v1.2.0 與 56c0c37；-check 四項通過。沒有專案設定檔時 L 與 R 各燒一次成功，以 nrfutil 驗證相符。`erase` 為 `ranges` 的專案 L、R 各一次成功，燒錄軌跡有側別與韌體版本。`erase` 為 `all` 的專案 L、R 各一次成功，各約 7.0 秒，軌跡四行。選錯側別的檔被擋、非 .hex 被擋，目標不變。同埠的第二個實例與第二個 app 視窗都被拒並印出訊息。燒錄中按一次 Ctrl+C 會等燒完才結束。`all` 的專案強制停止後重燒 10 次全部成功（停止後 2 秒與 10 秒各 5 次）。讀取保護的晶片在 `ranges` 下顯示提示且狀態不變，改用 `all` 一步成功。
  - Windows 11 ARM64 虛擬機（x64 執行檔以模擬執行）：內附的 nrfutil（安裝目錄裡的 core 8.2.0）、device 命令 2.19.4，J-Link 軟體 V9.24a。-version 與 -check 同上。沒有專案設定檔、`ranges`、`all` 各正常燒錄成功並驗證相符（`all` 約 7.6 秒）。`all` 的專案強制停止後重燒 5 次全部成功。埠被佔用與第二個實例的訊息正確。在 Chrome 的 app 視窗內實際操作一輪（偵測、選檔、燒 L、燒 R、清除計數），結果正確。
  - 兩個平台整輪都沒有出現 1.1.0 已移除的訊息，也沒有任何一次需要 recover。
  - 沒有做到的：讀取保護的晶片在虛擬機內做不出來，這一項只有 macOS 的結果；Edge 的 app 視窗沒有測。

## 相關
- 檔案: tests/*.spec.ts, cmd/nrf-factory/main_test.go, cmd/nrf-factory/browser_test.go, .github/workflows/ci.yml, .github/workflows/release.yml
- 依賴: test-01
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
