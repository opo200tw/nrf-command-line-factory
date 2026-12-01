# security-01: loopback server 與工具上傳的安全強化

- 階段: Security
- 優先: P1
- 狀態: todo

## 背景
本工具在 127.0.0.1 開一個無認證的本機 HTTP server,並提供上傳可執行檔的端點。三方審查(見 .docs/reviews/2026-07-23-improvement-review.md)指出數個本機攻擊面:惡意網頁可經 CSRF/DNS-rebinding 觸發變更型 API,上傳的檔案會被 chmod 後直接執行,暫存工具路徑固定且可被 symlink 置換。loopback 綁定與隨機埠不等於認證。

2026-12-01 實測確認上述攻擊面仍成立：帶外來 Origin 與 Host 的 POST 被接受；上傳的任意腳本被存成可執行檔並執行；預先放置的 symlink 目標被覆寫並被改成可執行。另外確認了三項審查沒寫到的：
- 監聽位址參數接受對外位址，程式會在對外網卡上監聽；說明寫的是 loopback，但沒有限制。
- 上傳工具的端點是 multipart 表單，跨站表單不需要 DNS rebinding 就能觸發。
- 內附工具的搜尋路徑曾包含目前工作目錄下的 3rd 資料夾，從含有該資料夾的目錄啟動就會執行裡面的檔案，沒有雜湊檢查；現已不再搜尋工作目錄，只找真實執行檔旁與上一層的 3rd（由修正 PR 48 處理）。

## 驗收條件
- [ ] 每次啟動產生高熵 session token;所有變更型 API 驗證 token、精確 Origin 與精確 Host,拒絕 cross-site 與 Origin: null
- [x] Host 必須等於實際的 127.0.0.1:<port>,防 DNS rebinding
- [ ] /api/tool 不再無條件執行上傳檔:改為隨包已驗證工具,或僅接受簽章 / allowlisted SHA-256,驗證通過前不執行
- [x] 暫存工具改用 app 私有 0700 隨機目錄 + 隨機檔名 + O_EXCL,採用前確認一次為 regular file、owner 與 digest(Windows 不檢查擁有者,依賴 TEMP 是該帳號自己的目錄;TEMP 被設成共用目錄時不成立)
- [ ] NRFUTIL_PATH override 限定 developer mode 並在 UI 顯示非生產警告;正式版預設只接受已驗證 digest 的絕對路徑,找不到即 fail closed
- [ ] 生產綁定 J-Link fixture serial allowlist;program 前做 identity preflight,不退回「任選唯一裝置」
- [ ] 背景中 2026-12-01 實測補充的三項(監聽位址、跨站 multipart 表單、工作目錄下的 3rd 資料夾)各自決定處理方式並納入本清單
- [x] 內附工具不再搜尋工作目錄下的 3rd 資料夾(PR 48)
- [ ] CSP 補 frame-ancestors none、object-src none、base-uri none
- [x] 所有外部文字只用 textContent(2026-12-01 確認不成立:前端已只用 textContent 輸出,沒有 HTML 注入點)

## 進度
- 上傳工具改存私有目錄:上傳的檔案存在程式第一次上傳時建立的私有暫存目錄(Unix 為 0700),檔名隨機、以 O_EXCL 建立,副檔名固定(Windows 為 .exe,其他平台沒有),不再沿用上傳檔的副檔名,也不再無條件 chmod 成 0755。開頭不是本平台執行檔格式(Windows 為 MZ、macOS 為 Mach-O、Linux 為 ELF)的上傳回 400「不是 nrfutil 執行檔」,不執行。採用前確認一次是 regular file、擁有者是目前帳號(Windows 不做擁有者檢查,依賴 TEMP 是該帳號自己的目錄;TEMP 被設成共用目錄時不成立)且內容雜湊與寫入時相同;之後的偵測、安裝、燒錄直接執行已採用的檔,不再重新驗證,依賴目錄只有本人可寫。採用新工具後刪除前一份上傳;程式結束時刪除整個目錄;啟動時清掉舊版固定檔名 nrf-factory-nrfutil 與 nrf-factory-nrfutil.exe(只刪 regular file)。「不再無條件執行」那一項仍未完成。
- 已知限制:
  - 強制停止或行程被結束(例如被系統殺掉)時可能留下專用目錄,啟動時不清,因為無法確認它不屬於另一個仍在執行的實例。
  - 啟動時會刪除舊版固定檔名的副本;同一台電腦上若還有舊版程式在執行並用著那個副本,它下一次燒錄會找不到工具。
  - probe 回報工具不可用時仍會採用新上傳的檔(與先前行為相同)。
  - 格式檢查只是縱深防護,任何通過檔頭檢查的本平台執行檔仍會被執行。
- 已完成：所有請求驗證精確 Host（必須等於實際監聽的 IP 與埠）；POST 等非 GET 請求必須帶有完全相符的 Origin，拒絕 Origin: null、缺少 Origin 與其他來源；GET 帶 Origin 時同樣要相符。跨站 multipart 表單因此被擋下。
- 已完成：監聽位址參數只接受 loopback 位址，其他位址拒絕啟動。
- 未完成：session token（第一項的 token 部分），以及其餘各項。

## 相關
- 檔案: cmd/nrf-factory/main.go
- 依賴: -
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
