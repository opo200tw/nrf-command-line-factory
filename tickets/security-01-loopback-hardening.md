# security-01: loopback server 與工具上傳的安全強化

- 階段: Security
- 優先: P1
- 狀態: done

公開版說明：這張 ticket 放在公開 repo，尚未修正的項目只保留標題與狀態，省略弱點細節、利用方式與驗證步驟；各項修正合併後再補回細節。

## 背景
本工具在 127.0.0.1 開一個本機 HTTP server，並提供在畫面上指定 nrfutil 執行檔的功能。loopback 綁定與隨機埠不等於認證。三方審查（見 .docs/reviews/2026-07-23-improvement-review.md）與 2026-12-01 的實測（見 .docs/reviews/2026-12-01-hardware-test-and-gaps.md）指出數個本機攻擊面。已修正的項目與原本的暴露：

- 跨站請求與 DNS rebinding：原本沒有 Host 與 Origin 檢查，2026-12-01 實測帶外來 Origin 與 Host 的 POST 被接受；上傳工具是 multipart 表單，跨站表單不需要 DNS rebinding 就能送出。PR #54 修正。
- 監聽位址參數接受對外位址，程式會在對外網卡上監聽；說明寫的是 loopback，但沒有限制。PR #54 修正。
- 內附工具的搜尋路徑包含目前工作目錄下的 3rd 資料夾，從含有該資料夾的目錄啟動就會執行裡面的檔案。PR #48 修正。
- 上傳工具存在暫存目錄下的固定檔名，會跟隨預先放置的 symlink 並把目標改成可執行。PR #59 修正。
- 首頁的 CSP 沒有 frame-ancestors、object-src 與 base-uri 的限制。PR #49 修正。

## 驗收條件
- [x] Host 必須等於實際監聽的位址，防 DNS rebinding（PR #54）
- [x] 會改變狀態的請求驗證精確的 Origin，拒絕跨站請求、Origin: null 與缺少 Origin（PR #54）
- [x] 本機其他帳號對服務的存取控制（每次啟動的連線金鑰）：已合併於 PR 58。勾選依據（2026-12-05 第七批，Windows 11 虛擬機）：操作員以內建 Administrator 帳號執行 GUI 版，新建的標準本機帳號同時登入，從檔案、行程、網路三方面都拿不到操作員那次啟動的連線金鑰；`/api/state` 不帶金鑰、帶錯金鑰都回 403「連線金鑰不符：請用程式開啟的視窗，或主控台印出的完整網址（含 # 之後）；程式重啟後要用新網址」，以金鑰字串全文搜尋 C:\Users\Public、C:\ProgramData、C:\Windows\Temp 與標準帳號的使用者資料夾，命中都是 0（操作員的記錄檔有命中，證明搜尋有效）。限制：虛擬機只有一個標準帳號；攻擊方是標準帳號、操作員是內建 Administrator；兩個標準帳號之間沒有測。條件與細節見 docs/TESTING.md 總表的「Windows 上以另一個一般帳號確認取不到操作員那一次啟動的連線金鑰」一列；追蹤於 #89
- [x] 監聽位址只接受 loopback（PR #54）
- [x] 內附工具不再搜尋工作目錄下的 3rd 資料夾（PR #48）
- [x] 背景中 2026-12-01 實測補充的三項（監聽位址、跨站 multipart 表單、工作目錄下的 3rd 資料夾）各自決定處理方式並處理（PR #54、PR #54、PR #48）
- [x] CSP 補 frame-ancestors none、object-src none、base-uri none（PR #49）
- [x] 暫存工具改用 app 私有的隨機目錄、隨機檔名並以 O_EXCL 建立，採用前確認一次為 regular file、擁有者與內容雜湊（PR #59；Windows 不檢查擁有者，依賴 TEMP 是該帳號自己的目錄）
- [x] 上傳工具的執行條件：產品負責人 2026-12-02 決定只在 -dev 開放（設計文件 .docs/plans/security-01-run-03-design.md 的 D1，形式見 D2），已合併於 PR 69；2026-12-02 Windows 11 虛擬機實測見進度的開發者模式一項
- [x] NRFUTIL_PATH 與正式版的工具來源：產品負責人 2026-12-02 決定（設計文件的 D3、D4、D5），實作已合併於 PR 69 與 PR 74；D4 要求的內附 3rd 雜湊驗證（設計文件的 PR-I）已合併於 PR 84。勾選依據（2026-12-03）：內附雜湊在 Windows 11 虛擬機上以 GUI 版與主控台版實機驗證，成功安裝 device 命令之後內附檔不變另在 GitHub 代管的 x64 Windows runner 上確認，細節見進度；先前只有自動測試與 macOS 上的建置產物實測
- [x] 生產工站綁定 J-Link 序號：不做。產品負責人 2026-12-02 決定 v1.3.0 不做，2026-12-04 決定不需要綁定（設計文件的 D6）；這一項以「決定不做」結案，程式沒有這個功能
- [x] 所有外部文字只用 textContent（2026-12-01 確認不成立：前端已只用 textContent 輸出，沒有 HTML 注入點）

## 進度
- 已完成（PR #48）：內附工具只找執行檔旁與上一層的 3rd，不再搜尋工作目錄。
- 已完成（PR #49）：首頁的 CSP 加上 object-src、base-uri、frame-ancestors 與 form-action 皆為 none，img-src 只允許同源，並加上 Referrer-Policy no-referrer。
- 已完成（PR #59）：上傳的檔案存在程式第一次上傳時建立的私有暫存目錄（Unix 為 0700），檔名隨機、以 O_EXCL 建立，副檔名固定（Windows 為 .exe，其他平台沒有），不再沿用上傳檔的副檔名，也不再無條件 chmod 成 0755。開頭不是本平台執行檔格式（Windows 為 MZ、macOS 為 Mach-O、Linux 為 ELF）的上傳回 400「不是 nrfutil 執行檔」。採用前確認一次是 regular file、擁有者是目前帳號、內容雜湊與寫入時相同。採用新工具後刪除前一份上傳；程式結束時刪除整個目錄；啟動時清掉舊版固定檔名 nrf-factory-nrfutil 與 nrf-factory-nrfutil.exe（只刪 regular file）。
- 已完成（PR #54）：所有請求驗證精確 Host（必須等於實際監聽的 IP 與埠）；GET 以外的請求必須帶有完全相符的 Origin，拒絕 Origin: null、缺少 Origin 與其他來源；GET 帶 Origin 時同樣要相符。跨站 multipart 表單因此被擋下。監聽位址參數只接受 loopback 位址與 localhost，也不接受埠 80，其他位址拒絕啟動；開始監聽之後再確認一次實際位址是 loopback。
- 連線金鑰：已合併於 PR 58（產品負責人 2026-12-01 決定不進 v1.2.0，v1.3.0 也沒有包含）。PR 58 的實作內容：每次啟動以 crypto/rand 產生 32 bytes 的 session token，放在印出網址的 # 之後交給畫面；`/api/` 下的所有請求（包含 GET /api/state）都必須以 X-NRF-Factory-Token 標頭帶上相符的 token，否則回 403，畫面顯示連線金鑰不符。`/` 只驗 Host。
- 已知限制：連線金鑰在 macOS 上擋不住同一台電腦的其他帳號，所以它目前不能當成同機其他帳號的存取控制。Windows 上 2026-12-05 在虛擬機實測，另一個標準帳號拿不到內建 Administrator 帳號那次啟動的連線金鑰；兩個標準帳號之間沒有測。退回系統預設瀏覽器開啟時，網址會留在該瀏覽器的歷史紀錄；金鑰每次啟動都換新，舊的沒有用處。
- 已決定（產品負責人 2026-12-03）：連線金鑰隨啟動網址寫進記錄檔，維持現狀，列在 CHANGELOG 的 Known issues。
- 開發者模式（產品負責人 2026-12-02 決定，設計文件的 D1、D2、D3）：已合併於 PR 69。新增執行時旗標 -dev；畫面上傳 nrfutil 與 NRFUTIL_PATH 只在 -dev 有效，其他時候上傳回 403、NRFUTIL_PATH 被忽略並提示。這是上傳執行條件與工具來源兩項的第一步。Windows 實機驗證（2026-12-02，Windows 11 虛擬機，main 41784b3 建置的主控台版）：正式模式的畫面沒有指定 nrfutil 的選取與橫幅，直接呼叫上傳的 API 回 403，設了 NRFUTIL_PATH 時主控台與畫面都有「已忽略 NRFUTIL_PATH（需 -dev）」；加 -dev 後有橫幅與選取，上傳 nrfutil 後偵測與燒錄成功。這只記開發者模式的閘門；那一版的正式模式仍採用 PATH，之後的 main 已不採用。
- 正式版的工具來源（產品負責人 2026-12-02 決定，設計文件的 D4、D5）：已合併於 PR 74。正式模式只採用工程師以 -set-nrfutil 釘選的 nrfutil（路徑加 SHA-256，存在帳號的設定檔）與內附的 3rd，PATH 上的 nrfutil 只在 -dev 採用；釘選的檔雜湊不符或設定檔壞掉時 fail closed，燒錄、偵測與安裝 device 命令回 409，不執行任何 nrfutil；沒有任何 HTTP API 能寫設定檔。
- 內附 3rd 的雜湊驗證（設計文件 PR-I）：已合併於 PR 84。make dist 在建置時把各平台內附 nrfutil 的 SHA-256 嵌入執行檔；正式版採用內附的那份之前先比對，不符或無法讀取時 fail closed（同一句「已被更換」訊息、409），不回退到 PATH，-dev 也一樣，-check 與記錄檔標出「內附（3rd/），未採用」。開發版建置（沒有嵌入雜湊）不比對。和釘選的一樣只在啟動時比對一次。macOS 上以 make dist 的產物實測過相符時採用、改一個位元組後擋下；Windows 11 虛擬機上 2026-12-03 實測過採用、擋下、以 -set-nrfutil 恢復與燒錄後仍採用，成功安裝 device 命令之後內附檔不變這一點，虛擬機沒有外網做不了，改在 GitHub 代管的 Windows runner 確認（Windows Server 組建 10.0.26100，x64，非互動，沒有 J-Link；227c93c 的 make dist 主控台版，從不存在的安裝目錄開始，經程式的安裝 API）：安裝成功，內附 nrfutil.exe 的雜湊、大小與修改時間前後相同，重新執行 -check 與重新啟動後仍是「nrfutil 來源：內附（3rd/）」、沒有被擋下。
- PR #59 的已知限制（操作面）：
  - 強制停止或行程被結束（例如被系統殺掉）時可能留下專用目錄，啟動時不清，因為無法確認它不屬於另一個仍在執行的實例。
  - 啟動時會刪除舊版固定檔名的副本；同一台電腦上若還有舊版程式在執行並用著那個副本，它下一次燒錄會找不到工具。

## 相關
- 檔案: cmd/nrf-factory/main.go、cmd/nrf-factory/guard.go
- 依賴: -
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
