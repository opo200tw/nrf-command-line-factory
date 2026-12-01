package main

import (
	"fmt"
	"net"
	"net/http"
	"strings"
)

func validateListenAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		if strings.EqualFold(host, "localhost") {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return fmt.Errorf("監聽位址 %q 不是 loopback 位址：只接受 loopback 位址，例如 127.0.0.1:17832 或 127.0.0.1:0（隨機埠）", addr)
}

func serverHandler(a *app, authority string) http.Handler {
	return requestGuard(authority, a.routes())
}

func requestGuard(authority string, next http.Handler) http.Handler {
	origin := "http://" + authority
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hostMatches(r.Host, authority) {
			writeError(w, http.StatusForbidden, "拒絕的請求：Host 不符")
			return
		}
		origins := r.Header.Values("Origin")
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead
		if !(safe && len(origins) == 0) && !(len(origins) == 1 && origins[0] == origin) {
			writeError(w, http.StatusForbidden, "拒絕的請求：來源不符")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hostMatches(got, authority string) bool {
	gotHost, gotPort, err := net.SplitHostPort(got)
	if err != nil {
		return false
	}
	wantHost, wantPort, err := net.SplitHostPort(authority)
	if err != nil {
		return false
	}
	return strings.EqualFold(gotHost, wantHost) && gotPort == wantPort
}
