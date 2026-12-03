# run-06: 安裝 device 命令時固定實測過的版本

- 階段: Run
- 優先: P2
- 狀態: todo

## 背景
畫面上的「安裝 device 命令」原本執行不帶版本的 `nrfutil install device`，新工站會裝到當下最新的 nrfutil-device（2026-12-02 實測拿到 2.23.3），而實機驗證過的只有 2.19.1（macOS）與 2.19.4（Windows 11 虛擬機）。產品負責人 2026-12-03 決定：安裝時指定實測過的版本，先取 2.19.4（產線目標是 Windows），之後每次實機驗過新版再更新。nrfutil install 的參數格式是 `name[=version]`。

已經裝了其他版本 device 命令的工站不會被改動，程式也不會提示；不加 `--force`，也不分平台各自固定版本。

## 驗收條件
- [x] 「安裝 device 命令」執行的指令帶固定版本 `device=2.19.4`（自動測試涵蓋傳給 nrfutil 的參數）
- [x] docs/INSTALL-AND-RUN.md 的 A.1、A.2 與實際行為一致
- [ ] 新工站從空的安裝目錄開始，以「安裝 device 命令」安裝後 device 版本是 2.19.4（Windows 與 macOS 的實機或虛擬機驗證，尚未做）

## 進度
- 2026-12-03：程式改為安裝 cmd/nrf-factory/main.go 的 testedDeviceVersion 常數指定的版本，畫面訊息與缺少 device 命令的提示都帶版本；README.md、docs/INSTALL-AND-RUN.md、docs/TESTING.md 與 CHANGELOG.md 已同步。更新固定版本的步驟記在 docs/TESTING.md 第三層。
- 2026-12-03，macOS：以內附的 nrfutil 8.2.0 的副本、新的空安裝目錄執行 `nrfutil install device=2.19.4`，成功（11.9 秒），裝到的是 nrfutil-device 2.19.4，清單上只有這一個命令；副本的雜湊、大小與修改時間前後相同。這只確認 macOS 上拿得到這個版本與指令寫法，不是經過畫面按鈕，也還沒有用它燒錄；第三條驗收條件仍不勾。

## 相關
- 檔案: cmd/nrf-factory/main.go
- 依賴: -
- Issue: #85
