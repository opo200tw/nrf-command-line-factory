# run-02: 固定埠 single-instance 友善處理

- 階段: Run
- 優先: P3
- 狀態: done

## 背景
當使用 `-addr` 指定固定埠且該埠已被佔用（例如程式已經在跑）時，綁定埠失敗後程式直接結束，訊息對現場人員不夠友善，也可能造成重複啟動的困惑。

2026-12-01 實測：
- 沒有 stack trace，只有一行錯誤後以結束碼 1 退出。Windows 上那一行是英文的系統訊息，沒有提示程式可能已在執行。
- preflight 在綁定埠之前執行，所以失敗前還要先等 preflight 跑完。
- 雙開（兩個實例都用預設的隨機埠）不會撞埠，但兩個瀏覽器會共用同一個 profile。
- 正常關閉後也會留下過期的 lock 檔；程式開啟 app 視窗前會清除 lock，清除前沒有確認持有它的行程是否還活著。

## 驗收條件
- [x] 埠被佔用時顯示明確訊息（例如提示可能已在執行中、請關閉舊視窗），取代目前只有一行系統錯誤的輸出
- [x] 埠被佔用的錯誤不必等 preflight 跑完才出現
- [x] 選配：偵測既有實例後改為開啟既有的 URL，或明確拒絕啟動並說明原因
- [x] 決定雙開時的處理方式，結果不得讓兩個瀏覽器共用同一個 profile
- [x] 清除 lock 檔前先確認持有它的行程是否還活著
- [x] 不影響預設的隨機埠啟動行為

## 進度
分支 fix/run/port-in-use-and-single-instance（PR #40）。

- 埠被佔用的訊息：綁定失敗且錯誤是「位址使用中」時，stderr 印出「無法在 <位址> 啟動：這個位址已被使用。nRF Factory 可能已經在執行，請關閉舊的視窗，或改用其他的 -addr。」後以結束碼 1 退出；其他綁定錯誤照舊印系統錯誤。macOS / Linux 以 EADDRINUSE、Windows 以 Winsock 的 WSAEADDRINUSE 判斷。測試：`TestIsAddrInUseDetectsSecondListen`（對同一位址真的綁兩次）、`TestIsAddrInUseRejectsUnrelatedErrors`；CI 的 build-test 與 windows-test 都會跑這兩個測試。
- 不必等 preflight：main.go 已把綁定埠移到 preflight 之前。測試 `TestPortInUseFailsBeforePreflight` 先自行佔住一個 loopback 埠，再以真實執行檔帶 `-no-browser -addr <該埠>` 啟動，nrfutil 指向一被執行就留下紀錄的假工具，斷言結束碼為 1、stderr 含埠被佔用的訊息、且假 nrfutil 從未被執行；把綁定埠移到 preflight 之後時這個測試會失敗。只在非 Windows 執行（假 nrfutil 是 shell 腳本），加 -short 時跳過。
- 選配，採用「拒絕啟動並說明原因」，不開啟既有網址：要開 app 視窗時（沒有 `-no-browser`），啟動先檢查瀏覽器設定檔是否被活著的實例持有，是的話 stderr 印出「nRF Factory 已經在執行（瀏覽器設定檔使用中）。請關閉舊的視窗後再啟動。」並以結束碼 1 退出。原因（commit 訊息與 PR #40 說明）：一個工站只有一顆 J-Link，不需要第二個實例。
- 雙開處理：同上，第二個要開 app 視窗的實例在設定檔被持有時被拒絕，因此兩個瀏覽器不會共用同一個 profile；即使兩個實例都用預設的隨機埠也一樣。判斷方式：macOS / Linux 讀設定檔內 SingletonLock 指向的主機名與 pid，同一台主機且該 pid 還活著才算使用中；Windows 以讀寫模式開設定檔內的 lockfile，遇到共享違規才算使用中。測試：`TestProfileInUse`（活著的行程、已結束的行程、其他主機、格式錯誤、沒有 lock、一般檔案）、`TestProfileInUseWhileLockfileHeldExclusively`、`TestProfileInUseWithoutLockfile`（後兩者只在 Windows 編譯，由 CI windows-test 執行）。
- lock 檔清除前確認行程存活：清除 Singleton 系列檔的函式本身未改，仍無條件刪除；但啟動流程在走到開 app 視窗之前，已先做上一條的存活檢查，持有者還活著就直接退出，所以只有過期的 lock 會被清掉。測試同上一條（已結束的 pid 判定為未使用）。注意存活檢查與實際清除之間隔著 preflight 與專案載入，兩者不是同一個步驟。
- 預設隨機埠：預設值仍是 `127.0.0.1:0`，綁定邏輯只搬了位置。以真實執行檔啟動、帶 `-no-browser -addr 127.0.0.1:0` 的測試 `TestCtrlCWhileIdleExitsCleanly`、`TestCtrlCOnceWaitsForRunningFlash`、`TestCtrlCTwiceKillsRunningFlash` 都走這條路徑（只在非 Windows、且沒有加 -short 時執行）。這些測試都帶 `-no-browser`，所以不涵蓋設定檔檢查。

## 待實機確認
- Windows 與 macOS 上，同埠第二個實例在真實 console 看到的訊息與結束碼（Windows console 的中文顯示也一併確認）。
- 預設埠下，第二個要開 app 視窗的實例被拒絕；舊實例結束後可以正常啟動。
- 前一次被強制結束而留下的 lock 不會誤擋下一次啟動。
- Windows 上真的 Chrome / Edge 執行時，lockfile 確實以不共享寫入的方式開著（目前只用測試自己開的獨佔 handle 模擬）。
- 綁定埠失敗確實在 preflight 之前出現（可順便補上第二條驗收條件的證據）。

## 相關
- 檔案: cmd/nrf-factory/main.go, cmd/nrf-factory/browser.go
- 依賴: -
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
