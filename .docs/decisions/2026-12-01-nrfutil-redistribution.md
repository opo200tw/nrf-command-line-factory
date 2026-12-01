# nrfutil 內附散布的授權評估

- 日期：2026-12-01（下文所有網頁與條款的查閱日期皆為此日）
- 對應：tickets/release-03-nrfutil-redistribution-license.md（GitHub issue 2）
- 狀態：事實整理完成；**結論草稿待專案負責人確認**

## 背景

release zip 內附 3rd 資料夾中的 nrfutil（macOS）與 nrfutil.exe（Windows），兩個檔案也直接進了版控，而這個 repo 是公開的。PLAN.md 原本以授權為由寫明不重散布 Nordic 工具；v0.1.2 起改為內附，但當時沒有重新評估授權。專案負責人已決定維持內附。本紀錄整理查到的條款與檔案事實，並提出結論草稿，供負責人據以確認或改變做法。

## 內附的到底是什麼

- 兩個檔案都是 nRF Util 的「啟動程式」（launcher），不是 core 模組本身。Nordic 的 Distribution model 頁說明 nRF Util 以一個中央執行檔散布，它是 nRF Util core 模組的包裝，啟動時會把 core 模組當成獨立套件自動安裝（出處：https://docs.nordicsemi.com/r/bYkE8evbjCoV6wV0tetlaQ/jzNLABG0U4BbuFL5Epfkdw）。
- 版本以雜湊比對確認：用 Nordic 檔案伺服器（files.nordicsemi.com 的 artifactory）的 SHA-256 查詢介面查兩個檔案的雜湊，各自只對到一個帶版本號的官方檔案，名稱都標示 1.4.0 版、建置代號 5515776，檔案大小也與本機一致（伺服器記錄的上傳時間為 2026-04-28）。
- 在本機以 3rd 內的 macOS 版執行查版選項時，回報的是 nrfutil 8.2.0（commit c910332，2026-04-21）。這是這台機器使用者家目錄下已安裝的 core 模組版本，不是檔案本身的版本：兩個檔案內都找不到 8.2.0 或該 commit 的字串，而家目錄下的 core 是另一個獨立的執行檔。不同工站首次執行時拿到的 core 版本可能不同。
- Nordic 不帶版本號的下載路徑目前指向較新的檔案（伺服器記錄 2026-11-05 上傳，雜湊與 3rd 內的不同），所以 manifest 記的是帶版本號的檔案網址。

| 檔案 | 平台 | 版本（來源：雜湊比對） | 大小（位元組，本機量測） | SHA-256（本機計算） |
|------|------|------|------|------|
| nrfutil | macOS universal（x86_64 與 arm64） | 1.4.0（5515776） | 11702272 | f547eec13694d04a6463066122f002029a76c709785940afc622e73e46b21cce |
| nrfutil.exe | Windows x86_64 | 1.4.0（5515776） | 5955424 | 1d291d8a9d6bb5bec18454f8d95064aed7f62e8997ec1c4511f13bdf1124c037 |

可機器讀取的同一份資料在 3rd/MANIFEST.json，CI 會比對實際檔案的雜湊與大小。

## 簽章

- macOS 版：codesign 顯示簽署者為 Developer ID Application: Nordic Semiconductor ASA，Team ID P3R8YQEV4L，簽章時間戳 2026-04-23；spctl 的評估結果是「Unnotarized Developer ID」，也就是有 Nordic 的開發者簽章但沒有經 Apple 公證。
- Windows 版：在 macOS 上離線取出 Authenticode 區塊，憑證鏈的簽署者是 CN=Nordic Semiconductor（挪威 Trondheim），由 Microsoft ID Verified CS EOC CA 04 簽發，簽署時間 2026-04-23。這只讀出了憑證內容，沒有驗證憑證鏈信任與檔案摘要；完整驗證要在 Windows 上用 Get-AuthenticodeSignature 或 signtool 執行。另據 .docs/reviews/2026-12-01-hardware-test-and-gaps.md，在 Windows VM 上看到內附的 nrfutil.exe 有 Nordic 的有效簽章。

## 查到的條款與出處

1. nRF Util 官方授權頁（https://docs.nordicsemi.com/r/bundle/nrfutil/page/readme.html/licenses）沒有列出 nRF Util 本身的授權全文，只說明 nRF Util 使用 BTstack、OpenSSL、zlib 等第三方元件，並指示對某個命令加上 license 選項執行以取得該命令用到的完整授權清單。
2. 依該指示以 3rd 內的 macOS 版執行 license 選項，輸出的第一段是 Nordic Semiconductor ASA 2022 年的版權聲明與 SPDX 識別碼 LicenseRef-Nordic-1-Clause，條文原文為：「This software may only be used in binary form, and it must not be redistributed, reverse engineered, decompiled, modified and/or disassembled.」以及「Changing configuration files for the software is permitted.」。這段輸出由 launcher 轉交給本機已安裝的 core 8.2.0 產生，條文也存在於家目錄下 core 與 device 子命令隨附的授權檔中；兩個 launcher 檔案本身沒有內嵌這段文字，因此無法證明 launcher 檔案自己帶的是同一份條款，只能說是同一產品目前提供的條款。
3. Nordic DevZone 論壇的一則回覆（https://devzone.nordicsemi.com/f/nordic-q-a/117334/nrfutil-offline-install-not-works/540874，頁面只標示「超過一年前」，沒有確切日期；回覆者在頁面上未標示為 Nordic 員工，身分未確認）引用同一段 LicenseRef-Nordic-1-Clause 條文，並回答依授權條款不允許重散布，建議改由使用者自行下載。這是論壇回覆，不是正式授權文件。本節所有網頁引文（含第 1、4 點與 Distribution model 頁）都經網頁摘要工具取得，未逐字核對原頁；第 2 點的條文則是本機工具輸出的原文。
4. nRF Util 產品頁與下載頁（https://www.nordicsemi.com/Products/Development-tools/nRF-Util 與其 Download 頁）沒有授權或散布條款。
5. 沒有找到 Nordic 官方網頁刊載 LicenseRef-Nordic-1-Clause 全文，也沒有找到允許第三方內附 nrfutil 的公開聲明。專案是否另有 Nordic 的書面許可，需要負責人確認。

## 結論草稿（待專案負責人確認）

**依目前查到的條文，結論草稿是：在取得 Nordic 書面許可之前，不允許。** 適用範圍：這份條文是 nRF Util 目前透過 license 選項提供的條款（取自本機 core 8.2.0 的輸出），launcher 1.4.0 檔案本身帶的條款無法讀出，見上一節第 2 點。條文明文寫「must not be redistributed」，沒有對未修改執行檔或非商業用途的例外；上述論壇回覆（回覆者是否為 Nordic 員工頁面上未標示）也是相同解讀。release zip 內附 nrfutil，以及把執行檔放在公開 repo 的版控中，都落在這句條文的字面範圍內；是否構成違約，由專案負責人或 Nordic 判斷。

此結論待專案負責人確認。負責人已決定維持內附；若維持，建議至少向 Nordic 取得書面許可並把許可存檔，並在本紀錄註明。

本次已完成的事項（不改變上面的結論，只讓散布內容可稽核）：3rd/MANIFEST.json 記錄來源、版本、雜湊、授權與簽章驗證方式；3rd/NOTICE 附上版權聲明、授權條文與出處；兩個 release zip 都打包這兩個檔案；CI 與 release 流程會在打包前比對雜湊。

## 結論若為不允許時的替代方案

- release zip 不再內附 nrfutil，改為首次執行時由使用者自行從 Nordic 官方下載：程式在找不到 nrfutil 時，畫面顯示官方下載網址與放置位置，或由使用者確認後從 Nordic 的官方網址下載到使用者目錄，下載後以 manifest 記錄的 SHA-256 比對，對不上就不採用。
- 從版控移除 3rd 內的兩個執行檔；已公開的歷史是否要用 git-filter-repo 清除，另行決定（清除歷史會改寫所有 commit 雜湊）。
- 文件（README、docs/INSTALL-AND-RUN.md、PLAN.md）改回「工站自行安裝 nRF Util」，並保留 NRFUTIL_PATH 與畫面選取的做法。

## git-lfs 評估

3rd 內目前兩個檔案大小見上表（約 11.2 MiB 與 5.7 MiB）。git-lfs 只解決儲存庫體積，不提供真實性保證，真實性已由 manifest 的 SHA-256 加上 CI 比對負責。這兩個檔案只在升版時才會變動，改用 git-lfs 的收益是避免每次升版累積十多 MiB 的歷史，代價是每個 clone 與 CI runner 都要裝 git-lfs、checkout 時要拉 LFS 物件。建議：現階段不改用 git-lfs；若結論為不允許而移除執行檔，這個問題自然消失；若維持內附且升版頻繁，再改用。

## 無法確認的事項

- LicenseRef-Nordic-1-Clause 的正式官方網頁出處；目前條文只來自工具輸出與論壇引用。
- launcher 1.4.0 檔案本身是否帶有不同的授權條款（檔案內沒有可讀的授權文字）。
- Windows 版簽章在 Windows 上的完整驗證結果（憑證鏈信任、摘要比對、時間戳）。
- 專案是否已有 Nordic 的書面許可。
- 沒有安裝 core 的工站首次執行內附 launcher 時，是否一定需要連網下載 core。

## 用詞

本紀錄的 launcher 指 3rd 內的 nrfutil 執行檔（1.4.0），core 指 launcher 安裝到使用者目錄的 nRF Util core 模組（本機為 8.2.0）。README 的「nRF Util 元件與版本」一節把 8.2.0 的 core 也稱為 launcher，兩者用詞不一致，待統一。
