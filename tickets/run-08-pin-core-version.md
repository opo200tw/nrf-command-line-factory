# run-08: 新工站的 nRF Util core 固定版本

- 階段: Run
- 優先: P2
- 狀態: todo

## 背景
新工站的 nRF Util core 版本沒有固定。2026-12-03 的觀察（見 tickets/run-06-pin-device-version.md 的進度）：GitHub 代管的 Windows runner 上從不存在的安裝目錄開始，內附的 nrfutil 執行檔自行取得的 core 是 9.0.0；先前實機驗證過的工站是 8.2.0；安裝目錄全空又沒有網路時，內附的執行檔無法執行，畫面顯示「nrfutil 無法執行」。

產品負責人 2026-12-03 的原則：盡量指定版本，不一定要最新版。

需要查證與決定：
- 啟動器是否支援指定 core 版本或離線安裝。
- 固定在哪一版，以及之後的更新步驟。
- 做不到固定時，在 core 版本與實測過的不同時提示。
- 沒有網路的新工站怎麼取得 core。

## 驗收條件
- [ ] 作法已查證並決定
- [ ] 新工站從空的安裝目錄取得的 core 版本符合決定的作法
- [ ] docs/INSTALL-AND-RUN.md 的安裝章節與實際行為一致

## 進度
- 2026-12-03：設計草稿在 .docs/plans/run-08-core-pin-design.md，含產品負責人當天的決定（內附 core 8.2.0 與 device 2.19.4 的 tarball，裝在程式專屬的安裝目錄）、實測事實、PR 拆分，以及架構審查後定案的設計決定（背景安裝、以版本命名的安裝目錄）；仍未決的事列在設計文件的未解決問題；尚未實作。
- 2026-12-03：設計第 8 節的 PR 2：3rd 加入四個套件檔、MANIFEST.json、3rd/NOTICE 與決策紀錄的延伸、make package 打包、Release workflow 的內容清單；四個套件檔的雜湊都與 Nordic 套件索引的記載相同（含先前未比對的 macOS 兩個）。程式還不使用這些檔。
- 2026-12-03：確認與安裝流程已合併（#109）；產品負責人決定套件檔不用 git-lfs、直接進 git，3rd/NOTICE 指向套件檔內的授權檔。

## 相關
- 檔案: docs/INSTALL-AND-RUN.md
- 依賴: -
- Issue: #92
