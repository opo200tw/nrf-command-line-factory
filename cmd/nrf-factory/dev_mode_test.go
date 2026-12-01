package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestToolUploadForbiddenOutsideDevMode(t *testing.T) {
	tempDir := isolateTemp(t)
	var probeCalls atomic.Int32
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{ready: true}
	}

	upload := toolRequest(t, "nrfutil", fakeToolBinary())
	body := &countingReader{reader: upload.Body}
	upload.Body = io.NopCloser(body)
	recorder := httptest.NewRecorder()
	application.handleTool(recorder, upload)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d, body = %s", recorder.Code, http.StatusForbidden, recorder.Body.String())
	}
	if got := decodeAPIError(t, recorder); got != "上傳 nrfutil 只在開發者模式（-dev）開放" {
		t.Errorf("error = %q", got)
	}
	if got := body.read.Load(); got != 0 {
		t.Errorf("handler read %d bytes of the refused body, want 0", got)
	}
	assertToolUntouched(t, application, tempDir, &probeCalls)
	if dir := application.toolDir; dir != "" {
		t.Errorf("tool directory %q was created", dir)
	}
}

func TestToolUploadOutsideDevModeKeepsGuardOrder(t *testing.T) {
	isolateTemp(t)
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	handler := serverHandler(application, testAuthority)

	cases := []struct {
		name   string
		host   string
		origin string
		want   string
	}{
		{"wrong host", "evil.example:17832", testOrigin, "拒絕的請求：Host 不符"},
		{"wrong origin", testAuthority, "http://attacker.example", "拒絕的請求：來源不符"},
		{"allowed request", testAuthority, testOrigin, "上傳 nrfutil 只在開發者模式（-dev）開放"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := toolRequest(t, "nrfutil", fakeToolBinary())
			request.Host = tc.host
			request.Header.Set("Origin", tc.origin)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d", recorder.Code, http.StatusForbidden)
			}
			if got := decodeAPIError(t, recorder); got != tc.want {
				t.Errorf("error = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestToolUploadOutsideDevModeStillRejectsWrongMethod(t *testing.T) {
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	recorder := httptest.NewRecorder()
	application.handleTool(recorder, httptest.NewRequest(http.MethodGet, "/api/tool", nil))
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusMethodNotAllowed)
	}
}

func stateAfterPreflight(t *testing.T, command string) (toolStatus, snapshot) {
	t.Helper()
	status := preflight(command)
	application := newApp(command, nil, status.ready, status.message)
	application.deviceReady = status.deviceReady
	application.toolMissing = status.nrfutilMissing()
	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	return status, state
}

func TestStateReportsToolMissingOnlyWithoutNRFUtil(t *testing.T) {
	isolatePreflight(t)
	_, state := stateAfterPreflight(t, "nrfutil")
	if !state.ToolMissing || state.ToolReady {
		t.Errorf("without nrfutil: toolMissing = %v, toolReady = %v; want true, false", state.ToolMissing, state.ToolReady)
	}
}

func TestStateDoesNotReportToolMissingWhenJLinkVersionIsUnreadable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake nrfutil is a /bin/sh script, which Windows cannot execute")
	}
	jlinkRoot := isolatePreflight(t)
	dir := filepath.Join(jlinkRoot, "JLink_custom")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "JLinkExe"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	deviceWithoutJLinkVersion := `if [ "$1" = "device" ] && [ "$2" = "--version" ] && [ "$3" != "--json" ]; then
  echo "nrfutil-device 0.0.0-fake"
  exit 0
fi
`
	status, state := stateAfterPreflight(t, writeFakeNRFUtil(t, fakeCoreAnswer+deviceWithoutJLinkVersion))

	if !strings.Contains(status.message, "讀不到安裝版本") {
		t.Fatalf("preflight message = %q, want the unreadable J-Link version case", status.message)
	}
	if state.ToolReady || state.ToolMissing {
		t.Errorf("toolReady = %v, toolMissing = %v; want false, false", state.ToolReady, state.ToolMissing)
	}
	if strings.Contains(state.ToolMessage, "找不到 nrfutil") {
		t.Errorf("toolMessage = %q, want the J-Link status kept", state.ToolMessage)
	}
}

func TestStateReportsDevModeAndToolWarnings(t *testing.T) {
	cases := []struct {
		name     string
		dev      bool
		warnings []string
	}{
		{"production", false, nil},
		{"production with ignored NRFUTIL_PATH", false, []string{ignoredNRFUtilPath}},
		{"developer mode", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			application := newApp("nrfutil", nil, true, "ready")
			application.devMode = tc.dev
			application.toolWarnings = tc.warnings

			recorder := httptest.NewRecorder()
			application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
			body := recorder.Body.String()
			var state snapshot
			if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
				t.Fatal(err)
			}
			if state.DevMode != tc.dev {
				t.Errorf("devMode = %v, want %v", state.DevMode, tc.dev)
			}
			if !strings.Contains(body, `"devMode":`) {
				t.Errorf("devMode is missing from the state: %s", body)
			}
			if len(tc.warnings) == 0 {
				if strings.Contains(body, "toolWarnings") {
					t.Errorf("toolWarnings must be omitted when empty: %s", body)
				}
				return
			}
			if len(state.ToolWarnings) != 1 || state.ToolWarnings[0] != "已忽略 NRFUTIL_PATH（需 -dev）" {
				t.Errorf("toolWarnings = %q", state.ToolWarnings)
			}
		})
	}
}
