package main

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"
)

const (
	testAuthority = "127.0.0.1:17832"
	testOrigin    = "http://" + testAuthority
	testToken     = "test-session-token"
)

func TestValidateListenAddr(t *testing.T) {
	cases := []struct {
		addr string
		ok   bool
	}{
		{"127.0.0.1:0", true},
		{"[::1]:0", true},
		{"localhost:17832", true},
		{"LOCALHOST:1", true},
		{"127.0.0.2:1", true},
		{":17832", false},
		{"0.0.0.0:1", false},
		{"[::]:1", false},
		{"192.168.1.5:1", false},
		{"example.com:1", false},
		{"127.0.0.1", false},
		{"", false},
		{"127.0.0.1:80", false},
	}
	for _, tc := range cases {
		t.Run(tc.addr, func(t *testing.T) {
			err := validateListenAddr(tc.addr)
			if tc.ok && err != nil {
				t.Errorf("validateListenAddr(%q) = %v, want accepted", tc.addr, err)
			}
			if !tc.ok && err == nil {
				t.Errorf("validateListenAddr(%q) accepted, want rejected", tc.addr)
			}
		})
	}
}

func TestCheckBoundAddr(t *testing.T) {
	cases := []struct {
		name string
		addr net.Addr
		ok   bool
	}{
		{"ipv4 loopback", &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 17832}, true},
		{"ipv6 loopback", &net.TCPAddr{IP: net.ParseIP("::1"), Port: 17832}, true},
		{"unspecified", &net.TCPAddr{IP: net.ParseIP("0.0.0.0"), Port: 17832}, false},
		{"lan", &net.TCPAddr{IP: net.ParseIP("192.168.1.5"), Port: 17832}, false},
		{"not tcp", &net.UnixAddr{Name: "/tmp/nrf-factory.sock", Net: "unix"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkBoundAddr(tc.addr)
			if tc.ok && err != nil {
				t.Errorf("checkBoundAddr(%v) = %v, want accepted", tc.addr, err)
			}
			if !tc.ok && err == nil {
				t.Errorf("checkBoundAddr(%v) accepted, want rejected", tc.addr)
			}
		})
	}
}

func serveGuarded(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func assertForbidden(t *testing.T, recorder *httptest.ResponseRecorder, message string) {
	t.Helper()
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusForbidden, recorder.Body.String())
	}
	if got := decodeAPIError(t, recorder); got != message {
		t.Errorf("error = %q, want %q", got, message)
	}
}

func TestGuardChecksHost(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	handler := serverHandler(application, testAuthority, testToken)
	cases := []struct {
		name string
		host string
		ok   bool
	}{
		{"matching", testAuthority, true},
		{"empty", "", false},
		{"localhost same port", "localhost:17832", false},
		{"other domain", "attacker.example:17832", false},
		{"same host other port", "127.0.0.1:17833", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
			request.Host = tc.host
			request.Header.Set(sessionTokenHeader, testToken)
			recorder := serveGuarded(handler, request)
			if tc.ok {
				if recorder.Code != http.StatusOK {
					t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
				}
				return
			}
			assertForbidden(t, recorder, "拒絕的請求：Host 不符")
		})
	}
}

func TestGuardChecksOriginOnPost(t *testing.T) {
	cases := []struct {
		name   string
		method string
		origin []string
		ok     bool
	}{
		{"matching", http.MethodPost, []string{testOrigin}, true},
		{"null", http.MethodPost, []string{"null"}, false},
		{"missing", http.MethodPost, nil, false},
		{"other port", http.MethodPost, []string{"http://127.0.0.1:17833"}, false},
		{"https", http.MethodPost, []string{"https://" + testAuthority}, false},
		{"trailing slash", http.MethodPost, []string{testOrigin + "/"}, false},
		{"options without origin", http.MethodOptions, nil, false},
		{"two origins one matching", http.MethodPost, []string{testOrigin, "http://attacker.example"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			application := newApp("nrfutil", nil, true, "ready")
			application.projects[0].leftCount, application.projects[0].rightCount = 2, 3
			request := httptest.NewRequest(tc.method, "/api/reset", nil)
			request.Host = testAuthority
			for _, origin := range tc.origin {
				request.Header.Add("Origin", origin)
			}
			request.Header.Set(sessionTokenHeader, testToken)
			recorder := serveGuarded(serverHandler(application, testAuthority, testToken), request)
			state := application.currentSnapshot()
			if tc.ok {
				if recorder.Code != http.StatusOK {
					t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
				}
				if state.LeftCount != 0 || state.RightCount != 0 {
					t.Errorf("counts = %d/%d after an accepted reset, want 0/0", state.LeftCount, state.RightCount)
				}
				return
			}
			assertForbidden(t, recorder, "拒絕的請求：來源不符")
			if state.LeftCount != 2 || state.RightCount != 3 {
				t.Errorf("counts = %d/%d after a rejected reset, want 2/3 untouched", state.LeftCount, state.RightCount)
			}
		})
	}
}

func TestGuardOriginOnGet(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	handler := serverHandler(application, testAuthority, testToken)

	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.Host = testAuthority
	request.Header.Set(sessionTokenHeader, testToken)
	if recorder := serveGuarded(handler, request); recorder.Code != http.StatusOK {
		t.Fatalf("GET without Origin: status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.Host = testAuthority
	request.Header.Set("Origin", "http://attacker.example")
	request.Header.Set(sessionTokenHeader, testToken)
	assertForbidden(t, serveGuarded(handler, request), "拒絕的請求：來源不符")
}

type countingReader struct {
	reader io.Reader
	read   atomic.Int64
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.reader.Read(p)
	r.read.Add(int64(n))
	return n, err
}

func TestGuardRejectedToolUploadTouchesNothing(t *testing.T) {
	tempDir := isolateTemp(t)
	var probeCalls atomic.Int32
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{ready: true}
	}

	request := toolRequest(t, "nrfutil", "fake-binary")
	body := &countingReader{reader: request.Body}
	request.Body = io.NopCloser(body)
	request.Host = testAuthority
	request.Header.Set("Origin", "http://attacker.example")

	assertForbidden(t, serveGuarded(serverHandler(application, testAuthority, testToken), request), "拒絕的請求：來源不符")
	if got := body.read.Load(); got != 0 {
		t.Errorf("guard read %d bytes of the rejected body, want 0", got)
	}
	assertToolUntouched(t, application, tempDir, &probeCalls)
}

func TestGuardRejectedFlashTouchesNothing(t *testing.T) {
	tempDir := isolateTemp(t)
	var runnerCalls atomic.Int32
	application := newApp("nrfutil", func(context.Context, string, []string, io.Writer) error {
		runnerCalls.Add(1)
		return nil
	}, true, "ready")

	request := flashRequest(t, "L", "left.hex", ":00000001FF\n")
	request.Host = testAuthority
	request.Header.Set("Origin", "null")

	assertForbidden(t, serveGuarded(serverHandler(application, testAuthority, testToken), request), "拒絕的請求：來源不符")
	if got := runnerCalls.Load(); got != 0 {
		t.Errorf("nrfutil ran %d time(s) for a rejected flash", got)
	}
	if application.isBusy() {
		t.Error("still busy after the rejected flash returned")
	}
	saved, err := filepath.Glob(filepath.Join(tempDir, "nrf-factory-*.hex"))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 0 {
		t.Errorf("rejected flash wrote temporary firmware: %v", saved)
	}
}

func TestGuardChecksSessionToken(t *testing.T) {
	cases := []struct {
		name   string
		tokens []string
		ok     bool
	}{
		{"matching", []string{testToken}, true},
		{"missing", nil, false},
		{"empty", []string{""}, false},
		{"wrong", []string{"not-the-token"}, false},
		{"prefix", []string{testToken[:len(testToken)-1]}, false},
		{"two tokens one matching", []string{testToken, "not-the-token"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			application := newApp("nrfutil", nil, true, "ready")
			application.projects[0].leftCount, application.projects[0].rightCount = 2, 3
			handler := serverHandler(application, testAuthority, testToken)

			get := httptest.NewRequest(http.MethodGet, "/api/state", nil)
			get.Host = testAuthority
			post := httptest.NewRequest(http.MethodPost, "/api/reset", nil)
			post.Host = testAuthority
			post.Header.Set("Origin", testOrigin)
			for _, token := range tc.tokens {
				get.Header.Add(sessionTokenHeader, token)
				post.Header.Add(sessionTokenHeader, token)
			}

			getRecorder := serveGuarded(handler, get)
			postRecorder := serveGuarded(handler, post)
			state := application.currentSnapshot()
			if tc.ok {
				if getRecorder.Code != http.StatusOK {
					t.Fatalf("GET status = %d, want %d, body = %s", getRecorder.Code, http.StatusOK, getRecorder.Body.String())
				}
				if postRecorder.Code != http.StatusOK {
					t.Fatalf("POST status = %d, want %d, body = %s", postRecorder.Code, http.StatusOK, postRecorder.Body.String())
				}
				if state.LeftCount != 0 || state.RightCount != 0 {
					t.Errorf("counts = %d/%d after an accepted reset, want 0/0", state.LeftCount, state.RightCount)
				}
				return
			}
			assertForbidden(t, getRecorder, sessionTokenMismatch)
			assertForbidden(t, postRecorder, sessionTokenMismatch)
			if state.LeftCount != 2 || state.RightCount != 3 {
				t.Errorf("counts = %d/%d after a rejected reset, want 2/3 untouched", state.LeftCount, state.RightCount)
			}
		})
	}
}

func TestGuardEmptyServerTokenRejectsAPI(t *testing.T) {
	handler := serverHandler(newApp("nrfutil", nil, true, "ready"), testAuthority, "")
	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.Host = testAuthority
	request.Header.Set(sessionTokenHeader, "")
	assertForbidden(t, serveGuarded(handler, request), sessionTokenMismatch)
}

func TestGuardIndexNeedsNoToken(t *testing.T) {
	handler := serverHandler(newApp("nrfutil", nil, true, "ready"), testAuthority, testToken)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Host = testAuthority
	recorder := serveGuarded(handler, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
}

func TestGuardRejectedTokenToolUploadTouchesNothing(t *testing.T) {
	tempDir := isolateTemp(t)
	var probeCalls atomic.Int32
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{ready: true}
	}

	request := toolRequest(t, "nrfutil", "fake-binary")
	body := &countingReader{reader: request.Body}
	request.Body = io.NopCloser(body)
	request.Host = testAuthority
	request.Header.Set("Origin", testOrigin)
	request.Header.Set(sessionTokenHeader, "not-the-token")

	assertForbidden(t, serveGuarded(serverHandler(application, testAuthority, testToken), request), sessionTokenMismatch)
	if got := body.read.Load(); got != 0 {
		t.Errorf("guard read %d bytes of the rejected body, want 0", got)
	}
	assertToolUntouched(t, application, tempDir, &probeCalls)
}

func TestGuardRejectedTokenFlashTouchesNothing(t *testing.T) {
	tempDir := isolateTemp(t)
	var runnerCalls atomic.Int32
	application := newApp("nrfutil", func(context.Context, string, []string, io.Writer) error {
		runnerCalls.Add(1)
		return nil
	}, true, "ready")

	request := flashRequest(t, "L", "left.hex", ":00000001FF\n")
	request.Host = testAuthority
	request.Header.Set("Origin", testOrigin)

	assertForbidden(t, serveGuarded(serverHandler(application, testAuthority, testToken), request), sessionTokenMismatch)
	if got := runnerCalls.Load(); got != 0 {
		t.Errorf("nrfutil ran %d time(s) for a flash without a token", got)
	}
	if application.isBusy() {
		t.Error("still busy after the rejected flash returned")
	}
	saved, err := filepath.Glob(filepath.Join(tempDir, "nrf-factory-*.hex"))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 0 {
		t.Errorf("rejected flash wrote temporary firmware: %v", saved)
	}
}

func TestNewSessionToken(t *testing.T) {
	first, err := newSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	second, err := newSessionToken()
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Errorf("two tokens are identical: %q", first)
	}
	for _, token := range []string{first, second} {
		if len(token) != base64.RawURLEncoding.EncodedLen(32) {
			t.Errorf("token %q has length %d, want %d", token, len(token), base64.RawURLEncoding.EncodedLen(32))
		}
		for _, c := range token {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				t.Errorf("token %q contains %q, want only URL-safe base64 characters", token, c)
			}
		}
	}
}

func splitPrintedURL(t *testing.T, printed string) (base, token string) {
	t.Helper()
	parsed, err := url.Parse(printed)
	if err != nil {
		t.Fatalf("printed URL %q: %v", printed, err)
	}
	fragment, err := url.ParseQuery(parsed.Fragment)
	if err != nil {
		t.Fatalf("printed URL %q fragment: %v", printed, err)
	}
	token = fragment.Get("token")
	if token == "" {
		t.Fatalf("printed URL %q carries no #token=", printed)
	}
	return parsed.Scheme + "://" + parsed.Host, token
}

func getWithToken(base, token, path string) (*http.Response, error) {
	request, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set(sessionTokenHeader, token)
	return http.DefaultClient.Do(request)
}
