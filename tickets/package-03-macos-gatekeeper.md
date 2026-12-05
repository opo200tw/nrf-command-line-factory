# package-03: macOS Gatekeeper / 簽章策略

- 階段: Package
- 優先: P3
- 狀態: done

## 背景
目前的 macOS 執行檔沒有 Developer ID 簽章，也未 notarize。從網路下載的副本帶有 quarantine 屬性，可以用 xattr 指令清掉，或在 Finder 雙擊被擋後按「完成」，再到系統設定的「隱私權與安全性」按「仍要打開」放行（之後程式在一個 Terminal 視窗裡執行）；這兩個做法已寫在 README 與 docs/INSTALL-AND-RUN.md 裡。

決策：採方向 (a)，維持未簽章。沒有 Apple Developer ID，而且 macOS 版只供開發與驗證使用，產線平台是 Windows。之後取得 Developer ID 再重開。

2026-12-01 實測：
- 執行檔不是完全未簽章，已有 linker 自動加上的 ad-hoc 簽章；spctl 的判定是拒絕，沒有 notarization。
- 從 shell 執行帶 quarantine 的副本不會被擋。
- 程式已會自動清掉內附 nrfutil 的 quarantine 屬性。

## 驗收條件
- [x] 評估並決策以下三個方向之一：(a) 維持未簽章並在文件中說明 xattr 操作、(b) 採用 ad-hoc codesign、(c) 採用 Developer ID 簽章並送 notarize
- 若採用簽章方案，記錄所用憑證與 codesign / notarytool 的操作步驟（未採用簽章方案，不適用）
- [x] 更新 README 與 docs/INSTALL-AND-RUN.md 反映最終決策

## 進度
- 2026-12-05：從 Finder 雙擊帶隔離屬性的執行檔（main b1bc290 的 release zip，隔離屬性手動加上，以 open 走與 Finder 雙擊同一條路）會被 Gatekeeper 擋下：對話框標題「未打開「nrf-factory-darwin-arm64」」，按鈕是「完成」與預設的「丟到垃圾桶」，沒有打開的按鈕。在系統設定的「隱私權與安全性」按「仍要打開」放行後，程式在一個 Terminal 視窗裡啟動並開了 app 視窗；放行後同一份檔案再開是否不再詢問沒有驗證。README 與 docs/INSTALL-AND-RUN.md 改為推薦這條路與 xattr，不再寫右鍵開啟。細節見 docs/TESTING.md 第三層「macOS：從下載的 zip」一條。

## 相關
- 檔案: README.md, docs/INSTALL-AND-RUN.md
- 依賴: package-02
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
