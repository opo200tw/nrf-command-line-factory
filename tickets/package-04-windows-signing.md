# package-04: Windows 程式碼簽章 / SmartScreen

- 階段: Package
- 優先: P2
- 狀態: todo

## 背景
從網路下載的檔案會帶有 Mark-of-the-Web 標記，依 MOTW 機制，未簽章的 exe 預期會被 Windows SmartScreen 攔截，需要「解除封鎖」或 Run anyway 類操作才能直接執行。

2026-12-01 實測：
- 執行檔未簽章；內附的 nrfutil.exe 有 Nordic 的有效簽章。
- 經共享資料夾複製的檔案不帶 Mark-of-the-Web。
- 用檔案總管內建的解壓，會把 zip 的標記傳給 zip 內所有檔案，包含內附的 nrfutil.exe；用 Expand-Archive 解壓則不會。所以說明文件應改成先對 zip 解除封鎖再解壓，而不是解壓後逐一處理執行檔。
- 在測試用的 VM 上，帶標記的執行檔沒有跳出任何警告。但測試帳號是已提權的系統管理員、標記是手寫的，不能代表產線。

決策：採方向 (b)，不簽章。目前沒有 code signing 憑證；之後取得憑證再另開一張處理簽章流程。

## 驗收條件
- [x] 評估以下兩個方向：(a) 購置 code signing 憑證為 exe 簽章以消除 SmartScreen 攔截、(b) 不簽章並在文件中清楚說明解除封鎖操作（先對下載的 zip 解除封鎖再解壓）
- [x] 決策並記錄
- [ ] 以一般操作員帳號、真正從網路下載的 zip，在產線同型的 Windows 上驗證是否會被攔截（目前仍待驗證）
- [ ] 更新 README 與 docs/INSTALL-AND-RUN.md 的產線說明（先對 zip 解除封鎖再解壓，以及仍被攔下時的操作），內容需對齊實測結果

## 進度
- GitHub issue 4 一度結案時沒有留下理由，之後重新開啟並排進 v2.1.0：以一般操作員帳號、真正從網路下載的 zip 驗證 SmartScreen 一項還沒做，README 與 docs/INSTALL-AND-RUN.md 仍寫尚未驗證；若決定不驗證，寫明理由後再結案。

## 相關
- 檔案: README.md
- 依賴: package-02
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
- GitHub issue: 4
