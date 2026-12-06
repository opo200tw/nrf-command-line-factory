# release-01: 版號策略（SemVer + tag + CHANGELOG）

- 階段: Release
- 優先: P1
- 狀態: done

## 背景
目前尚未定義任何版號規範或 git tag 慣例。工具鏈版本（nrfutil、J-Link）已經鎖定，但應用程式本身還沒有版號機制可循。

## 驗收條件
- [x] 採用 SemVer，並定義 git tag 慣例為 `vMAJOR.MINOR.PATCH`
- [x] 定義何時該 bump 版號，例如 UI 或行為變更、燒錄參數變更等情境
- [x] 新增並維護 CHANGELOG.md
- [x] 與 build-02 的版本注入機制串接，讓 tag 能直接對應到二進位檔內顯示的版本

## 版號規則

- 從 2.0.0 起，原本的用法必須調整的改動升主版號（MAJOR），也就是 CHANGELOG 標明「行為改變」的項目，例如移除 API、旗標或欄位，或請求要多帶什麼才會被接受。產品負責人 2026-12-06 決定照嚴格 SemVer。
- 1.x 各版沒有照這條：1.2.0、1.3.0 與 1.4.0 都含「行為改變」的項目卻只升次版號。1.4.0 發布後以同一支程式改發 2.0.0 補正；已發布的 tag 不移動、不重打。

## 相關
- 檔案: CHANGELOG.md
- 依賴: build-02, release-02
