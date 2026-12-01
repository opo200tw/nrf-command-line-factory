# run-03: nrfutil 路徑持久化

- 階段: Run
- 優先: P3
- 狀態: todo

## 背景
新增的 in-app 選擇 nrfutil 路徑功能（`/api/tool`）目前只存在記憶體中，程式重開就會失效，導致站台每次都要重新選擇一次路徑。

2026-12-01 實測補充（macOS 與 Windows 行為相同）：
- 上傳後採用的是存在暫存目錄的副本，固定檔名、每次上傳覆寫；程式重啟後回到內附版。
- 這份副本在程式結束後不會清除，Windows 上跨重開機仍留著。

## 驗收條件
- [ ] 將使用者選定的 nrfutil 路徑持久化，存放在 `os.UserConfigDir` 下的 nrf-factory 設定檔中
- [ ] 啟動時若設定檔內有效路徑存在，直接採用並執行 preflight；路徑無效則回退到預設路徑
- [ ] 定義持久化路徑與 `NRFUTIL_PATH` 環境變數之間的優先順序

## 進度
- 前置步驟（security-01 的開發者模式）已合併於 PR 69：`NRFUTIL_PATH` 與畫面上傳只在 `-dev` 有效。
- 持久化路徑（產品負責人 2026-12-02 決定採設計文件 D4、D5 的建議）：已實作於 PR 74，尚未合併。存的是工程師以命令列 `-set-nrfutil` 指定的絕對路徑加上 SHA-256，不是畫面上傳的副本（畫面上傳只在 `-dev` 開放、只在該次執行有效）；設定檔在 `os.UserConfigDir` 下的 nrf-factory/config.json，`-unset-nrfutil` 清除。啟動時在第一次執行之前比對雜湊：不符或設定檔壞掉時 fail closed，不回退；檔案不存在時才回退到內附的 3rd 並提示。優先順序：開發者模式啟動時依 `NRFUTIL_PATH`、設定檔、內附、PATH 的順序決定，執行期間上傳成功則改用上傳的那一份，只在本次執行有效；正式模式只有設定檔、內附，PATH 不採用。驗收條件第二項「路徑無效則回退」依此改為只在檔案不存在時回退，ticket 的條件文字尚未改。內附 3rd 的雜湊驗證尚未做（設計文件 PR-I）。

## 相關
- 檔案: cmd/nrf-factory/main.go
- 依賴: -
- 關聯: security-01（固定檔名的暫存工具路徑）
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
