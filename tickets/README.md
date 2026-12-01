# Tickets 索引

以下依 Build / Package / Release / Run / Flash / Test / Security 階段列出目前規劃的工作項目，狀態欄位反映各 ticket 檔案內的 `狀態` 欄位。

todo 項目大多已鏡射為 GitHub issues（P1/P2 掛 milestone v1.1.0，P3 為 backlog），flash-03 與 flash-04 尚未建立 issue；驗收條件以本目錄的 ticket 檔為準，issue 僅作追蹤入口。

## Build

| ID | 標題 | 優先 | 狀態 |
| --- | --- | --- | --- |
| [build-01](build-01-reproducible-build.md) | 可重現的多平台建置腳本 | P1 | done |
| [build-02](build-02-version-stamping.md) | 版本戳記嵌入執行檔 | P1 | done |

## Package

| ID | 標題 | 優先 | 狀態 |
| --- | --- | --- | --- |
| [package-01](package-01-windows-gui-subsystem.md) | Windows GUI subsystem 消除雙擊黑窗 | P2 | todo |
| [package-02](package-02-release-bundles.md) | per-platform release bundle 與 checksum | P1 | done |
| [package-03](package-03-macos-gatekeeper.md) | macOS Gatekeeper / 簽章策略 | P3 | todo |
| [package-04](package-04-windows-signing.md) | Windows 程式碼簽章 / SmartScreen | P2 | todo |

## Release（GitHub / 版號）

| ID | 標題 | 優先 | 狀態 |
| --- | --- | --- | --- |
| [release-01](release-01-versioning-policy.md) | 版號策略（SemVer + tag + CHANGELOG） | P1 | done |
| [release-02](release-02-github-release.md) | GitHub Release 發布流程 | P1 | done |
| [release-03](release-03-nrfutil-redistribution-license.md) | nrfutil 內附散布的授權確認與供應鏈 manifest | P1 | todo |

## Run

| ID | 標題 | 優先 | 狀態 |
| --- | --- | --- | --- |
| [run-01](run-01-preflight-check-mode.md) | 站台 preflight -check 模式 | P2 | todo |
| [run-02](run-02-fixed-port-single-instance.md) | 固定埠 single-instance 友善處理 | P3 | todo |
| [run-03](run-03-persist-nrfutil-path.md) | nrfutil 路徑持久化 | P3 | todo |
| [run-04](run-04-windows-console-close.md) | Windows 關 console 的 graceful shutdown | P3 | todo |

## Flash

| ID | 標題 | 優先 | 狀態 |
| --- | --- | --- | --- |
| [flash-01](flash-01-side-detection.md) | 從韌體內容分辨 L / R 並自動計數 | P2 | todo |
| [flash-02](flash-02-ble-identity-after-flash.md) | 燒錄不同韌體後的廣播與連線差異 | P2 | todo |
| [flash-03](flash-03-erase-and-stale-data.md) | 整片抹除的入口與殘留資料 | P1 | todo |
| [flash-04](flash-04-flash-progress-feedback.md) | 燒錄期間沒有進度回饋 | P3 | todo |

## Test

| ID | 標題 | 優先 | 狀態 |
| --- | --- | --- | --- |
| [test-01](test-01-playwright-functional.md) | Playwright UI 功能測試套件 | P1 | done |
| [test-02](test-02-coverage-gaps.md) | 測試覆蓋缺口 | P2 | todo |

## Security

| ID | 標題 | 優先 | 狀態 |
| --- | --- | --- | --- |
| [security-01](security-01-loopback-hardening.md) | loopback server 與工具上傳的安全強化 | P1 | todo |
