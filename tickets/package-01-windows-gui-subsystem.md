# package-01: Windows GUI subsystem 消除雙擊黑窗

- 階段: Package
- 優先: P2
- 狀態: todo

## 背景
目前產出的是 console 模式 exe，對工廠站台的雙擊使用體驗不佳。

2026-12-01 實測：不是閃一下。以檔案總管啟動時，app 視窗後面會一直開著一個終端機視窗，直到程式結束才關閉；Windows 11 上這個視窗是 Windows Terminal。

## 驗收條件
- [ ] 提供以 `-ldflags "-H windowsgui"` 建置的 GUI 變體，雙擊執行不再開出終端機視窗
- [ ] 保留現有 console 變體供除錯使用
- [x] 決定產線預設要交付哪一種變體（產品負責人 2026-12-02 決定交付 GUI 版，見 .docs/plans/run-04-package-01-design.md「需要決定的事項」第 1 點）
- [ ] 確認 GUI 變體仍能正常開啟 app 視窗，關閉視窗即停止程式，且沒有 console 附著時 stdout 輸出不會導致 panic

## 進度
- 2026-12-02 產品負責人決定：產線預設交付 GUI 版，沿用現有檔名 `nrf-factory-windows-amd64.exe`；主控台版改名 `nrf-factory-windows-amd64-console.exe`，兩者放在同一個 Windows zip；GUI 版不提供強制停止。
- GUI 版已合併於 PR 75，VM 驗證尚未進行（設計文件 .docs/plans/run-04-package-01-design.md 的 PR6）：Makefile 建兩個 Windows 執行檔並以 `make check-subsystem` 檢查 PE subsystem，啟動失敗時以對話框告知，GUI 版找不到 Chrome 或 Edge 時報錯結束。
- 其餘驗收條件等 VM 驗證（docs/TESTING.md 第三層「Windows GUI 版」一列）完成後再勾選。

## 相關
- 檔案: cmd/nrf-factory
- 依賴: build-01
- 關聯: run-04（windowsgui 變體會縮小 console close 事件的影響範圍，見該 ticket）（此為 browser session commit 標記的第二步）
