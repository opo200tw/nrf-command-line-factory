# nrfutil 內附散布的授權評估與決定

- 日期：2026-12-01（下文所有網頁與條款的查閱日期皆為此日）
- 對應：tickets/release-03-nrfutil-redistribution-license.md（GitHub issue 2）
- 狀態：已決定，產品負責人決定所有版本維持內附並承擔授權風險（見「決定」一節）；2026-12-03 延伸到 core 與 device 套件檔（見「2026-12-03：內附 core 與 device 套件檔」一節）

## 背景

release zip 內附 3rd 資料夾中的 nrfutil（macOS）與 nrfutil.exe（Windows），兩個檔案也直接進了版控，而這個 repo 是公開的。PLAN.md 原本以授權為由寫明不重散布 Nordic 工具；v0.1.2 起改為內附，但當時沒有重新評估授權。本紀錄整理查到的條款與檔案事實，以及產品負責人看過這些事實後的決定。

## 用詞

- nrfutil 執行檔（launcher）：3rd 內的 nrfutil 與 nrfutil.exe，版本 1.4.0。
- nRF Util core：工站上由 launcher 安裝與呼叫的 core 模組，裝在使用者目錄（本機為 8.2.0）。
- 套件檔：Nordic 發行的 nRF Util core 或 device 命令的 tarball；release zip 的 3rd 資料夾裡隨程式提供的稱為內附的套件檔。

## 內附的到底是什麼

- 兩個檔案都是 nrfutil 執行檔（launcher），不是 nRF Util core 本身。Nordic 的 Distribution model 頁說明 nRF Util 以一個中央執行檔散布，它是 nRF Util core 模組的包裝，啟動時會把 core 模組當成獨立套件自動安裝（出處：https://docs.nordicsemi.com/r/bYkE8evbjCoV6wV0tetlaQ/jzNLABG0U4BbuFL5Epfkdw）。
- 版本以雜湊比對確認：用 Nordic 檔案伺服器（files.nordicsemi.com 的 artifactory）的 SHA-256 查詢介面查兩個檔案的雜湊，各自只對到一個帶版本號的官方檔案，名稱都標示 1.4.0 版、建置代號 5515776，檔案大小也與本機一致（伺服器記錄的上傳時間為 2026-04-28）。
- 在本機以 3rd 內的 macOS 版執行查版選項時，回報的是 nrfutil 8.2.0（commit c910332，2026-04-21）。這是這台機器使用者家目錄下已安裝的 nRF Util core 版本，不是 launcher 本身的版本：兩個檔案內都找不到 8.2.0 或該 commit 的字串，而家目錄下的 core 是另一個獨立的執行檔。不同工站首次執行時拿到的 core 版本可能不同。
- Nordic 不帶版本號的下載路徑目前指向較新的檔案（伺服器記錄 2026-11-05 上傳，雜湊與 3rd 內的不同），所以 manifest 記的是帶版本號的檔案網址。

| 檔案 | 平台 | 版本（來源：雜湊比對） | 大小（位元組，本機量測） | SHA-256（本機計算） |
|------|------|------|------|------|
| nrfutil | macOS universal（x86_64 與 arm64） | 1.4.0（5515776） | 11702272 | f547eec13694d04a6463066122f002029a76c709785940afc622e73e46b21cce |
| nrfutil.exe | Windows x86_64 | 1.4.0（5515776） | 5955424 | 1d291d8a9d6bb5bec18454f8d95064aed7f62e8997ec1c4511f13bdf1124c037 |

可機器讀取的同一份資料在 3rd/MANIFEST.json，CI 會比對實際檔案的雜湊與大小。

## 簽章

- macOS 版：codesign 顯示簽署者為 Developer ID Application: Nordic Semiconductor ASA，Team ID P3R8YQEV4L，簽章時間戳 2026-04-23；spctl 的評估結果是「Unnotarized Developer ID」，也就是有 Nordic 的開發者簽章但沒有經 Apple 公證。
- Windows 版：在 macOS 上離線取出 Authenticode 區塊，憑證鏈的簽署者是 CN=Nordic Semiconductor（挪威 Trondheim），由 Microsoft ID Verified CS EOC CA 04 簽發，簽署時間 2026-04-23。這只讀出了憑證內容，沒有驗證憑證鏈信任與檔案摘要；完整驗證要在 Windows 上用 Get-AuthenticodeSignature 或 signtool 執行。另據 .docs/reviews/2026-12-01-hardware-test-and-gaps.md，在 Windows VM 上看到內附的 nrfutil.exe 有 Nordic 的有效簽章。
- Windows 版在 Windows 上的完整驗證（2026-12-03，GitHub 代管的 runner，Windows Server 組建 10.0.26100，x64）：檔案的 SHA-256 與 3rd/MANIFEST.json 記錄的相同；Get-AuthenticodeSignature 的狀態是 Valid；signtool verify /pa /all /v 驗證成功，1 個簽章、0 個警告、0 個錯誤。簽署憑證 CN=Nordic Semiconductor 由 Microsoft ID Verified CS EOC CA 04 簽發，上接 Microsoft ID Verified Code Signing PCA 2021 與 Microsoft Identity Verification Root Certificate Authority 2020；時間戳來自 Microsoft Public RSA Time Stamping Authority。簽署憑證的有效期只有三天（2026-04-22 到 2026-04-25），簽章靠時間戳在憑證到期後維持有效；每次發行的簽署憑證都會不同，所以不能用憑證指紋來認這個檔，要用簽署者名稱加檔案雜湊。

## 查證結果

### 條款與出處

1. nRF Util 官方授權頁（https://docs.nordicsemi.com/r/bundle/nrfutil/page/readme.html/licenses）沒有列出 nRF Util 本身的授權全文，只說明 nRF Util 使用 BTstack、OpenSSL、zlib 等第三方元件，並指示對某個命令加上 license 選項執行以取得該命令用到的完整授權清單。
2. 依該指示以 3rd 內的 macOS 版執行 license 選項，輸出的第一段是 Nordic Semiconductor ASA 2022 年的版權聲明與 SPDX 識別碼 LicenseRef-Nordic-1-Clause，條文原文為：「This software may only be used in binary form, and it must not be redistributed, reverse engineered, decompiled, modified and/or disassembled.」以及「Changing configuration files for the software is permitted.」。這段輸出由 launcher 轉交給本機已安裝的 nRF Util core 8.2.0 產生，條文也存在於家目錄下 core 與 device 子命令隨附的授權檔中；兩個 launcher 檔案本身沒有內嵌這段文字，因此無法證明 launcher 檔案自己帶的是同一份條款，只能說是同一產品目前提供的條款。
3. Nordic DevZone 論壇的一則回覆（https://devzone.nordicsemi.com/f/nordic-q-a/117334/nrfutil-offline-install-not-works/540874，頁面只標示「超過一年前」，沒有確切日期；回覆者在頁面上未標示為 Nordic 員工，身分未確認）引用同一段 LicenseRef-Nordic-1-Clause 條文，並回答依授權條款不允許重散布，建議改由使用者自行下載。這是論壇回覆，不是正式授權文件。本節所有網頁引文（含第 1、4 點與 Distribution model 頁）都經網頁摘要工具取得，未逐字核對原頁；第 2 點的條文則是本機工具輸出的原文。
4. nRF Util 產品頁與下載頁（https://www.nordicsemi.com/Products/Development-tools/nRF-Util 與其 Download 頁）沒有授權或散布條款。
5. 沒有找到 Nordic 官方網頁刊載 LicenseRef-Nordic-1-Clause 全文，也沒有找到允許第三方內附 nrfutil 的公開聲明。

### 依條文的判讀

- 條文明文寫「must not be redistributed」，沒有對未修改執行檔或非商業用途的例外。適用範圍：這份條文是 nRF Util 目前透過 license 選項提供的條款（取自本機 nRF Util core 8.2.0 的輸出），launcher 1.4.0 檔案本身帶的條款無法讀出。
- release zip 內附 nrfutil 執行檔（launcher），以及把它放在公開 repo 的版控中，都落在這句條文的字面範圍內。
- 專案尚未取得 Nordic 的書面許可。

## 決定

- 決定：產品負責人於 2026-12-01 看過上一節的條文與出處後，決定所有版本維持內附 nrfutil 執行檔（launcher）。2026-12-03 合併 PR 47 之前再次確認：繼續內附（issue #93）。
- 理由：未說明。
- 風險：授權風險由產品負責人承擔。這個決定不代表授權條款允許內附。
- 已完成、讓散布內容可稽核的措施：3rd/MANIFEST.json 記錄來源、版本、雜湊、授權與簽章驗證方式；3rd/NOTICE 據實附上版權聲明、授權條文與出處；兩個 release zip 都打包這兩個檔案；CI 與 release 流程會在打包前比對雜湊。

### 未排程的後續選項

- 向 Nordic 詢問書面許可；取得後把許可存檔並在本紀錄註明。
- 若日後要改為不內附，可採用的替代方案：
  - release zip 不再內附 nrfutil 執行檔，改為首次執行時由使用者自行從 Nordic 官方下載：程式在找不到 nrfutil 時，畫面顯示官方下載網址與放置位置，或由使用者確認後從 Nordic 的官方網址下載到使用者目錄，下載後以 manifest 記錄的 SHA-256 比對，對不上就不採用。
  - 從版控移除 3rd 內的兩個執行檔；已公開的歷史是否要用 git-filter-repo 清除，另行決定（清除歷史會改寫所有 commit 雜湊）。
  - 文件（README、docs/INSTALL-AND-RUN.md、PLAN.md）改回「工站自行安裝 nRF Util」，並保留 NRFUTIL_PATH 與畫面選取的做法。

## 2026-12-03：內附 core 與 device 套件檔

### 決定

- 決定：產品負責人於 2026-12-03 決定 release zip 另外內附 Nordic 的 nRF Util core 8.2.0 與 device 命令 2.19.4 的套件檔，每個平台的 zip 只帶該平台的兩個檔。設計見 .docs/plans/run-08-core-pin-design.md（第 2 節與 6.4）。
- 風險：授權風險與內附啟動器相同，由產品負責人承擔。這個決定不代表授權條款允許內附。
- 這一版的程式不讀這些套件檔；它們只是多放進 zip 與 3rd。
- 讓散布內容可稽核的措施比照啟動器：3rd/MANIFEST.json 為每個套件檔記錄來源、版本、版本來源、大小、SHA-256 與授權，並以平台與套件名稱標出是哪一個平台的 core 或 device；3rd/NOTICE 寫明來源、版本、授權識別字與授權全文在套件檔內的位置；make check-3rd 比對雜湊與大小。
- 產品負責人 2026-12-03 另外決定兩件事：套件檔不用 git-lfs，直接進 git（理由見「git-lfs 評估」）；3rd/NOTICE 指向套件檔內的授權檔（licenses.json），不轉載條文；套件檔原封不動內附，授權條文或聲明就在裡面（device 套件的 serialport 是 MPL-2.0，套件檔內只附聲明，條文在 mozilla.org，見下方「無法確認的事項」）。

### 檔案

來源都是 Nordic 檔案伺服器 https://files.nordicsemi.com/artifactory/swtools/external/nrfutil/packages 之下，core 在 nrfutil 子路徑、device 在 nrfutil-device 子路徑。2026-12-03 下載後在本機量測大小與計算 SHA-256；四個檔的 SHA-256 都與 Nordic 套件索引對該版本記載的 cksum 相同，索引也標示該版本未撤回（yanked 為 false）。索引網址是同一伺服器的 swtools/external/nrfutil/index 之下，以平台名（x86_64-pc-windows-msvc、aarch64-apple-darwin）為子目錄、以套件名（nrfutil、nrfutil-device）為檔名；完整網址記在 MANIFEST.json 各項的版本來源。

| 檔案 | 平台 | 元件與版本 | 大小（位元組） | SHA-256 |
|------|------|------|------|------|
| nrfutil-x86_64-pc-windows-msvc-8.2.0.tar.gz | Windows x86_64 | core 8.2.0 | 3109081 | a0284c4f9f7cd58185c9b6cb184f9456c6de701c27cc63c89a8260b4c649bcce |
| nrfutil-device-x86_64-pc-windows-msvc-2.19.4.tar.gz | Windows x86_64 | device 2.19.4 | 9441928 | c652971efe0235eca4214191afad10454cfc3ce4e91953f1b71a10d71607b8dd |
| nrfutil-aarch64-apple-darwin-8.2.0.tar.gz | macOS arm64 | core 8.2.0 | 2815231 | 994d34c4814bd9da7fd05e02320a92e127137ff485e12c95b3816b11352180b6 |
| nrfutil-device-aarch64-apple-darwin-2.19.4.tar.gz | macOS arm64 | device 2.19.4 | 8660259 | 82053d55ac98999de98722bbd089cc5b172ab91e30f430a5974a3ddd5ee4d287 |

套件檔的檔案清單裡沒有簽章檔，2026-12-03 伺服器上同一目錄的檔案列表中也沒有放在旁邊的簽章檔；裡面執行檔的簽章這次沒有檢查。真實性只靠 SHA-256。

### 授權查證

查證方式：從每個套件檔只解出 licenses.json（core 在 data/share/nrfutil-core 之下，device 在 data/share/nrfutil-device 之下），當資料讀取，沒有執行套件裡的任何東西。同一元件的 Windows 與 macOS 兩份 licenses.json 內容相同。

- 套件本身：core 與 device 都標 LicenseRef-Nordic-1-Clause。條文與 3rd/NOTICE 已附的那份（2026-12-01 取自本機 core 8.2.0 的 license 輸出）逐字相同。
- 另列的 Nordic 元件（core 與 device 都一樣）：nrftools 標 LicenseRef-Nordic-5-Clause（Nordic 2010 至 2022 年的版權聲明）；nrfutil-completion scripts 標 BSD-3-Clause（Nordic 2022 年的版權聲明）。
- 第三方元件：
  - core：223 項；MIT 186、Unicode-3.0 18、Unlicense 8、ISC 5、Apache-2.0 2、MIT-0 1、BSL-1.0 1、BSD-3-Clause 1、LicenseRef-Nordic-1-Clause 1。
  - device：331 項；MIT 283、Unicode-3.0 18、Apache-2.0 9、ISC 7、Unlicense 6、MIT-0 2、Zlib 1、MPL-2.0 1（serialport 4.9.0）、bzip2-1.0.6 1、BSL-1.0 1、BSD-3-Clause 1、LicenseRef-Nordic-1-Clause 1。
  - 列在第三方之下的 LicenseRef-Nordic-1-Clause 是 Nordic 自己的 secrets 元件（core 是 0.1.2，device 是 0.1.2 與 0.1.3），條文與套件本身的相同，只有版權年份是 2023。
- GPL 類與 SEGGER：licenses.json 裡沒有任何 GPL、LGPL 或 AGPL 的授權識別字。全文中唯一提到 GNU General Public License 的是 device 套件裡 aws-lc-sys（ISC）的授權文字（core 套件沒有），內容是說明其中的 jitterentropy 由 Amazon 選擇以 BSD-3-Clause 散布、不採 GPL 第 2 版。licenses.json 沒有 SEGGER 的元件，四個套件檔的檔案清單裡也沒有檔名含 SEGGER 或 J-Link 的檔。這只是 licenses.json 與檔名清單的結果；SBOM（同目錄的 sbom.gzip，四個套件檔都是 CycloneDX 1.3）沒有逐項核對，執行檔內容也沒有檢查。

### 條文逐條對「隨本程式的 release zip 散布」的意思

LicenseRef-Nordic-1-Clause（套件本身與 secrets 元件）：

- 「may only be used in binary form」：限制使用形式只能是二進位。套件檔以 Nordic 發行的形式原封不動內附，不涉及原始碼。
- 「must not be redistributed」：release zip 內附套件檔，以及放在公開 repo 的版控中，都落在這句的字面範圍內；條文沒有對未修改檔案、非商業用途或隨其他程式附帶的例外。字面上不允許。
- 「reverse engineered, decompiled, modified and/or disassembled」：本專案原封不動內附，不修改也不反組譯；查證時只把 licenses.json 當資料解出來讀。
- 「Changing configuration files for the software is permitted」：允許改設定檔，與散布無關。
- 免責聲明：Nordic 不提供保證也不負賠償責任；不授予也不限制散布。
- 條文本身沒有要求保留聲明；3rd/NOTICE 照舊附上全文。

LicenseRef-Nordic-5-Clause（nrftools 元件）：

- 前言：允許以原始碼或二進位形式、修改或未修改地再散布與使用，但須符合以下條件。這是允許散布的條款，附帶條件。
- 第 1 條：散布原始碼時要保留版權聲明、條件與免責聲明。本專案不散布原始碼，不適用。
- 第 2 條：以二進位形式再散布時（燒進 Nordic 晶片的產品或該產品的軟體更新除外），要在文件或其他隨附資料中重現版權聲明、條件與免責聲明。release zip 屬於這種情形。條文全文在原封不動內附的套件檔內的 licenses.json 裡；3rd/NOTICE 指出這個位置，沒有逐字轉載 5-Clause 全文。
- 第 3 條：未經書面許可不得用 Nordic 或其貢獻者的名稱為衍生產品背書或推廣。是對使用名稱的限制，不是對散布的限制。
- 第 4 條：這個軟體只能與 Nordic 的晶片一起使用。是對用途的限制；本程式用來燒錄 nRF 目標。
- 第 5 條：以二進位形式提供的軟體不得反向工程、反編譯、修改或反組譯。本專案原封不動內附。
- 免責聲明：同 1-Clause。

BSD-3-Clause（nrfutil-completion scripts）的三條與 5-Clause 的第 1 到 3 條相近：第 2 條同樣要求二進位散布時重現聲明，但沒有燒進 Nordic 晶片的例外；沒有第 4、5 條的限制。

同一個套件檔內，套件整體標的是不允許再散布的 1-Clause，其中列出的 nrftools 元件標的是附條件允許散布的 5-Clause。licenses.json 只列元件與條文，沒有說明哪些檔案或程式碼屬於哪一份。

### 無法確認的事項

- 套件檔內的執行檔屬於 nrftools（5-Clause）與屬於套件本身（1-Clause）的部分各是哪些。
- 3rd/NOTICE 以指出 licenses.json 位置的方式，是否符合 5-Clause 與 BSD-3-Clause 第 2 條及各第三方授權的聲明保留要求。產品負責人 2026-12-03 決定採用指向套件檔內授權檔的寫法，不把條文轉載進 3rd/NOTICE。
- device 套件內 serialport 標 MPL-2.0，licenses.json 只附 MPL 的標頭聲明（指向 mozilla.org 的條文），沒有全文；MPL-2.0 對隨本程式散布的條件沒有分析。
- SBOM 與 licenses.json 是否一致，沒有核對。
- 套件檔內執行檔的簽章，沒有檢查。
- 仍未取得 Nordic 的書面許可。

## git-lfs 評估

3rd 內目前兩個檔案大小見上表（約 11.2 MiB 與 5.7 MiB）。git-lfs 只解決儲存庫體積，不提供真實性保證，真實性已由 manifest 的 SHA-256 加上 CI 比對負責。這兩個檔案只在升版時才會變動，改用 git-lfs 的收益是避免每次升版累積十多 MiB 的歷史，代價是每個 clone 與 CI runner 都要裝 git-lfs、checkout 時要拉 LFS 物件。建議：現階段不改用 git-lfs；若升版變得頻繁再改用；若日後改為不內附而移除執行檔，這個問題自然消失。

2026-12-03：上面的評估以 3rd 只有兩個啟動器、只在升版時變動為前提。加入套件檔之後，四個套件檔合計 24026499 位元組（約 22.91 MiB），3rd 裡的二進位連同兩個啟動器（合計 17657696 位元組，約 16.84 MiB）合計 41684195 位元組（約 39.75 MiB）。每次換固定版本，git 歷史累積的大小（兩個平台合計）：只換 device 約 17.26 MiB（Windows 9441928 加 macOS 8660259 位元組）；只換 core 約 5.65 MiB（Windows 3109081 加 macOS 2815231 位元組）；兩者都換約 22.91 MiB。以上是檔案大小，git 儲存後的實際增量沒有量測。產品負責人 2026-12-03 決定不用 git-lfs，套件檔直接進 git，與兩個啟動器的做法相同。理由：clone 與 CI 都不必改；代價是 repo 歷史每次換版多十幾到二十幾 MiB，而固定版本目前預期不常換。device 換版變頻繁時，依設計文件 .docs/plans/run-08-core-pin-design.md 的 6.12 重新評估，但已經進入 git 歷史的檔不會因為改用 git-lfs 而消失。

## 無法確認的事項

- LicenseRef-Nordic-1-Clause 的正式官方網頁出處；目前條文只來自工具輸出與論壇引用。
- launcher 1.4.0 檔案本身是否帶有不同的授權條款（檔案內沒有可讀的授權文字）。
- 沒有安裝 nRF Util core 的工站首次執行內附 launcher 時，有沒有不連網的正式作法。2026-12-03 的實測：安裝目錄全空又沒有網路時，內附的 launcher 無法執行；有網路時它自行取得當下最新的 core（當天是 9.0.0）。core 版本沒有固定這件事另在 issue #92 追蹤。同日已實測以套件檔安裝可行：以 bootstrap 環境變數指向 core 套件檔裝好 core，再以 install 加 device 套件檔裝好 device 命令，都在切斷啟動器網路的條件下完成（以指向不存在之代理伺服器的環境變數量測，尚未在拔掉網路的機器上做）。實測細節見設計文件 .docs/plans/run-08-core-pin-design.md 的 3.1，內附套件檔的決定見「2026-12-03：內附 core 與 device 套件檔」一節。
