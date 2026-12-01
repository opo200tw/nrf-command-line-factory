# flash-04: 燒錄期間沒有進度回饋

- 階段: Flash
- 優先: P3
- 狀態: todo

## 背景
2026-12-01 實測：nrfutil 在非終端機模式下不輸出進度，一次燒錄的串流只有準備、J-Link 序號、結果三個事件，中間約十秒畫面只有一個進行中的標記。操作員看不出燒錄是在進行還是卡住。

這也表示先前審查擔心的「進度輸出造成事件與畫面元素膨脹」，以這次實測的 nrfutil 版本不會發生。

## 驗收條件
- [ ] 評估 nrfutil 的 JSON 輸出是否帶進度事件
- [ ] 畫面在燒錄期間顯示經過時間或進度
- [ ] 逾時前有明顯提示

## 相關
- 檔案: cmd/nrf-factory/main.go, cmd/nrf-factory/web/index.html
- 依賴: -
- GitHub issue: 25
- 實測紀錄: .docs/reviews/2026-12-01-hardware-test-and-gaps.md
