# run-03: nrfutil 路徑持久化

- 階段: Run
- 優先: P3
- 狀態: done

## 背景
新增的 in-app 選擇 nrfutil 路徑功能（`/api/tool`）目前只存在記憶體中，程式重開就會失效，導致站台每次都要重新選擇一次路徑。

2026-12-01 實測補充（macOS 與 Windows 行為相同）：
- 上傳後採用的是存在暫存目錄的副本，固定檔名、每次上傳覆寫；程式重啟後回到內附版。
- 這份副本在程式結束後不會清除，Windows 上跨重開機仍留著。

## 驗收條件
- [x] 將使用者選定的 nrfutil 路徑持久化，存放在 `os.UserConfigDir` 下的 nrf-factory 設定檔中（PR 74；2026-12-02 Windows 11 虛擬機實測，見 docs/TESTING.md 第三層「設定的 nrfutil 在 Windows 上要驗證的項目」）
- [x] 啟動時若設定檔內有效路徑存在，直接採用並執行 preflight；路徑無效則回退到預設路徑
  - 實作（PR 74）的語意與條文不同：只有設定的檔案不存在時才回退到內附的 3rd；雜湊不符或設定檔無法讀取時擋下、不回退。採用與雜湊不符時擋下已在 2026-12-02 Windows 11 虛擬機實測。
  - 檔案不存在時回退到內附的實測（2026-12-02，Windows 11 虛擬機，main 3e21c28 建置的主控台版，從解壓後的 release zip 目錄執行）：以 `-set-nrfutil` 設定一份放在名稱帶空白的長目錄下的副本（成功），刪掉那個檔。`-check` 第一行是「[INFO] 設定的 nrfutil 不存在，已改用內附的 nrfutil」，接著「nrfutil 來源：內附（3rd/）」，其餘各項通過、結束碼 0、0.94 秒。啟動時主控台第一行與記錄檔第一行是同一句，記錄檔的工具檢查行寫來源為內附；`/api/state` 的 toolReady 為 true、toolSource 為 bundled、toolWarnings 帶同一句。接著燒錄 L 檔成功（13.84 秒），事後以 nrfutil 整檔比對，L 檔相符、R 檔不符。`-unset-nrfutil` 之後設定檔回到空物件。
  - 同樣步驟在 macOS（2026-12-02，main ee10f22）：`-check` 第一行、啟動時主控台與記錄檔第一行、`/api/state` 的 toolSource 與 toolWarnings 都與 Windows 相同；當時 Mac 上沒有接 J-Link，`-check` 因「找不到 J-Link」結束碼為 1，nrfutil 各項通過，沒有做燒錄。
  - 邊界（不屬於回退）：設定的檔不存在、旁邊也沒有內附時不回退到 PATH（記在 docs/TESTING.md 第三層同一段）；設定的檔存在但雜湊不符時一律不回退，即使旁邊有內附。
- [x] 定義持久化路徑與 `NRFUTIL_PATH` 環境變數之間的優先順序（PR 69、PR 74；順序見進度。2026-12-02 Windows 11 虛擬機實測過正式模式忽略 `NRFUTIL_PATH`、採用釘選的 nrfutil、清除釘選後回到內附）

## 進度
- 前置步驟（security-01 的開發者模式）已合併於 PR 69：`NRFUTIL_PATH` 與畫面上傳只在 `-dev` 有效。
- 持久化路徑（產品負責人 2026-12-02 決定採設計文件 D4、D5 的建議）：已合併於 PR 74。存的是工程師以命令列 `-set-nrfutil` 指定的絕對路徑加上 SHA-256，不是畫面上傳的副本（畫面上傳只在 `-dev` 開放、只在該次執行有效）；設定檔在 `os.UserConfigDir` 下的 nrf-factory/config.json，`-unset-nrfutil` 清除。啟動時在第一次執行之前比對雜湊：不符或設定檔壞掉時 fail closed，不回退；檔案不存在時才回退到內附的 3rd 並提示。優先順序：開發者模式啟動時依 `NRFUTIL_PATH`、設定檔、內附、PATH 的順序決定，執行期間上傳成功則改用上傳的那一份，只在本次執行有效；正式模式只有設定檔、內附，PATH 不採用。驗收條件第二項「路徑無效則回退」依此改為只在檔案不存在時回退，差異註明在該條下方。內附 3rd 的雜湊驗證（設計文件 PR-I）在 v1.3.0 之後另外實作，不屬於這張。
- PR 80 的三項修正（被擋下時 `-check` 與記錄檔標出未採用的來源、PATH 的提示也顯示在畫面、`-set-nrfutil` 找不到檔案時不帶作業系統的原文）：2026-12-02 以 main a0d57bd 在 macOS 與 Windows 11 虛擬機實測，結果相同。要互動桌面的部分已在 2026-12-03 以 v1.3.0（ee10f22）發行 zip 的 GUI 版在 Windows 11 虛擬機的互動桌面看過：設定的 nrfutil 時，頁面 nRF Util 欄位顯示「使用設定的 nrfutil」，`/api/state` 的 toolSource 為 pinned，記錄檔寫釘選；沒有內附、沒有設定、PATH 上有 nrfutil 時，頁首與 nRF Util 欄位顯示「找不到 nrfutil，請聯絡工程人員」，「PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev」出現在頁面燒錄軌跡、`/api/state` 與記錄檔第一行；採用內附的 nrfutil 能燒錄時不出現這一句，對照程式確認是設計如此。細節見 docs/TESTING.md 第三層的同一段。

## 相關
- 檔案: cmd/nrf-factory/main.go
- 依賴: -
- 關聯: security-01（固定檔名的暫存工具路徑）
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
