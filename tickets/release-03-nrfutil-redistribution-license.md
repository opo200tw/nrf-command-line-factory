# release-03: nrfutil 內附散布的授權確認與供應鏈 manifest

- 階段: Release
- 優先: P1
- 狀態: todo

## 背景
源自三方審查（見 .docs/reviews/2026-07-23-improvement-review.md）。PLAN.md 最初明文「nrfutil、device command 與 SEGGER J-Link 皆不嵌入(各帶 Nordic／SEGGER 授權,不由本程式重散布)」。v0.1.2 的變更「Bundle nrfutil in 3rd/ and auto-use it」把 nrfutil 內附進 release zip 並自動採用,實質推翻了這條以授權為由的設計原則,但沒有任何 ticket 記錄授權重新評估,PLAN.md 相關段落也未更新。此外 3rd/ 的二進位以一般 blob 提交,缺來源/版本/雜湊/授權的可稽核 manifest。

2026-12-01 實測發現,問題比上面寫的嚴重:
- 本機安裝的同版 nrfutil core 與 device 隨附的授權檔是 Nordic 1-Clause,條款寫明只能以二進位形式使用且不得重散布。這個 repo 是公開的,而且兩個二進位直接進了版控,等於已在公開散布。這份條款取自本機安裝的同版 nrfutil,不是 3rd/ 內的檔案本身;Nordic 官方網頁的條款與是否另有書面許可尚未查證。
- 內附的只有 core。device 子命令裝在使用者家目錄下,與系統上其他 nrfutil 共用。
- Windows 版 nrfutil.exe 的版本無法從檔案本身得知,repo 內也沒有記錄。
- README、PLAN、INSTALL-AND-RUN 對是否內附 nrfutil 互相矛盾。

## 驗收條件
- [ ] 確認 nRF Util 的授權條款是否允許以此方式重新散布(查證 Nordic 官方條款與是否有書面許可,並涵蓋已進版控的二進位);結論寫入 .docs/decisions/
- [ ] 依結論更新 PLAN.md、README 與 docs/INSTALL-AND-RUN.md 相關段落(三者一致,不留與現況矛盾的敘述)
- [ ] release zip 附上 nrfutil 的 license / NOTICE
- [ ] 為 3rd/ 二進位加入 machine-readable manifest(upstream 來源、版本、SHA-256、簽章驗證方式、license),CI 比對實際檔案 digest
- [ ] 評估 3rd/ 二進位改用 git-lfs 管理(僅解儲存,不提供 authenticity)

## 相關
- 檔案: PLAN.md, README.md, docs/INSTALL-AND-RUN.md, Makefile, 3rd/
- 依賴: -
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
