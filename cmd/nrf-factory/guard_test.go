package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

const (
	testAuthority = "127.0.0.1:17832"
	testOrigin    = "http://" + testAuthority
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
	handler := serverHandler(application, testAuthority)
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
			recorder := serveGuarded(serverHandler(application, testAuthority), request)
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
	handler := serverHandler(application, testAuthority)

	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.Host = testAuthority
	if recorder := serveGuarded(handler, request); recorder.Code != http.StatusOK {
		t.Fatalf("GET without Origin: status = %d, want %d, body = %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.Host = testAuthority
	request.Header.Set("Origin", "http://attacker.example")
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

	assertForbidden(t, serveGuarded(serverHandler(application, testAuthority), request), "拒絕的請求：來源不符")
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

	assertForbidden(t, serveGuarded(serverHandler(application, testAuthority), request), "拒絕的請求：來源不符")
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
