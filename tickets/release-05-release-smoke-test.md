# release-05: Release workflow 以 OS 相符的 runner 對打包後的執行檔做冒煙測試

- 階段: Release
- 優先: P3
- 狀態: todo

## 背景
Release workflow 只在 ubuntu runner 上檢查 zip 內容、雜湊與 PE subsystem，沒有在 Windows 與 macOS 上實際執行打包後的執行檔；workflow 裡留著一行 TODO 說明這件事。CI 的 `windows-test` job 跑的是 `go test`，不是打包後的執行檔。目前打包後的執行檔是發布後才由人手動下載驗證（例如 `-version`）。

## 驗收條件
- [ ] Release workflow 加上 OS 相符的 job（Windows x64、macOS arm64），解壓 zip 後至少執行 `-version`（版本與 tag 相符）與一次不接 J-Link 的 `-check`（結束碼與輸出格式符合預期）
- [ ] 任一 job 失敗時不建立 Release
- [ ] 移除 workflow 裡的 TODO

## 相關
- 依賴: release-02 的 Release workflow
- GitHub issue: 157
