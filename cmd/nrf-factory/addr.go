package main

const profileInUseMessage = "nRF Factory 已經在執行（瀏覽器設定檔使用中）。請關閉舊的視窗後再啟動。"

func listenErrorMessage(addr string, err error) (string, bool) {
	if !isAddrInUse(err) {
		return "", false
	}
	return "無法在 " + addr + " 啟動：這個位址已被使用。nRF Factory 可能已經在執行，請關閉舊的視窗，或改用其他的 -addr。", true
}
