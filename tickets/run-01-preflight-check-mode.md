# run-01: 站台 preflight -check 模式

- 階段: Run
- 優先: P2
- 狀態: done

## 背景
目前 preflight 檢查只會在開啟 UI 時執行。站台在 bring-up 階段常常想直接用命令列一次性核對環境是否就緒，不需要每次都開啟完整介面。

2026-12-01 實測補充：
- preflight 的結果不印到主控台。找不到 nrfutil 時服務照樣啟動，關閉後以結束碼 0 結束，問題只出現在狀態 API。
- preflight 只檢查 J-Link 軟體是否安裝與它的版本，不列舉 probe，所以它無法回答「有沒有接上 J-Link」。

## 驗收條件
- [x] 新增 `-check` 旗標，執行時不開啟服務或瀏覽器
- [x] 印出 nrfutil core / device 版本、偵測到的 J-Link，以及 `nrfutil device --version` 回報的 tested 版本（V9.24a 來源）。其中「偵測到的 J-Link」超出現有 preflight 的範圍，會多一個碰 probe 的步驟，需要先決定工站是否允許檢查時碰 probe（碰 probe 由產品負責人 2026-12-02 決定要做；連線一步於 PR 76、燒錄中略過連線於 PR 78 合併，macOS 與 Windows 11 虛擬機的實機驗證見進度）
- [x] 各檢查項目分別顯示 pass/fail
- [x] 只要有任一項缺失，程式以非零 exit code 結束
- [x] `-check` 模式沿用與 UI 啟動時相同的 preflight 邏輯，不重複實作

## 進度

以下依分支 feat/run/check-mode 的程式（cmd/nrf-factory/check.go、main.go）與 check_test.go 核對。

已完成：
- 各項目分別顯示 pass/fail：每個項目印一行，開頭為 `[PASS]` 或 `[FAIL]`，項目依序為 `nrfutil`、`nrfutil device`、`J-Link 軟體`、`J-Link`，最後一行是「檢查通過」或「檢查未通過」。nrfutil 或 device 命令未就緒時，後面的項目仍各印一行 `[FAIL]`，說明為「無法檢查（nrfutil 未就緒）」，不會整段省略。涵蓋測試：TestRunCheckAllPass、TestRunCheckNRFUtilMissing、TestRunCheckDeviceMissing、TestRunCheckJLinkSoftwareMissing、TestRunCheckJLinkEnumeration（共用的斷言逐行檢查前綴）。
- 任一項缺失時非零結束：任一項 `[FAIL]` 時檢查函式回傳失敗，main 以結束碼 1 結束；全部通過時正常返回，結束碼為 0。回傳值由上一條列出的失敗案例測試涵蓋；「回傳失敗即結束碼 1」這一步在 main 內，沒有測試直接驗證，見「待實機確認」。
- 沿用 preflight 邏輯：main 把 UI 啟動時使用的同一個 preflight 函式傳給 -check；preflight 改為額外帶出 nrfutil 路徑、core / device 版本與 J-Link 軟體的檢查結果，UI 使用的就緒判斷與訊息不變。涵蓋測試：TestPreflightFillsCheckFields（以假的 nrfutil 與假的 J-Link 安裝目錄跑真正的 preflight，再接 -check 的輸出比對）。這個測試在 Windows 上跳過，因為假的 nrfutil 是 shell 腳本。J-Link 列舉不屬於 preflight，-check 另有一份呼叫 `nrfutil device list` 的實作，與 UI 偵測流程中的列舉並存。
- `-check` 旗標不開啟服務或瀏覽器：main 在 -check 分支完成檢查後直接結束，位置在清除暫存韌體、載入專案設定、開啟連線埠與啟動瀏覽器之前。涵蓋測試：TestCheckModeDoesNotServeOrOpenBrowser（以真實執行檔帶 `-check` 與一個 loopback 埠、不帶 `-no-browser`，假 nrfutil 分別讓全部通過與缺 device 命令；斷言行程自行結束、結束碼分別為 0 與 1、stdout 為逐項結果加結尾總結行、執行期間與結束後該埠都連不上、瀏覽器設定檔目錄沒有被建立、PATH 上的假 open / xdg-open 沒有被執行）。macOS 的 Chrome / Edge 以絕對路徑尋找，無法換成假程式，所以「沒開瀏覽器」是以設定檔目錄未建立間接證明。只在非 Windows 執行，加 -short 時跳過。

結案前未完成（已於 2026-12-06 收尾補勾）：
- 印出版本與偵測到的 J-Link：輸出內容已實作並有測試（TestRunCheckAllPass、TestRunCheckOmitsUnknownTestedVersion、TestRunCheckJLinkEnumeration）。nrfutil 一行帶路徑與 core 版本，nrfutil device 一行帶 device 版本，J-Link 軟體一行帶安裝版本；`nrfutil device --version` 回報的 tested 版本以 `[INFO] J-Link 建議版本` 一行印出，查不到時省略此行，且只在 device 命令就緒時才查。偵測到的 J-Link 只有恰好一個時為 `[PASS]` 並印出序號；找不到、找到多個或列舉失敗都是 `[FAIL]`。這一條附帶的決策已定案並已實作，等實機驗證後再勾選，見下一節。

碰 probe 的決策：這個分支採用了「-check 在 nrfutil 與 device 命令就緒時，執行 `nrfutil device list --traits jlink --json` 列舉 J-Link probe，逾時上限 30 秒」的做法；它只列舉 probe，不再往下連到目標 MCU，也不讀寫目標。即使 J-Link 軟體檢查失敗，列舉仍會執行（TestRunCheckJLinkSoftwareMissing）。產品負責人 2026-12-02 決定 -check 要實際連一次 J-Link，見下方實機紀錄與實作狀態。

待實機確認：
- 在 Windows 實際執行 -check 時，不開啟服務與瀏覽器，主控台看得到逐行結果。
- 有缺失時程序的結束碼為 1，全部通過時為 0。
- 接上一個 J-Link 時 `J-Link` 一項為 `[PASS]` 並印出序號；沒接、接兩個、probe 被其他程式占用時的輸出。
- 列舉 probe 是否影響正在使用同一個 probe 的其他程式（與上面的決策有關）。
- 以上各項在 Windows 上的部分結果見下方「實機驗證（2026-12-02）」。

實機紀錄（2026-12-01，macOS）：
- 接著 J-Link 時結束碼 0，輸出是 nrfutil、nrfutil device、J-Link 軟體三行 `[PASS]`、一行 `[INFO]` 的 J-Link 建議版本（nrfutil 有回報時才有；2026-12-04 確認安裝的 J-Link 軟體正好是 tested 版時不回報，就沒有這一行）、J-Link 一行 `[PASS]`，最後是「檢查通過」。找不到 nrfutil 時四行 `[FAIL]`、「檢查未通過」、結束碼 1。
- J-Link 列得到但連不上（把它的 USB 埠斷電，或交給虛擬機使用）時，`-check` 的輸出與接著時相同，結束碼 0。原因是只列舉、不開啟 probe。要不要讓 `-check` 實際開啟一次 probe，與上面「工站是否允許檢查時碰 probe」是同一個決定。產品負責人 2026-12-02 決定要做，排在 v1.3.0；在那之前文件列為已知限制。實測（2026-12-02，macOS）沒有找到只開啟 probe、完全不接觸目標的 nrfutil 子命令：能分辨這種情況的子命令都會經 SWD 讀目標的識別資訊，執行後量不到重置或停住核心的痕跡。已照產品負責人選擇的「實際連一次 J-Link」實作，讀取目標識別資訊這一點已在 PR 說明提出。

實作狀態（連線一步已合併於 PR 76，燒錄中略過連線已合併於 PR 78；實機驗證見下方）：
- 前面各項都通過、而且恰好列到一顆 J-Link 時，-check 以 `nrfutil device device-info --serial-number` 加上該序號執行一次，逾時 10 秒，經既有的 nrfutil 執行路徑（行程隔離、隱藏主控台、逾時時結束整棵行程樹）。列到零顆、多顆、nrfutil 未就緒或 J-Link 軟體檢查失敗時不執行；正常啟動、畫面偵測與燒錄流程不變。
- 結果緊接在 J-Link 一行之後印一行，分類規則：成功為 `[PASS]`；逾時、probe 開啟失敗或找不到序號為 `[FAIL]`；符合實測的目標沒上電措辭（Coresight、LOW_VOLTAGE）為 `[INFO]`「目標沒有回應」，不影響結束碼；其餘一律 `[FAIL]`「J-Link 連線檢查失敗」並附上 nrfutil 的訊息（fail closed）。
- 涵蓋測試：check_test.go 的 TestRunCheckJLinkConnect、TestCheckConnectResult，以及既有測試補上的「不執行 device-info」斷言；startup_process_unix_test.go 的兩個 -check 行程層測試；pin_process_unix_test.go 確認正常啟動不執行 device-info。
- 實機驗證（2026-12-02，macOS，nrfutil-device 2.19.1）：板子接著且有電時 0.66 秒通過，之後重置原因暫存器仍為 0、目標未停住；J-Link 列得到但連不上（USB 埠斷電）時 0.66 秒判定無法連線；燒錄中兩次 Ctrl+C 強制停止後立刻檢查，約 4.8 秒後判定無法連線，約 7 秒後恢復通過（2 輪相同）。另一個實例燒錄中執行 -check 會讓那筆燒錄失敗（3 次裡 3 次，-check 約 10.6 秒後連線逾時；目標兩次寫到一半，重燒即恢復），原因是兩個 nrfutil 同時使用同一顆 J-Link。
- 修正（PR 78）：連線之前先看狀態目錄的 inflight 資料夾，有開始時間在燒錄逾時上限再加 1 分鐘內（與殘留暫存韌體檔的清除門檻相同，涵蓋逾時後的收尾）、尚未標記完成的標記時（不論有沒有行程持有）不連線，改印 `[INFO]` 的略過一行，不影響結束碼；判定只讀目錄項目（檔名中的開始時間、大小），不開啟、不改動任何標記。判斷完到連線之間另一個實例仍可能開始燒錄，這個窗口不在 -check 這一側消除，文件寫明不要在燒錄進行中執行 -check。「目標沒有回應」、「連線逾時」與「列得到但無法連線」三行的措辭改為點出 J-Link 可能正被其他程式使用、強制停止後等約 10 秒再檢查。涵蓋測試：check_test.go 的 TestRunCheckSkipsConnectWhileFlashMayBeRunning、inflight_test.go 的 TestInflightActive、inflight_process_unix_test.go 的 TestCheckSkipsConnectWhileAnotherInstanceFlashes、inflight_windows_test.go 的 TestInflightActiveLeavesHeldMarkerToItsHolder。
- 實機驗證（2026-12-02，Windows 11 虛擬機，主控台版，PR 78 之前的 main a62f7cc）：板子接著時 2 次都是「[PASS] J-Link 可連線，目標有回應」（1.02 與 1.11 秒），前後目標沒有被重置或停住；完全沒有 J-Link 時「[FAIL] J-Link：找不到 J-Link」（0.58 秒），沒有連線檢查那一行；另一個只是開著、沒有在寫入的 J-Link 軟體佔用探針時，-check 仍然 PASS（2 次）；「列得到但連不上」在 Windows 虛擬機上做不出來。
- 實機驗證略過連線（2026-12-02，PR 78 合併後的 main ae7ef0a，兩個實例用同一個狀態目錄）：
  - macOS：另一個實例燒錄中執行 6 次，每次都印略過那一行、結束碼 0、0.50 到 0.58 秒；那 6 筆燒錄都成功（12.61 到 12.77 秒，與平常相同）、驗證相符，標記資料夾是空的。修正前同樣做法 3 次都讓燒錄失敗。略過之前的列舉與版本查詢照常執行，沒有影響燒錄。燒錄結束後立刻再檢查 5 次都是 PASS（0.60 到 0.76 秒）。燒錄中把程式硬結束後立刻檢查：略過；等 nrfutil 寫完再檢查仍略過（殘留標記還在）；正常啟動一次（出現未確認燒錄的提示）之後不再略過、PASS。修正後「列得到但無法連線」的措辭實際看到一次（結束碼 1），與程式裡的字串一致。
  - Windows 11 虛擬機，主控台版：燒錄中執行 3 次都略過、結束碼 0（0.69 到 2.0 秒）；三筆燒錄都成功（13.5 到 14.2 秒）、驗證相符；每次燒錄結束後立刻檢查 3 次都是 PASS（0.85 到 1.19 秒）；每次之後標記資料夾是空的，正常重啟沒有多餘的提示。燒錄中強制結束程式後約 0.9 秒檢查：略過；nrfutil 在 9.7 秒後做完，之後再檢查仍略過；正常啟動一次出現提示之後不再略過、PASS。
- 仍未驗證：經 -check 的「不接板子」與「板子沒上電」各落在哪一類；修正後「連線逾時」與「目標沒有回應」兩句的實際輸出（修正後沒有觸發出來）；Windows 上的「列得到但無法連線」；Windows 10；原生 x64 的 Windows（虛擬機是 ARM64 上以模擬執行 x64）。
- 收尾：依 PR 76、PR 78 與上方的實機驗證，2026-12-06 補勾印出版本與偵測到的 J-Link 一項，狀態改為 done。「仍未驗證」一條的後續由 test-03（#89）處理，結果記在該票。

## 相關
- 檔案: cmd/nrf-factory/main.go, docs/INSTALL-AND-RUN.md
- 依賴: -
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
- GitHub issue: 5
