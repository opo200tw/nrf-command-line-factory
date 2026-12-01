# security-01: loopback server 與工具上傳的安全強化

- 階段: Security
- 優先: P1
- 狀態: todo

## 背景
本工具在 127.0.0.1 開一個無認證的本機 HTTP server,並提供上傳可執行檔的端點。三方審查(見 .docs/reviews/2026-07-23-improvement-review.md)指出數個本機攻擊面:惡意網頁可經 CSRF/DNS-rebinding 觸發變更型 API,上傳的檔案會被 chmod 後直接執行,暫存工具路徑固定且可被 symlink 置換。loopback 綁定與隨機埠不等於認證。

2026-12-01 實測確認上述攻擊面仍成立：帶外來 Origin 與 Host 的 POST 被接受；上傳的任意腳本被存成可執行檔並執行；預先放置的 symlink 目標被覆寫並被改成可執行。另外確認了三項審查沒寫到的：
- 監聽位址參數接受對外位址，程式會在對外網卡上監聽；說明寫的是 loopback，但沒有限制。
- 上傳工具的端點是 multipart 表單，跨站表單不需要 DNS rebinding 就能觸發。
- 內附工具的搜尋路徑包含目前工作目錄下的 3rd 資料夾，從含有該資料夾的目錄啟動就會執行裡面的檔案，沒有雜湊檢查。

## 驗收條件
- [ ] 每次啟動產生高熵 session token;所有變更型 API 驗證 token、精確 Origin 與精確 Host,拒絕 cross-site 與 Origin: null
- [x] Host 必須等於實際的 127.0.0.1:<port>,防 DNS rebinding
- [ ] /api/tool 不再無條件執行上傳檔:改為隨包已驗證工具,或僅接受簽章 / allowlisted SHA-256,驗證通過前不執行
- [ ] 暫存工具改用 app 私有 0700 隨機目錄 + 隨機檔名 + O_EXCL,執行前確認為 regular file、owner 與 digest
- [ ] NRFUTIL_PATH override 限定 developer mode 並在 UI 顯示非生產警告;正式版預設只接受已驗證 digest 的絕對路徑,找不到即 fail closed
- [ ] 生產綁定 J-Link fixture serial allowlist;program 前做 identity preflight,不退回「任選唯一裝置」
- [ ] 背景中 2026-12-01 實測補充的三項(監聽位址、跨站 multipart 表單、工作目錄下的 3rd 資料夾)各自決定處理方式並納入本清單
- [ ] CSP 補 frame-ancestors none、object-src none、base-uri none
- [x] 所有外部文字只用 textContent(2026-12-01 確認不成立:前端已只用 textContent 輸出,沒有 HTML 注入點)

## 進度
- 已完成：所有請求驗證精確 Host（必須等於實際監聽的 IP 與埠）；POST 等非 GET／HEAD 請求必須帶有完全相符的 Origin，拒絕 Origin: null、缺少 Origin 與其他來源；GET／HEAD 帶 Origin 時同樣要相符。跨站 multipart 表單因此被擋下。
- 已完成：監聽位址參數只接受 loopback 位址，其他位址拒絕啟動。
- 未完成：session token（第一項的 token 部分）、工作目錄下 3rd 資料夾的處理方式，以及其餘各項。

## 相關
- 檔案: cmd/nrf-factory/main.go
- 依賴: -
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
