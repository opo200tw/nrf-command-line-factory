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
- 前置步驟（security-01 的開發者模式）已實作，尚未合併：`NRFUTIL_PATH` 與畫面上傳只在 `-dev` 有效。持久化路徑本身與它和 `NRFUTIL_PATH` 的優先順序尚未實作。

## 相關
- 檔案: cmd/nrf-factory/main.go
- 依賴: -
- 關聯: security-01（固定檔名的暫存工具路徑）
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
