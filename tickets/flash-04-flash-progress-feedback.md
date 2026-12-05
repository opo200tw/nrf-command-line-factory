# flash-04: 燒錄期間沒有進度回饋

- 階段: Flash
- 優先: P3
- 狀態: done

## 背景
2026-12-01 實測：nrfutil 在非終端機模式下不輸出進度，一次燒錄的串流只有準備、J-Link 序號、結果三個事件，中間約十秒畫面只有一個進行中的標記。操作員看不出燒錄是在進行還是卡住。

這也表示先前審查擔心的「進度輸出造成事件與畫面元素膨脹」，以這次實測的 nrfutil 版本不會發生。

## 驗收條件
- [ ] 評估 nrfutil 的 JSON 輸出是否帶進度事件（沒有做；經過秒數與兩則提示已回答「是在進行還是卡住」，需要真正的進度條時再另開 ticket）
- [x] 畫面在燒錄期間顯示經過時間或進度
- [x] 逾時前有明顯提示

## 進度

- 已實作經過時間：燒錄進行中，按鈕顯示已經過的秒數（原本安裝 device 命令時也顯示，那個按鈕已在 #117 移除）；等滿 30 秒時 log 顯示「已等待 30 秒，nrfutil 仍在執行…」，到逾時上限的八成時顯示一次即將逾時的提示。逾時上限由 `/api/state` 的回應提供。測試在 tests/flash-progress.spec.ts。
- nrfutil JSON 輸出是否帶進度事件：repo 內沒有評估紀錄，未勾。
- 待測：實機燒錄時按鈕秒數的實際顯示。

## 相關
- 檔案: cmd/nrf-factory/main.go, cmd/nrf-factory/web/index.html
- 依賴: -
- GitHub issue: 25
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
