package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strings"
)

func validateListenAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	loopback := false
	if err == nil {
		if strings.EqualFold(host, "localhost") {
			loopback = true
		} else if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			loopback = true
		}
	}
	if !loopback {
		return fmt.Errorf("監聽位址 %q 不是 loopback 位址：只接受 loopback 位址，例如 127.0.0.1:17832 或 127.0.0.1:0（隨機埠）", addr)
	}
	if p, err := net.LookupPort("tcp", port); err == nil && p == 80 {
		return fmt.Errorf("監聽位址 %q 使用埠 80：瀏覽器對埠 80 會省略埠號，與來源檢查不相容，請改用其他埠", addr)
	}
	return nil
}

func checkBoundAddr(addr net.Addr) error {
	if tcp, ok := addr.(*net.TCPAddr); ok && tcp.IP.IsLoopback() {
		return nil
	}
	return fmt.Errorf("實際監聽的位址 %s 不是 loopback 位址", addr)
}

const (
	sessionTokenHeader   = "X-NRF-Factory-Token"
	sessionTokenMismatch = "連線金鑰不符：請用程式開啟的視窗，或主控台印出的完整網址（含 # 之後）；程式重啟後要用新網址"
)

func newSessionToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func serverHandler(a *app, authority, token string) http.Handler {
	return requestGuard(authority, token, a.routes())
}

func requestGuard(authority, token string, next http.Handler) http.Handler {
	origin := "http://" + authority
	want := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != authority {
			writeError(w, http.StatusForbidden, "拒絕的請求：Host 不符")
			return
		}
		origins := r.Header.Values("Origin")
		safe := r.Method == http.MethodGet
		if !(safe && len(origins) == 0) && !(len(origins) == 1 && origins[0] == origin) {
			writeError(w, http.StatusForbidden, "拒絕的請求：來源不符")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			tokens := r.Header.Values(sessionTokenHeader)
			if len(want) == 0 || len(tokens) != 1 || subtle.ConstantTimeCompare([]byte(tokens[0]), want) != 1 {
				writeError(w, http.StatusForbidden, sessionTokenMismatch)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
