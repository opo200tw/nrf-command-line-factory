# package-01: Windows GUI subsystem 消除雙擊黑窗

- 階段: Package
- 優先: P2
- 狀態: done

## 背景
目前產出的是 console 模式 exe，對工廠站台的雙擊使用體驗不佳。

2026-12-01 實測：不是閃一下。以檔案總管啟動時，app 視窗後面會一直開著一個終端機視窗，直到程式結束才關閉；Windows 11 上這個視窗是 Windows Terminal。

## 驗收條件
- [x] 提供以 `-ldflags "-H windowsgui"` 建置的 GUI 變體，雙擊執行不再開出終端機視窗（2026-12-03 以 v1.3.0 發行 zip 的 GUI 版實測：啟動後 5 秒取樣 68 次沒有主控台類的可見視窗，唯一新視窗是 app 視窗；以頁面按鈕燒 R 再燒 L，燒錄期間各取樣 235、237 次沒有新增可見視窗；這一輪從批次檔與命令列啟動，沒有從檔案總管雙擊，比取樣間隔短的閃現看不到）
- [x] 保留現有 console 變體供除錯使用（2026-12-03：同一個 v1.3.0 發行 zip 內附主控台版，`-version`、不接 J-Link 與帶板子的 `-check` 都照預期輸出與結束碼）
- [x] 決定產線預設要交付哪一種變體（產品負責人 2026-12-02 決定交付 GUI 版，見 .docs/plans/run-04-package-01-design.md「需要決定的事項」第 1 點）
- [x] 確認 GUI 變體仍能正常開啟 app 視窗，關閉視窗即停止程式，且沒有 console 附著時 stdout 輸出不會導致 panic（2026-12-03 以 v1.3.0 的 GUI 版實測：app 視窗正常開啟；記錄檔起始有工具檢查行、版本、網址與「關閉 nRF Factory 視窗即可停止」，沒有 Ctrl+C 字樣；關閉 app 視窗後 550 毫秒行程結束、結束碼 0、埠釋放，其他幾次 155 到 594 毫秒）

## 進度
- 2026-12-02 產品負責人決定：產線預設交付 GUI 版，沿用現有檔名 `nrf-factory-windows-amd64.exe`；主控台版改名 `nrf-factory-windows-amd64-console.exe`，兩者放在同一個 Windows zip；GUI 版不提供強制停止。
- GUI 版已合併於 PR 75（設計文件 .docs/plans/run-04-package-01-design.md 的 PR6）：Makefile 建兩個 Windows 執行檔並以 `make check-subsystem` 檢查 PE subsystem，啟動失敗時以對話框告知，GUI 版找不到 Chrome 或 Edge 時報錯結束。
- 互動桌面驗證（2026-12-03，v1.3.0 發布之後）：Windows 11（組建 10.0.26200，Parallels 虛擬機、互動桌面），v1.3.0（ee10f22）發行 zip，內附的 nrfutil（安裝目錄裡的 core 8.2.0）、nrfutil-device 2.19.4，SEGGER J-Link 軟體 V9.24a，J-Link EDU Mini，目標 nRF54L 系列；測試帳號是已提權的系統管理員，虛擬機是 ARM64、x64 執行檔經模擬執行。這一輪做過的項目全部通過，結果記在 docs/TESTING.md 總表「Windows GUI 版」一列。
- 這一輪的限制：程式從批次檔與命令列啟動，沒有從檔案總管直接雙擊；黑視窗以取樣判斷（不燒錄時約 73 毫秒一次，燒錄時約 130 毫秒一次），更短的閃現看不到；燒錄中關 app 視窗那一項的燒錄經 API 發起，關視窗是真的視窗訊息。
- 沒涵蓋的環境與情境（從檔案總管雙擊、一般操作員帳號、燒錄中關 app 視窗時以頁面按鈕發起燒錄）移到 issue #89；驗證中看到的兩處文字不符在 issue #90；標準使用者下載與 SmartScreen 在 issue #4。

## 相關
- 檔案: cmd/nrf-factory
- 依賴: build-01
- 關聯: run-04（windowsgui 變體會縮小 console close 事件的影響範圍，見該 ticket）（此為 browser session commit 標記的第二步）
