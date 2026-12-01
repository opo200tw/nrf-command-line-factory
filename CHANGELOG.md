# Changelog

本專案採 SemVer；git tag 慣例 `vMAJOR.MINOR.PATCH`。版號與 bump 規則見 `tickets/release-01-versioning-policy.md`。

## [1.3.0]

開發者模式與設定的 nrfutil：操作員不能在畫面上換 nrfutil。畫面上傳 nrfutil、`NRFUTIL_PATH` 與 PATH 上的 nrfutil 只在以 `-dev` 啟動的開發者模式有效；正式模式只採用工程人員以 `-set-nrfutil` 設定的 nrfutil 或內附的 `3rd`。標明「行為改變」的項目，原本的用法需要調整，條目內寫了該怎麼做。

### Added
- `-dev` 啟動旗標：開發者模式，非生產設定，只給工程人員除錯用。啟動時主控台印「開發者模式：非生產設定」，畫面最上方常駐同一句的紅色橫幅；開放 `NRFUTIL_PATH`、畫面上傳 nrfutil 與 PATH 上的 nrfutil。燒錄照常可用。可與 `-check` 併用，這時輸出的第一行是 `[INFO] 開發者模式：非生產設定`。
- `-set-nrfutil <路徑>`：工程人員設定正式模式採用的 nrfutil。程式解析符號連結取得實際路徑，確認是本平台的執行檔並實際執行一次取得版本，再把路徑與 SHA-256 寫進本帳號的設定檔（使用者設定目錄下的 `nrf-factory`），印出路徑、雜湊與版本後結束；任何一步失敗都不寫設定檔，結束碼非 0。每次啟動在第一次執行之前比對雜湊：內容變了時不改用其他來源，工具狀態未就緒，顯示「nrfutil 已被更換（雜湊不符），請工程師重新設定」，燒錄、偵測與安裝 device 命令都回 409；設定檔壞掉時同樣處理，訊息是「nrfutil 設定檔無法讀取，請工程師重新設定」；設定的檔案不存在時改用內附的 nrfutil，並在主控台與燒錄軌跡顯示「設定的 nrfutil 不存在，已改用內附的 nrfutil」（開發者模式沒有內附而改用 PATH 時是「設定的 nrfutil 不存在，已改用 PATH 上的 nrfutil」）。取不到使用者設定目錄時，主控台與燒錄軌跡顯示「無法取得設定目錄，本次執行不採用釘選的 nrfutil：」加上原因，這次執行當作沒有設定。`-set-nrfutil` 與 `-unset-nrfutil` 只改寫設定檔的 nrfutil 一項，其他項目原樣保留。開發者模式設了 `NRFUTIL_PATH` 時不讀設定檔，設定檔壞掉或雜湊不符都不會擋下它。畫面的 nRF Util 一欄顯示採用的是哪一種來源。設定檔每個帳號一份；只有 nrfutil 這個啟動器執行檔在雜湊範圍內，更新 nrfutil 之後要重新執行一次。內附的 `3rd` 這一版還不做雜湊驗證。
- `-unset-nrfutil`：清除設定的 nrfutil，改回內附的 `3rd`；沒有設定時也以 0 結束並說明。
- `-check` 多印一行 `[INFO] nrfutil 來源：`，標明採用的是設定的 nrfutil、內附、`NRFUTIL_PATH` 或 PATH；雜湊不符、設定檔壞掉或正式模式找不到可採用的 nrfutil 時，不執行任何 nrfutil，nrfutil 一項為 `[FAIL]`，結束碼 1。

### Changed
- 行為改變：正式模式（沒有 `-dev`）不再採用 PATH 上的 nrfutil，依序只找設定的 nrfutil 與內附的 `3rd`。兩者都沒有時顯示「找不到 nrfutil，請聯絡工程人員」，燒錄、偵測與安裝 device 命令都回 409 並帶同一句訊息；這時 PATH 上若有 nrfutil，主控台另印「PATH 上有 nrfutil，但正式模式不採用；請以 -set-nrfutil 設定，或加 -dev」。原本靠 PATH 上的 nrfutil 運作的工站，升級後請由工程人員對那個 nrfutil 執行一次 `-set-nrfutil`，或改用內附的 `3rd`。
- 行為改變：畫面上傳 nrfutil 只在 `-dev` 開放。沒有 `-dev` 時，畫面不顯示指定 nrfutil 的選取項目，但仍顯示目前採用的 nrfutil 與它的來源；找不到 nrfutil 執行檔時不顯示採用哪一份，改為顯示「找不到 nrfutil，請聯絡工程人員」，找得到但缺 device 命令或 J-Link 時維持原本的狀態說明；「安裝 device 命令」按鈕不變；直接呼叫上傳的 API 回 403「上傳 nrfutil 只在開發者模式（-dev）開放」，不讀取上傳內容、不寫任何檔案。`-dev` 下的上傳與 1.2.0 相同，仍檢查執行檔格式與內容雜湊並存在私有目錄。原本靠畫面上傳指定 nrfutil 的工站，升級後請改用 `-set-nrfutil` 或內附的 `3rd`（執行檔旁或上一層），或暫時加上 `-dev` 啟動（畫面會出現開發者模式的紅色橫幅）。
- 行為改變：`NRFUTIL_PATH` 只在 `-dev` 有效。沒有 `-dev` 而設了這個變數時，程式忽略它，照設定的 nrfutil、內附的 `3rd` 的順序找 nrfutil，並在主控台與畫面的燒錄軌跡顯示「已忽略 NRFUTIL_PATH（需 -dev）」；`-check` 同樣適用，開頭印出 `[INFO] 已忽略 NRFUTIL_PATH（需 -dev）`，接著檢查實際採用的那一份 nrfutil，結束碼不因 `NRFUTIL_PATH` 被忽略而改變。原本靠 `NRFUTIL_PATH` 的工站，升級後請由工程人員對那個 nrfutil 執行一次 `-set-nrfutil`，或改用內附的 `3rd`，或暫時加上 `-dev` 啟動。

## [1.2.0]

安全強化與站台檢查：本機服務只接受 loopback 位址與同源的請求，nrfutil 只從執行檔旁的 `3rd` 或明確指定的位置採用，上傳的 nrfutil 改存私有目錄；新增 `-check` 檢查模式；燒錄等待中的結束要求、重複啟動與燒錄串流中斷的處理更清楚。標明「行為改變」的項目，原本的用法需要調整，條目內寫了該怎麼做。

### Added
- `-check` 啟動旗標：檢查 nrfutil、device 命令、J-Link 軟體與連接的 J-Link（必須剛好一顆），每項印一行 `[PASS]` 或 `[FAIL]`，最後印「檢查通過」或「檢查未通過」後結束；全部通過結束碼 0，否則 1。不啟動服務、不開瀏覽器、不連線目標。輸出格式見 docs/INSTALL-AND-RUN.md 的 A.4 節。

### Changed
- 行為改變：`-addr` 只接受 IP 字面寫法的 loopback 位址或 `localhost`，也不接受埠 80。其他位址拒絕啟動，結束碼 2，主控台印出「監聽位址」與所填的位址，接著是「不是 loopback 位址：只接受 loopback 位址，例如 127.0.0.1:17832 或 127.0.0.1:0（隨機埠）」。原本以 `0.0.0.0` 或對外網卡的位址啟動、從其他電腦開畫面的工站，請改回 loopback 位址，並在執行程式的同一台電腦上操作。以 `localhost` 指定時，印出的網址是 `127.0.0.1`（或 `::1`），請用印出的網址開啟。
- 行為改變：每個請求的 Host 都必須與程式印出的網址相符，否則回 403「拒絕的請求：Host 不符」；GET 以外的請求必須帶與印出網址相同的 Origin，GET 帶了 Origin 時也必須相符，否則回 403「拒絕的請求：來源不符」。其他網頁送來的跨站請求因此一律拒絕。畫面操作不受影響；自行以腳本或 curl 呼叫 API 的工具，要帶與印出網址相同的 Origin 標頭，並以印出的網址連線。
- 行為改變：內附 nrfutil 不再從目前工作目錄下的 `3rd` 資料夾尋找，只找執行檔旁與上一層的 `3rd`（執行檔是連結時，以連結指向的實際位置為準）。release zip 解壓後的佈局不受影響。原本把 nrfutil 放在啟動時所在目錄的 `3rd` 下的工站，請把它移到執行檔旁或上一層的 `3rd`，或以 `NRFUTIL_PATH` 指定。
- 行為改變：畫面上傳的 nrfutil 必須是本平台的執行檔（Windows 為 exe 執行檔格式、macOS 為 Mach-O），否則回「不是 nrfutil 執行檔」且不採用；腳本、捷徑或另一個平台的 nrfutil 都會被拒，請改選本平台的 nrfutil，或以 `NRFUTIL_PATH` 指定。上傳的檔案存在程式專用的私有暫存目錄、檔名隨機，採用前確認檔案沒有被換掉，確認失敗時回「nrfutil 執行檔驗證失敗」；改傳另一份時刪除前一份，程式結束時刪除整個目錄，強制結束時可能留下，可以手動刪除暫存目錄下 nrf-factory-tool 開頭的目錄。啟動時刪除舊版留在暫存目錄、固定檔名的 nrfutil 副本，並印出「已清除」、數量與「個舊版殘留的 nrfutil 副本」；同一台電腦上若還有舊版程式在執行並用著那個副本，它下一次燒錄會找不到工具，請先關閉舊版。
- 首頁的 Content-Security-Policy 收緊：不允許被其他網頁以框架嵌入、不載入外掛物件、不接受表單送出與基底網址的改寫，並且不送出 Referer。畫面操作不受影響。
- 行為改變：要開 app 視窗時（沒有 `-no-browser`），另一個 nRF Factory 的 app 視窗還開著、瀏覽器設定檔使用中，就拒絕啟動，主控台印出「nRF Factory 已經在執行（瀏覽器設定檔使用中）。請關閉舊的視窗後再啟動。」，結束碼 1；即使兩個都用預設的隨機埠也一樣。先前兩個實例會共用同一個瀏覽器設定檔。請先關閉舊的視窗再啟動。
- 監聽的埠已被使用時，主控台印出「無法在」、位址與「啟動：這個位址已被使用。nRF Factory 可能已經在執行，請關閉舊的視窗，或改用其他的 -addr。」，結束碼 1；先前只有一行英文的錯誤。這個檢查在偵測工具之前，啟動後很快就會看到。
- 行為改變：燒錄進行中、程式正在等待作業完成時，收到系統的結束要求（Windows 上關閉主控台視窗、登出或關機；macOS 上的 SIGTERM）不再當成強制停止，macOS 上關閉啟動程式的終端機視窗也改為同樣處理：程式印出「收到結束要求，仍在等待進行中的作業完成；要強制停止請按 Ctrl+C」並繼續等燒錄完成。只有再按一次 Ctrl+C（Windows 上 Ctrl+Break 相同）才強制停止。macOS 上主控台的輸出管道被關閉也不會讓程式結束。Windows 上關閉主控台視窗後，系統約 5 秒強制結束程式的限制不變，見 1.0.1 的 Known issues。

### Fixed
- 燒錄的串流在結果回來之前結束時，畫面顯示「燒錄結果不明：連線在結果回來前中斷，請重新燒錄」；讀取燒錄軌跡途中發生錯誤時，顯示「燒錄結果不明：讀取燒錄軌跡時發生錯誤，請重新燒錄」並在括號內附上原因。先前前者沒有任何結果訊息，後者只有連線錯誤的提示。
- 選檔時就擋下副檔名不是 `.hex`（不分大小寫）的檔案：檔案提示顯示「只支援 .hex 韌體，請重新選擇」，log 以紅字顯示檔名加上同一句，開始燒錄按鈕停用，也不送去判定側別。先前要按下開始燒錄，才由後端拒絕。
- 後端仍在忙碌時（另一個視窗正在燒錄、在燒錄途中才開啟畫面，或燒錄串流中斷但燒錄仍在進行），畫面保持鎖定並持續查詢狀態，後端回報閒置後自動解鎖。先前在燒錄途中開啟的畫面會一直鎖住到重新整理為止，串流中斷時畫面則會在後端仍在燒錄時就解鎖。

### Known issues
- 整片抹除失敗之後的狀態比 1.1.0 的 Known issues 所寫的清楚（2026-12-01 在 macOS 以 nRF54L 系列目標、用加入先重置之前的版本重現；樣本小，屬於實測紀錄，不是保證）。失敗之後第一個對目標下的指令是重置時，重置成功，`erase` 為 `all` 的專案直接燒錄成功，不需要 recover（3 次裡 3 次）；先做了會存取目標記憶體的動作再重置時，重置失敗、nrfutil 回報偵測不到支援的核心，之後只有 recover 能恢復（3 次裡 3 次）。1.1.0 所記「重燒與整片抹除都無效」的那幾次，都是在重置之前先存取過記憶體。`all` 的專案每次都先重置，所以晶片停在剛逾時的狀態時，下一次用 `all` 的專案燒錄會自己恢復；在那之間先用 `erase` 為 `ranges` 的專案或沒有專案設定檔燒錄，推論會進到只剩 recover 的狀態，這條路徑沒有單獨量過。在偵測不到核心的狀態下，`all` 的專案在重置步驟不到 1 秒就失敗，訊息結尾是目標重置失敗、尚未抹除的說明，不會被當成連不上 J-Link 而重試。所以整片抹除失敗之後，請用同一個 `all` 的專案重燒。細節見 docs/PROJECT-PROFILES.md 的「實測：整片抹除失敗之後的狀態」。追蹤於 tickets/flash-05。
- 燒錄逾時之後立即重燒，`erase` 為 `all` 的專案在 macOS 以加入先重置之後的程式實測 10 次全部成功、驗證相符；加入先重置之前的程式在這個情境下沒有量過。
- Windows 11（ARM64 虛擬機，x64 執行檔以模擬執行）上，`erase` 為 `all` 的專案正常燒錄與寫入途中強制停止後重燒都成功（2026-12-01，次數與耗時見 docs/PROJECT-PROFILES.md 的「實測：寫入被中止之後的整片抹除」）。這只確認重置步驟沒有造成退步，不是對策在 Windows 上的驗證：Windows 上從未重現過整片抹除的失敗。

## [1.1.0]

新增專案設定檔：同一個程式可以服務多個韌體專案，並可為專案加上側別判定、版本號顯示與整片抹除。沒有專案設定檔時，畫面沒有專案切換列，操作流程和 1.0 相同。

### Added
- 專案設定檔：專案根目錄下每個子資料夾是一個專案，資料夾名稱是專案 id，裡面的 `project.json` 是該專案的設定檔；韌體檔可以放在同一個資料夾，仍由操作員選檔。專案根目錄用啟動旗標 `-projects` 指定，未指定時依序找執行檔旁與上一層的 `sample` 資料夾。寫法見 docs/PROJECT-PROFILES.md（release zip 內附），範例見 examples/project.example.json。
- 設定檔不合規定時整個專案被略過，並在啟動的主控台與畫面顯示警告與原因，包含未知或重複的頂層欄位、`side` 與 `version` 內層重複的欄位（包含名稱只差在大小寫）、任何欄位的值不合規定、資料夾或 `project.json` 是連結（符號連結或 junction）。不會以缺了某項設定的狀態載入。`side`、`version`、`erase` 寫成 `null` 視同沒寫。
- 專案切換列：專案超過一個時顯示，L / R 成功計數依專案分開；切換專案會清空已選的韌體，燒錄中不能切換；清除計數只清目前的專案。只有一個專案時不顯示切換列。
- 從韌體內容判定 L / R（`side`）：選檔後自動判定，選好判定出的側別並停用另一側；判不出來、規則衝突或檔案不是有效的 Intel HEX 時，兩側與開始燒錄都停用，不能燒錄；判定的請求本身失敗時維持手動選擇並提示燒錄時仍會檢查。燒錄前後端會再判定一次，判定不成功或與送出的側別不同就拒絕。`bytes` 規則的位址必須寫成以 `0x` 或 `0X` 開頭的十六進位，寫錯時警告直接指出位址的格式。
- 設有側別規則的專案會嚴格檢查 `.hex` 的結構：結束記錄之後還有內容（包含兩個 `.hex` 直接接在一起）、資料位址重疊、單筆記錄跨 64 KiB、記錄格式或檢查碼錯誤等都視為無效，不能燒錄。沒有側別規則的專案不因 `.hex` 的結構擋下燒錄。
- 從韌體內容讀出版本號（`version`）：1 到 4 條 RE2 樣式，各剛好一個擷取群組；擷取結果須為 1 到 32 個可見的 ASCII 字元，所有合格結果一致才算讀到。讀到時檔案提示與燒錄軌跡顯示版本號，結果不一致或沒有合格結果時顯示讀不到版本。比對超過約 2 秒時顯示版本判定逾時，同一個專案在這次程式執行期間不再判定版本（之後立即得到逾時，不再等待），主控台印一行說明，重新啟動程式後恢復；其他專案不受影響。版本判定不影響燒錄。
- 抹除策略（`erase`）：預設 `ranges` 只清韌體涵蓋的範圍，與 1.0 相同；`all` 在燒錄前先重置目標再整片抹除，燒錄軌跡顯示「整片抹除…」，適用於要清掉晶片上殘留的舊資料，或開機區受保護而燒不進去的板子。整片抹除已經動到目標之後的失敗，包含逾時與強制停止，訊息結尾會說明目標已開始整片抹除、目前沒有完整的韌體、需要重新燒錄，以及重燒若仍失敗可能需要由工程人員執行 nrfutil device recover；抹除從頭到尾連不上 J-Link 而放棄時沒有這段說明。重置以連不上 J-Link 以外的原因失敗時不抹除，訊息結尾說明目標重置失敗、尚未抹除，接線與供電正常仍失敗時可能需要由工程人員執行 nrfutil device recover。重置與抹除步驟遇到連不上 J-Link 時，與燒錄步驟一樣自動重試。
- 新的判定 API `/api/inspect`；`/api/state` 的回應新增專案清單（含各專案是否有側別、版本規則與抹除策略）、專案警告，以及燒錄與安裝的逾時上限秒數。載入的專案超過一個時，`/api/flash` 與 `/api/inspect` 必須帶 `project` 指定專案，否則回「請指定專案」；`/api/reset` 不帶 `project` 時清除所有專案的計數。

### Changed
- 燒錄與安裝 device 命令進行中，按鈕顯示已經過的秒數；等待 30 秒與到逾時上限的八成時各在 log 提示一次。
- nrfutil 回報寫入位址落在受保護區域而燒錄失敗時，訊息改為說明需要整片抹除與處理方式，不再只有 nrfutil 的原文；沒有專案設定檔時，訊息提示建立專案設定檔並把 `erase` 設為 `all`。
- nrfutil 回報目標已啟用讀取保護時，訊息改為指出原因與處置：由工程人員執行 nrfutil device recover 後再燒錄，並提醒 recover 會清除晶片上所有內容。不自動重試；`ranges`、`all` 與沒有專案設定檔都適用。重置或整片抹除步驟就被讀取保護擋下時，不附上「目標已開始整片抹除」的說明。程式本身仍不提供 recover。

### Fixed
- 忙碌狀態的互斥：前一筆作業收尾與下一筆作業開始之間的極短空檔內，下一筆作業的忙碌狀態可能被前一筆清掉，讓第三筆作業得以同時使用同一顆 J-Link；現在不會。

### Known issues
- 燒錄或整片抹除途中 J-Link 掉線或斷電，可能使晶片進入讀取保護（2026-12-01 在 macOS 以 nRF54L 系列目標實測，四次裡三次發生）。之後抹除與燒錄都在約 1 秒內被拒，把 `erase` 設為 `all` 也救不回來；掉線當下的訊息可能只是一般的失敗，重燒時才出現讀取保護的提示。需要由工程人員手動執行 nrfutil device recover（會清除晶片上所有內容），之後即可正常燒錄。追蹤於 tickets/flash-05。
- 前一筆寫入被中止（強制停止）之後，不先重置就整片抹除有一定機率失敗（2026-12-01 在 macOS 以 nRF54L 系列目標實測 52 次裡 8 次，與等待多久再燒、J-Link 是否掉線都無關）。失敗時整片抹除等待記憶體控制器就緒逾時，之後目標連不上，nrfutil 回報偵測不到支援的核心；這不是讀取保護，所以不會出現讀取保護的提示，重燒與整片抹除都無效，只有由工程人員執行 nrfutil device recover 才恢復。`erase` 為 `ranges` 的專案在同樣的條件下 10 次都成功。整片抹除之前先重置，手動下指令 20 次全過。程式因此在整片抹除之前先重置目標。加入這個步驟之後，同樣的條件在 macOS 經程式實測 30 次全部成功（停止後 2 秒重燒 20 次、10 秒重燒 10 次）。晶片內部的機制沒有查明。萬一仍失敗，處置順序：失敗訊息結尾是目標已開始整片抹除或目標重置失敗的說明時，先確認接線與供電再重燒；重燒仍失敗，就找工程人員執行 recover。程式本身仍不提供 recover。尚未實機確認：開機區受保護的板子在先重置的流程下是否正常、治具沒有把重置腳接到 J-Link 時重置的行為、燒錄逾時之後立即重燒是否同樣會觸發這個問題。追蹤於 tickets/flash-05。

## [1.0.1]

可靠性修補：停止與收尾。操作流程不變。

### Changed
- 「待燒錄裝置」與「nRF Util」兩個區塊移到頁面最上方，先確認工具與裝置狀態再選韌體。

### Fixed
- 終端機按一次 Ctrl+C 不再中斷燒錄：nrfutil 改在獨立的行程群組執行（Windows 為不共用 console），不會和程式一起收到終端機的中斷訊號；程式照訊息所說等燒完才停止。
- 強制停止（作業進行中第二次 Ctrl+C）現在會中止 nrfutil 的整個行程樹並刪除暫存韌體，不再留下孤兒行程繼續寫入、也不再把韌體檔留在暫存目錄；結束碼改為 1，畫面提示目標可能只寫入一部分、需重新燒錄。
- 燒錄逾時時一併結束 nrfutil 啟動的子行程，不只最上層的 launcher。
- 開始停止後不再接受新的作業：停止當下還在上傳的燒錄請求不會在程式結束前才啟動 nrfutil。
- 偵測裝置因逾時或強制停止而中斷時，畫面顯示「偵測逾時」或「偵測已被強制中止」，不再誤報為找不到 J-Link 或晶片未供電。
- 燒錄開始時若列舉不到 J-Link，會自動重試列舉、最多等約 6 秒再繼續。強制停止後 J-Link 會短暫從列舉中消失，先前這段時間送出的燒錄會直接回「找不到 J-Link」。真的沒接 J-Link 時，錯誤因此晚幾秒出現。
- 燒錄時 nrfutil 回報連不上 J-Link 會自動重試，約 15 秒後仍連不上才回報錯誤。強制停止後約 5 秒內 J-Link 列舉得到但開不了，先前這時重燒只會看到英文的 nrfutil 錯誤。重試執行的步驟與手動重燒相同。
- 程式啟動時清除先前殘留在暫存目錄的韌體檔（只清超過燒錄逾時上限的舊檔），處理程式被系統強制結束或當機後留下的檔案。
- 上傳 nrfutil 之後，回應的狀態不再誤報為忙碌中。

### Internal
- Windows 的行程隔離與整棵行程樹的終止有了自動測試，CI 新增在 Windows runner 上執行的測試 job。
- 新增 docs/TESTING.md，說明各項測試與驗證需不需要 Windows VM。

### Known issues
- Windows 上燒錄進行中關閉主控台視窗：系統約 5 秒後強制結束程式，nrfutil 仍會把燒錄寫完，但結果與計數遺失（先前的行為是寫到一半被中斷）；殘留的暫存韌體檔在下次啟動時清除。燒錄中請改關 app 視窗或按 Ctrl+C。追蹤於 tickets/run-04。
- 連不上 J-Link 以外的燒錄失敗（例如寫入途中接觸不良）不會自動重試。發版後的實測發現，寫入途中 J-Link 掉線可能使晶片進入讀取保護，這時重燒無效，處置見 1.1.0 的 Known issues。

## [1.0.0]

首個正式版。內容與 0.1.6 相同，宣告介面與操作流程穩定，0.1.x 系列的功能自此視為正式基線：

- 燒錄流程：外部 .hex 選取、L/R 側別、燒錄與成功計數、清除計數；燒錄期間 UI 鎖定、瀏覽器斷線不中斷硬體寫入、關窗前確認。
- 環境偵測：preflight 回報 nrfutil core / device 版本與 SEGGER J-Link 實際安裝版本；偵測裝置按鈕分別回報 J-Link 與 MCU 存在狀態；一鍵安裝 device 命令（已安裝自動灰化）。
- 交付：release zip 內附 nrfutil（3rd/），解壓即用；zip 佈局鏡射開發樹；SHA256SUMS 與內容驗證納入 release workflow。
- 品質：Go 單元測試與 Playwright UI 功能測試（CI 全跑），macOS 與 Windows（Parallels VM）雙平台實測驗證。

## [0.1.6]

### Fixed
- busy 狀態釋放改為 panic-safe：flash 與 install-device handler 補上與其他 handler 一致的 defer 安全網，避免極端情況下 busy 卡死導致所有操作回 409、需重啟才能恢復。

### Changed
- CI 警告清理（Go cache 與 Node 20 actions）。
- 文件：AGENTS.md 新增 prlctl Windows VM 驗證流程（實測過的 EncodedCommand、共享交換、host 端拍照與各坑）；README 補手動補發 release 流程；tickets 全面稽核校正（package-02/release-02/run-04/package-04/test-01 過時敘述、補交叉引用）。

## [0.1.5]

### Added
- 偵測裝置按鈕：一鍵回報兩個獨立狀態——J-Link 是否連接（`nrfutil device list`）與 MCU 是否存在（`nrfutil device device-info` 實際讀晶片），各自紅綠顯示；無探針或無晶片時給出明確指引，macOS 與 Windows 同流程。
- preflight 顯示 SEGGER J-Link 實際安裝版本（如 `SEGGER J-Link V9.60 OK`）：解析 SEGGER pack 目錄（V960、V924a 形式）、優先採 active install 或最新版；缺 J-Link 或讀不到版本時，訊息附上 nrfutil device 命令的 tested 版（如 V9.24a）指出該裝哪版。

### Changed
- 「安裝 device 命令」按鈕在 device 命令已安裝時灰化並顯示已安裝，不再可重複觸發。

## [0.1.4]

### Fixed
- 燒錄中的 UI 鎖定：先前 flash 送出後 UI 會短暫解鎖，操作員可能誤按清除計數或安裝等按鈕；現在整段燒錄期間確實鎖住，且燒錄中重新整理或關閉視窗會先跳確認。
- 燒錄／安裝不再被瀏覽器斷線中斷：重新整理、關閉視窗或連線瞬斷不會再腰斬正在進行的 nrfutil（避免半寫入的目標）；關閉視窗時若仍在燒錄，會等到完成才停止服務（可再按一次 Ctrl+C 強制停止）。

### Changed
- release 產物加上 SHA256SUMS 回驗與 zip 內容檢查；CI 升到 Node 22 並修正 go.sum 快取警告。

## [0.1.3]

### Fixed
- 後端斷線時的按鈕鎖定：離線（無法連線本機服務）時，除了 flash，清除計數與安裝 device 命令按鈕也一併停用，避免按下去才報錯；先前只有 flash 會停用。

### Added
- Playwright 功能測試套件：以 route mock 涵蓋 UI 的所有按鈕與輸入（firmware/tool 選檔、L/R 選側、燒錄成功/失敗/忙碌/離線、清除計數、安裝 device 命令），不需 nrfutil 或 J-Link 硬體即可執行；CI 新增 ui-test job 一併跑過。

## [0.1.2]

### Added
- 內附 nrfutil：release zip 依平台附上 `3rd/nrfutil`（macOS）/ `3rd/nrfutil.exe`（Windows），程式啟動自動採用（優先序 `NRFUTIL_PATH` > 內附 `3rd/` > PATH），macOS 並自動清除 quarantine 與補上執行權限；工站不必另裝或手動指定 nrfutil core。UI 的 nRF Util 選取項目會標示使用內附版本。

### Fixed
- J-Link 偵測改為同時掃 SEGGER 標準安裝路徑（Windows `C:\Program Files\SEGGER\JLink[_V*]`、macOS `/Applications/SEGGER/JLink*`）與 PATH：安裝 J-Link 後不必手動設 PATH 即可轉綠。缺 J-Link 時的訊息會附上 nrfutil 回報的 tested 版，指出該裝哪一版。

## [0.1.1]

### Fixed
- macOS 雙擊啟動：release zip 佈局改為鏡射開發樹（執行檔在 `dist/`），修正舊平整 zip 導致啟動器找不到執行檔的問題。

### Changed
- 移除 `exec.command`：執行檔本身即為雙擊啟動目標（macOS 由 Finder 以終端機執行 Unix 執行檔）。
- release zip 只附兩份文件：`CHANGELOG.md`（版本演進）與 `docs/INSTALL-AND-RUN.md`（安裝 toolchain 與執行）；`docs/INSTALL-TOOLS.md` 內容併入 INSTALL-AND-RUN 後移除。
- 文件修正：AGENTS.md 專案結構與建置指令對齊實際 flat 佈局。

## [0.1.0]

### Added
- Go 內建 browser app-window session：偵測 Chrome / Edge / Chromium / Brave，以獨立 profile 的 `--app` 視窗開啟；關窗或 Ctrl+C 即停止服務。
- App 內指定 nrfutil 執行檔（`/api/tool`，同 `.hex` 選檔 UX）與一鍵安裝 device 命令（`/api/install-device`，串流輸出到終端）。
- 版本戳記：`-version` 旗標、console 啟動 banner 與 UI footer 顯示版本（`-ldflags -X` 注入）。
- 多平台建置與打包 `Makefile`（`build` / `dist` / `package`），產出 per-platform zip 與 `SHA256SUMS`。
- GitHub Actions：CI（gofmt / vet / test / cross build）與 tag 觸發的 Release 流程。
- 文件：nRF Util 元件與版本管理、Windows / Parallels 驗證紀錄、build→run pipeline tickets。

### Changed
- 啟動改為單一自足執行檔：移除 `exec.sh` / `exec.bat` / `scripts/browser-app.sh`；README 改為「雙擊平台 exe」。
- J-Link 版本以 `nrfutil device --version` 報的 tested 版為準（現 V9.24a），不再以某台機器現裝版為基準。
- 移除 macOS Intel（darwin/amd64）目標；只出 Windows amd64 與 macOS Apple Silicon。
