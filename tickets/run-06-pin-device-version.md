# run-06: 安裝 device 命令時固定實測過的版本

- 階段: Run
- 優先: P2
- 狀態: done

## 背景
畫面上的「安裝 device 命令」原本執行不帶版本的 `nrfutil install device`，新工站會裝到當下最新的 nrfutil-device（2026-12-02 實測拿到 2.23.3），而實機驗證過的只有 2.19.1（macOS）與 2.19.4（Windows 11 虛擬機）。產品負責人 2026-12-03 決定：安裝時指定實測過的版本，先取 2.19.4（產線目標是 Windows），之後每次實機驗過新版再更新。nrfutil install 的參數格式是 `name[=version]`。

已經裝了其他版本 device 命令的工站不會被改動，程式也不會提示；不加 `--force`，也不分平台各自固定版本。

## 驗收條件
- [x] 「安裝 device 命令」執行的指令帶固定版本 `device=2.19.4`（自動測試涵蓋傳給 nrfutil 的參數）
- [x] docs/INSTALL-AND-RUN.md 的 A.1、A.2 與實際行為一致
- [x] 新工站從空的安裝目錄開始，以「安裝 device 命令」安裝後 device 版本是 2.19.4（2026-12-03：Windows 上經程式的安裝 API 從空目錄安裝成功，裝到 2.19.4；Windows 11 虛擬機上按畫面按鈕，沒有外網的那一輪是失敗路徑，之後在有外網的虛擬機以 main cbd8393 的建置做過成功路徑、通過；細節見進度）

## 進度
- 2026-12-03：程式改為安裝 cmd/nrf-factory/main.go 的 testedDeviceVersion 常數指定的版本，畫面訊息與缺少 device 命令的提示都帶版本；README.md、docs/INSTALL-AND-RUN.md、docs/TESTING.md 與 CHANGELOG.md 已同步。更新固定版本的步驟記在 docs/TESTING.md 第三層。
- 2026-12-03，macOS：以內附的 nrfutil 的副本、新的空安裝目錄執行 `nrfutil install device=2.19.4`，成功（11.9 秒），裝到的是 nrfutil-device 2.19.4，清單上只有這一個命令；副本的雜湊、大小與修改時間前後相同。這只確認 macOS 上拿得到這個版本與指令寫法，不是經過畫面按鈕。同一天以這個隔離目錄裡的 2.19.4 在 macOS 上執行 `-check` 並燒錄 R、L 各一次，都通過（13.7 與 13.6 秒）。
- 2026-12-03，Windows（GitHub 代管的 runner，Windows Server 組建 10.0.26100，x64，非互動，沒有 J-Link 軟體與硬體）：以 ba918eb 的 `make dist` 主控台版加上內附的 nrfutil.exe，從不存在的安裝目錄開始。安裝前 `-check` 顯示「缺少 nrfutil device command；請執行 nrfutil install device=2.19.4」；對程式的安裝 API 送出要求（與畫面按鈕走同一段程式），串流第一筆是「安裝 nrfutil device 命令（2.19.4）…」，約 6.5 秒後「device 命令安裝完成」；之後 `nrfutil list` 與 `-check` 都顯示 nrfutil-device 2.19.4，內附 nrfutil.exe 的雜湊、大小與修改時間前後相同。對照：同一輪以不固定版本的建置安裝，裝到的是 2.23.3。內附的 nrfutil 執行檔在空的安裝目錄下自行取得的 nRF Util core 是 9.0.0，不是先前工站上的 8.2.0。
- 2026-12-03，Windows 11 虛擬機（互動桌面，ef60b99 的測試建置，虛擬機沒有外網）：按畫面的「安裝 device 命令」，燒錄軌跡出現「安裝 nrfutil device 命令（2.19.4）…」，行程取樣到的實際命令列是 install device=2.19.4，因為連不上網路而以「安裝失敗：exit status 1」結束，狀態維持未就緒；安裝目錄全空又沒有外網時，工具狀態顯示的是「nrfutil 無法執行」。按畫面按鈕的成功路徑在同一天另以 main cbd8393 的建置、在有外網的 Windows 11 虛擬機與隔離的空安裝目錄做過，通過：約 14 秒裝到 2.19.4。

## 相關
- 檔案: cmd/nrf-factory/main.go
- 依賴: -
- Issue: #85
