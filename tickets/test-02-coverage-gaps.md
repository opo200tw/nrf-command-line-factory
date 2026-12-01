# test-02: 測試覆蓋缺口

- 階段: Test
- 優先: P2
- 狀態: todo

## 背景
test-01 的 route-mock 套件涵蓋主要 UI 路徑,但仍有數條與硬體、逾時、串流中斷與後端分支相關的路徑未覆蓋。這些是三方審查(見 .docs/reviews/2026-07-23-improvement-review.md)點出的缺口。

2026-12-01 實測補充了審查沒列到的缺口:
- 完全沒有測試的:main 的等待燒錄完成流程、nrfutil 選用順序、preflight、首頁的安全標頭、燒錄路徑的零顆與多顆 J-Link 分支。
- Playwright 全部攔截 API,UI 測試不會進到 Go handler。
- CI 與 release 流程都沒有 race detector;PR 期間不會試跑打包;release 流程不要求同一個 commit 先通過格式、vet 與 UI 測試。
- 這次是第一份實機燒錄紀錄,且只涵蓋 macOS。CHANGELOG 的 1.0.0 所寫的雙平台實測,在 repo 內找不到對應紀錄。

## 驗收條件
- [ ] Playwright:多個 J-Link 與零個 J-Link 的錯誤訊息經 handleFlash 整條路徑呈現
- [ ] Playwright:逾時訊息(燒錄逾時 / 安裝逾時)前端呈現
- [ ] Playwright:串流中途錯誤(送出部分 NDJSON 後連線中斷)與 JSON 解析保護
- [ ] Playwright:非 .hex 檔在前端即被擋(不必等後端 400)
- [ ] Go 表格測試:handleReset/handleTool/handleInstallDevice 的 409 分支、各 handler 的 405、handleTool 缺檔與超限
- [ ] Go 表格測試:parseJLinkSerials 全空與全非法輸入
- [ ] 逾時常數改為可注入,補逾時分支測試
- [ ] CI 與 release 流程都加 `go test -race`,並補並行 flash/reset/tool/install 競態測試
- [ ] browser_test.go 補 clearSingletonLocks 與 findBrowser 直接測試
- [ ] Go 測試:main 的等待燒錄完成流程、nrfutil 選用順序、preflight、首頁的安全標頭、燒錄路徑的零顆與多顆 J-Link 分支
- [ ] 至少一組 UI 測試不攔截 API,實際經過 Go handler
- [ ] PR 期間試跑打包
- [ ] release 流程要求同一個 commit 先通過格式、vet 與 UI 測試
- [ ] 對 release candidate 做有限度 HIL 驗收並記錄(不進每個 PR)

## 相關
- 檔案: tests/*.spec.ts, cmd/nrf-factory/main_test.go, cmd/nrf-factory/browser_test.go, .github/workflows/ci.yml, .github/workflows/release.yml
- 依賴: test-01
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
