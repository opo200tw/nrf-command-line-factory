# release-03: nrfutil 內附散布的授權確認與供應鏈 manifest

- 階段: Release
- 優先: P1
- 狀態: done

## 背景
源自三方審查（見 .docs/reviews/2026-07-23-improvement-review.md）。PLAN.md 最初明文「nrfutil、device command 與 SEGGER J-Link 皆不嵌入(各帶 Nordic／SEGGER 授權,不由本程式重散布)」。v0.1.2 的變更「Bundle nrfutil in 3rd/ and auto-use it」把 nrfutil 內附進 release zip 並自動採用,實質推翻了這條以授權為由的設計原則,但沒有任何 ticket 記錄授權重新評估,PLAN.md 相關段落也未更新。此外 3rd/ 的二進位以一般 blob 提交,缺來源/版本/雜湊/授權的可稽核 manifest。

2026-12-01 實測發現,問題比上面寫的嚴重:
- 本機安裝的同版 nrfutil core 與 device 隨附的授權檔是 Nordic 1-Clause,條款寫明只能以二進位形式使用且不得重散布。這個 repo 是公開的,而且兩個二進位直接進了版控,等於已在公開散布。這份條款取自本機安裝的同版 nrfutil,不是 3rd/ 內的檔案本身;Nordic 官方網頁的條款與是否另有書面許可尚未查證。
- 內附的只有 core。device 子命令裝在使用者家目錄下,與系統上其他 nrfutil 共用。
- Windows 版 nrfutil.exe 的版本無法從檔案本身得知,repo 內也沒有記錄。
- README、PLAN、INSTALL-AND-RUN 對是否內附 nrfutil 互相矛盾。

## 驗收條件
- [x] 確認 nRF Util 的授權條款是否允許以此方式重新散布(查證 Nordic 官方條款與是否有書面許可,並涵蓋已進版控的二進位);結論寫入 .docs/decisions/
  - 結論:條文不允許、未取得 Nordic 書面許可、產品負責人於 2026-12-01 決定所有版本維持內附並承擔風險。見 .docs/decisions/2026-12-01-nrfutil-redistribution.md。
- [x] 依結論更新 PLAN.md、README 與 docs/INSTALL-AND-RUN.md 相關段落(三者一致,不留與現況矛盾的敘述)
- [x] release zip 附上 nrfutil 的 license / NOTICE
- [x] 為 3rd/ 二進位加入 machine-readable manifest(upstream 來源、版本、SHA-256、簽章驗證方式、license),CI 比對實際檔案 digest
- [x] 評估 3rd/ 二進位改用 git-lfs 管理(僅解儲存,不提供 authenticity)

## 進度
- 授權查證結果與決定寫在 .docs/decisions/2026-12-01-nrfutil-redistribution.md。
- 更正上方背景:3rd/ 內的兩個檔案是 nrfutil 執行檔(launcher)1.4.0(建置代號 5515776),以 SHA-256 對到 Nordic 檔案伺服器上帶版本號的官方檔案。8.2.0 是本機家目錄下由 launcher 安裝的 nRF Util core 版本,不是內附檔的版本。
- 文件已依決定更新:三份文件都說明 release zip 內附 nrfutil 執行檔(launcher)、指向 3rd/MANIFEST.json 與 3rd/NOTICE,授權評估與決定指向決策紀錄。
- git-lfs 結論(2026-12-01,當時 3rd/ 只有兩個啟動器;加入套件檔後的決定見下方 2026-12-03 那一行):3rd/ 兩個檔案約 11.2 MiB 與 5.7 MiB(位元組數見 3rd/MANIFEST.json),只在升版時變動。git-lfs 只省儲存庫體積,真實性由 manifest 的 SHA-256 與 CI 比對負責,卻會讓每個 clone 與 CI runner 都需要 git-lfs。建議現階段不改用;升版變頻繁再改用。
- 2026-12-03：PR 47 已合併；產品負責人 2026-12-03 再次確認繼續內附（issue #93 已關閉）。
- 2026-12-03：產品負責人決定另外內附 nRF Util core 8.2.0 與 device 2.19.4 的套件檔並承擔授權風險；套件檔內 licenses.json 的查證結果、條文逐條的意思與 3rd/NOTICE 的延伸寫在決策紀錄新增的一節。產品負責人同日決定套件檔不用 git-lfs、直接進 git，3rd/NOTICE 指向套件檔內的授權檔而不轉載條文。

## 相關
- 檔案: PLAN.md, README.md, docs/INSTALL-AND-RUN.md, Makefile, 3rd/
- 依賴: -
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
