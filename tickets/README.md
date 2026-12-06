# Tickets 索引

以下依 Build / Package / Release / Run / Project / Flash / Test / Security 階段列出目前規劃的工作項目，狀態欄位反映各 ticket 檔案內的 `狀態` 欄位，Issue 與 Milestone 欄位對應 GitHub 上的追蹤 issue。

todo 項目都已鏡射為 GitHub issues；done 項目的 issue 已關閉或沒有對應的 issue。milestone 依主題分，優先度標籤只表示同一個 milestone 內的先後：

- v1.0.1：可靠性修補，停止與收尾（強制停止、殘留暫存韌體、J-Link 重新列舉時自動等待、Windows 自動測試）；其中多數項目沒有對應的 ticket，直接由 PR 追蹤。
- v1.1.0：專案設定檔與燒錄正確性（依專案分頁與分開計數、從韌體內容分辨 L/R、抹除策略與殘留資料、燒錄後確認、燒錄進度回饋）。
- v1.2.0：安全強化與站台檢查（loopback 與工具上傳的強化、preflight 檢查模式、固定埠單一實例、測試覆蓋缺口）；測試覆蓋缺口最後在 v1.3.0 結案。
- v1.3.0：交付與封裝（Windows GUI 變體、關閉主控台視窗時的收尾、macOS Gatekeeper、nrfutil 路徑持久化）。
- v1.4.0：v1.3.0 沒有完成而移過來的項目（簽章與 SmartScreen、loopback 與工具來源強化的剩餘項目、整片抹除的剩餘項目），加上之後新增的項目；其中簽章與 SmartScreen 之後移到 v2.1.0，整片抹除的剩餘項目移到 On hold。
- v2.1.0：2.0.0（程式同 1.4.0）之後：留下的實機驗證、配號的已知限制與決定、簽章與 SmartScreen、安全的已知限制、Release 流程與畫面的修正。
- On hold：等外部答覆（目前是韌體端）。

驗收條件以本目錄的 ticket 檔為準，issue 僅作追蹤入口。

## Build

| ID | 標題 | 優先 | 狀態 | Issue | Milestone |
| --- | --- | --- | --- | --- | --- |
| [build-01](build-01-reproducible-build.md) | 可重現的多平台建置腳本 | P1 | done | 無 | 無 |
| [build-02](build-02-version-stamping.md) | 版本戳記嵌入執行檔 | P1 | done | 無 | 無 |

## Package

| ID | 標題 | 優先 | 狀態 | Issue | Milestone |
| --- | --- | --- | --- | --- | --- |
| [package-01](package-01-windows-gui-subsystem.md) | Windows GUI subsystem 消除雙擊黑窗 | P2 | done | #3 | v1.3.0 |
| [package-02](package-02-release-bundles.md) | per-platform release bundle 與 checksum | P1 | done | 無 | 無 |
| [package-03](package-03-macos-gatekeeper.md) | macOS Gatekeeper / 簽章策略 | P3 | done | #7 | v1.3.0 |
| [package-04](package-04-windows-signing.md) | Windows 程式碼簽章 / SmartScreen | P2 | todo | #4 | v2.1.0 |

## Release（GitHub / 版號）

| ID | 標題 | 優先 | 狀態 | Issue | Milestone |
| --- | --- | --- | --- | --- | --- |
| [release-01](release-01-versioning-policy.md) | 版號策略（SemVer + tag + CHANGELOG） | P1 | done | 無 | 無 |
| [release-02](release-02-github-release.md) | GitHub Release 發布流程 | P1 | done | 無 | 無 |
| [release-03](release-03-nrfutil-redistribution-license.md) | nrfutil 內附散布的授權確認與供應鏈 manifest | P1 | done | #2 | v1.4.0 |
| [release-05](release-05-release-smoke-test.md) | Release workflow 以 OS 相符的 runner 對打包後的執行檔做冒煙測試 | P3 | todo | #157 | v2.1.0 |

## Run

| ID | 標題 | 優先 | 狀態 | Issue | Milestone |
| --- | --- | --- | --- | --- | --- |
| [run-01](run-01-preflight-check-mode.md) | 站台 preflight -check 模式 | P2 | done | #5 | v1.2.0 |
| [run-02](run-02-fixed-port-single-instance.md) | 固定埠 single-instance 友善處理 | P3 | done | #8 | v1.2.0 |
| [run-03](run-03-persist-nrfutil-path.md) | nrfutil 路徑持久化 | P3 | done | #9 | v1.3.0 |
| [run-04](run-04-windows-console-close.md) | Windows 關 console 的 graceful shutdown | P3 | done | #10 | v1.3.0 |
| [run-06](run-06-pin-device-version.md) | 安裝 device 命令時固定實測過的版本 | P2 | done | #85 | v1.4.0 |
| [run-07](run-07-gui-log-and-screen-wording.md) | GUI 版記錄檔提到 Ctrl+C、中斷後暫存韌體檔的保留與畫面字樣不符 | P3 | done | #90 | v1.4.0 |
| [run-08](run-08-pin-core-version.md) | 新工站的 nRF Util core 固定版本 | P2 | done | #92 | v1.4.0 |
| [run-09](run-09-page-busy-state-race.md) | 頁面的忙碌狀態會被在途的狀態查詢提前解除，舊的回應也可能蓋掉較新的畫面 | P3 | todo | #122 | v2.1.0 |
| [run-12](run-12-edge-app-window-close.md) | 由 Edge 開的 app 視窗在設定檔被自動登入並另開視窗時，關閉 app 視窗後程式不結束 | P2 | todo | #132 | v2.1.0 |

## Project

| ID | 標題 | 優先 | 狀態 | Issue | Milestone |
| --- | --- | --- | --- | --- | --- |
| [project-01](project-01-project-profiles.md) | 專案設定檔與依專案分頁 | P2 | done | #23 | v1.1.0 |

## Flash

| ID | 標題 | 優先 | 狀態 | Issue | Milestone |
| --- | --- | --- | --- | --- | --- |
| [flash-01](flash-01-side-detection.md) | 從韌體內容分辨 L / R 並自動計數 | P2 | done | #11 | v1.1.0 |
| [flash-02](flash-02-ble-identity-after-flash.md) | 燒錄不同韌體後的廣播與連線差異 | P2 | done | #12 | v1.1.0 |
| [flash-03](flash-03-erase-and-stale-data.md) | 整片抹除的入口與殘留資料 | P1 | todo | #24 | On hold |
| [flash-04](flash-04-flash-progress-feedback.md) | 燒錄期間沒有進度回饋 | P3 | done | #25 | v1.1.0 |
| [flash-05](flash-05-readback-protection.md) | 寫入途中 J-Link 斷電後目標進入讀取保護，錯誤訊息沒有指出處置 | P1 | done | #52 | v1.2.0 |
| [flash-06](flash-06-serial-allocation.md) | 程式負責流水號的配號保存與左右手比對 | P1 | done | #88 | v1.4.0 |
| [flash-08](flash-08-identity-erase-modes-bench.md) | 有裝置識別設定時 ranges 覆寫與 all 完整流程的實機確認 | P2 | todo | #154 | v2.1.0 |
| [flash-09](flash-09-duplicate-serial-on-unreadable-record.md) | 讀不到裝置識別紀錄或換板時，配號可能讓兩片板子同號 | P2 | todo | #155 | v2.1.0 |
| [flash-10](flash-10-serial-record-location.md) | 配號紀錄的位置與換電腦時的搬移未決定 | P3 | todo | #156 | v2.1.0 |

## Test

| ID | 標題 | 優先 | 狀態 | Issue | Milestone |
| --- | --- | --- | --- | --- | --- |
| [test-01](test-01-playwright-functional.md) | Playwright UI 功能測試套件 | P1 | done | 無 | 無 |
| [test-02](test-02-coverage-gaps.md) | 測試覆蓋缺口 | P2 | done | #6 | v1.3.0 |
| [test-03](test-03-unverified-environments.md) | v1.3.0 尚未實機驗證的環境與情境 | P2 | done | #89 | v1.4.0 |
| [test-04](test-04-unverified-after-2.0.0.md) | 2.0.0 尚未實機驗證、台架可做的情境 | P2 | todo | #153 | v2.1.0 |

## Security

| ID | 標題 | 優先 | 狀態 | Issue | Milestone |
| --- | --- | --- | --- | --- | --- |
| [security-01](security-01-loopback-hardening.md) | loopback server 與工具上傳的安全強化 | P1 | done | #1 | v1.4.0 |
| [security-02](security-02-installed-nrfutil-content-check.md) | 安裝好的 nRF Util 執行檔只比對版本、不比對內容 | P3 | todo | #104 | v2.1.0 |
| [security-03](security-03-macos-session-key-access.md) | macOS 上連線金鑰不能當成同機其他帳號的存取控制 | P3 | todo | #158 | v2.1.0 |
