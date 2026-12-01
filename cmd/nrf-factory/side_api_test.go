package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func sideHex(text string) string {
	return hexRecord(0x00, 0x0000, []byte(text)) + hexEOF()
}

func sideApp(t *testing.T, runner commandRunner) *app {
	t.Helper()
	application := newApp("nrfutil", runner, true, "ready")
	application.setProjects([]project{
		{id: "plain", name: "無規則"},
		{id: "sided", name: "有規則", side: []sideRule{textRule}},
	}, nil)
	return application
}

func inspectRequest(t *testing.T, projectID string, firmware *string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if projectID != "" {
		if err := writer.WriteField("project", projectID); err != nil {
			t.Fatal(err)
		}
	}
	if firmware != nil {
		part, err := writer.CreateFormFile("firmware", "fw.hex")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, *firmware); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/inspect", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func inspect(t *testing.T, handler http.Handler, projectID, firmware string) (int, inspectResult, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, inspectRequest(t, projectID, &firmware))
	var result inspectResult
	if recorder.Code == http.StatusOK {
		var fields map[string]any
		if err := json.Unmarshal(recorder.Body.Bytes(), &fields); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"status", "side", "message", "versionStatus", "version"} {
			if _, ok := fields[key]; !ok {
				t.Fatalf("inspect field %q missing in %s", key, recorder.Body.String())
			}
		}
		if len(fields) != 5 {
			t.Fatalf("inspect fields = %v", fields)
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
	}
	return recorder.Code, result, recorder.Body.String()
}

func TestStateReportsSideDetection(t *testing.T) {
	application := sideApp(t, nil)
	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range state.Projects {
		got[p.ID] = p.SideDetection
	}
	if want := map[string]bool{"plain": false, "sided": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("sideDetection = %v, want %v", got, want)
	}
	if !strings.Contains(recorder.Body.String(), `"sideDetection":false`) {
		t.Fatalf("sideDetection false must be present: %s", recorder.Body.String())
	}
}

func TestInspectStatuses(t *testing.T) {
	handler := sideApp(t, nil).routes()
	cases := []struct {
		name     string
		project  string
		firmware string
		want     sideResult
	}{
		{"disabled", "plain", "not a hex file", sideResult{Status: "disabled"}},
		{"invalid", "sided", "not a hex file", sideResult{Status: "invalid", Message: "韌體不是有效的 Intel HEX"}},
		{"detected L", "sided", sideHex("..SIDE=L.."), sideResult{Status: "detected", Side: "L", Message: "韌體判定為 L 側"}},
		{"detected R", "sided", sideHex("SIDE=R"), sideResult{Status: "detected", Side: "R", Message: "韌體判定為 R 側"}},
		{"unknown", "sided", sideHex("nothing"), sideResult{Status: "unknown", Message: "韌體內容不符合此專案的側別規則"}},
		{"conflict", "sided", sideHex("SIDE=L SIDE=R"), sideResult{Status: "conflict", Message: "無法判定韌體側別：規則結果互相矛盾"}},
	}
	for _, c := range cases {
		code, got, body := inspect(t, handler, c.project, c.firmware)
		if code != http.StatusOK || got.sideResult != c.want {
			t.Errorf("%s: status = %d, result = %+v, want %+v (body %s)", c.name, code, got, c.want, body)
		}
	}
}

func TestInspectRejectsBadRequests(t *testing.T) {
	application := sideApp(t, nil)
	handler := application.routes()

	code, _, body := inspect(t, handler, "missing", sideHex("SIDE=L"))
	if code != http.StatusBadRequest || !strings.Contains(body, "未知的專案") {
		t.Fatalf("unknown project: status = %d, body = %s", code, body)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, inspectRequest(t, "sided", nil))
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "請選擇韌體檔案") {
		t.Fatalf("missing firmware: status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/inspect", nil))
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET: status = %d, allow = %q", recorder.Code, recorder.Header().Get("Allow"))
	}
}

func TestInspectIgnoresBusyAndStopping(t *testing.T) {
	application := sideApp(t, nil)
	handler := application.routes()
	gen, ok := application.beginFlash()
	if !ok {
		t.Fatal("could not start flash")
	}
	defer application.clearBusy(gen)

	want := sideResult{Status: "detected", Side: "R", Message: "韌體判定為 R 側"}
	if code, got, body := inspect(t, handler, "sided", sideHex("SIDE=R")); code != http.StatusOK || got.sideResult != want {
		t.Fatalf("busy: status = %d, body = %s", code, body)
	}
	application.stopAccepting()
	if code, got, body := inspect(t, handler, "sided", sideHex("SIDE=R")); code != http.StatusOK || got.sideResult != want {
		t.Fatalf("stopping: status = %d, body = %s", code, body)
	}
	if !application.isBusy() {
		t.Fatal("inspect changed busy")
	}
}

func TestFlashRejectsSideMismatch(t *testing.T) {
	cases := []struct {
		name     string
		side     string
		firmware string
		message  string
	}{
		{"mismatch", "R", sideHex("SIDE=L"), "韌體內容判定為 L 側，與選擇的 R 側不符"},
		{"unknown", "L", sideHex("nothing"), "韌體內容不符合此專案的側別規則"},
		{"conflict", "L", sideHex("SIDE=L SIDE=R"), "無法判定韌體側別：規則結果互相矛盾"},
		{"invalid", "L", "SIDE=L but not a hex file", "韌體不是有效的 Intel HEX"},
		{"data after end", "R", sideHex("SIDE=R") + sideHex("SIDE=L"), "韌體不是有效的 Intel HEX"},
	}
	for _, c := range cases {
		forbidTempFiles(t)
		calls := 0
		application := sideApp(t, fakeFlashRunner(&calls))

		recorder := httptest.NewRecorder()
		application.handleFlash(recorder, projectFlashRequest(t, "sided", c.side, "fw.hex", c.firmware))
		expectRejectedBeforeFlash(t, c.name, application, recorder, c.message, calls)
	}
}

// forbidTempFiles points the temp directory at a path that does not exist, so
// any attempt to create a temporary firmware file fails with a 500 instead of
// the expected 400. That proves no temporary firmware ever existed, not just
// that none was left behind.
func forbidTempFiles(t *testing.T) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "absent")
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	if f, err := os.CreateTemp("", "probe-*"); err == nil {
		_ = f.Close()
		t.Fatalf("temp directory is still writable: %s", f.Name())
	}
}

func expectRejectedBeforeFlash(t *testing.T, name string, application *app, recorder *httptest.ResponseRecorder, message string, calls int) {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: body %q: %v", name, recorder.Body.String(), err)
	}
	if recorder.Code != http.StatusBadRequest || body["error"] != message {
		t.Errorf("%s: status = %d, error = %q, want 400 %q", name, recorder.Code, body["error"], message)
	}
	if calls != 0 {
		t.Errorf("%s: runner called %d times", name, calls)
	}
	if application.isBusy() {
		t.Errorf("%s: busy left set", name)
	}
}

func TestFlashAndInspectRequireProjectWhenSeveral(t *testing.T) {
	forbidTempFiles(t)
	calls := 0
	application := sideApp(t, fakeFlashRunner(&calls))

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, projectFlashRequest(t, "", "L", "fw.hex", sideHex("SIDE=L")))
	expectRejectedBeforeFlash(t, "flash", application, recorder, "請指定專案", calls)

	code, _, body := inspect(t, application.routes(), "", sideHex("SIDE=L"))
	if code != http.StatusBadRequest || !strings.Contains(body, "請指定專案") {
		t.Fatalf("inspect: status = %d, body = %s", code, body)
	}
	if calls != 0 || application.isBusy() {
		t.Fatalf("inspect: calls = %d, busy = %v", calls, application.isBusy())
	}
}

func TestSingleProjectAppliesRulesWithoutProjectField(t *testing.T) {
	forbidTempFiles(t)
	calls := 0
	application := newApp("nrfutil", fakeFlashRunner(&calls), true, "ready")
	application.setProjects([]project{{id: "only", name: "唯一", side: []sideRule{textRule}}}, nil)

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, projectFlashRequest(t, "", "R", "fw.hex", sideHex("SIDE=L")))
	expectRejectedBeforeFlash(t, "flash", application, recorder, "韌體內容判定為 L 側，與選擇的 R 側不符", calls)

	want := sideResult{Status: "detected", Side: "L", Message: "韌體判定為 L 側"}
	if code, got, body := inspect(t, application.routes(), "", sideHex("SIDE=L")); code != http.StatusOK || got.sideResult != want {
		t.Fatalf("inspect: status = %d, body = %s", code, body)
	}
}

func TestInspectLeavesNoTemporaryFiles(t *testing.T) {
	tempDir := isolateTemp(t)
	handler := sideApp(t, nil).routes()
	for _, firmware := range []string{sideHex("SIDE=L"), "not a hex file"} {
		if code, _, body := inspect(t, handler, "sided", firmware); code != http.StatusOK {
			t.Fatalf("status = %d, body = %s", code, body)
		}
	}
	entries, err := os.ReadDir(tempDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Errorf("temporary file left: %s", entry.Name())
	}
}

func firmwareCapturingRunner(calls *int, firmware *string) commandRunner {
	inner := fakeFlashRunner(calls)
	return func(ctx context.Context, command string, args []string, output io.Writer) error {
		if i := indexOf(args, "--firmware"); i >= 0 && i+1 < len(args) {
			data, err := os.ReadFile(args[i+1])
			if err != nil {
				return errors.New("firmware unreadable")
			}
			*firmware = string(data)
		}
		return inner(ctx, command, args, output)
	}
}

func TestFlashSideMatchSucceeds(t *testing.T) {
	calls := 0
	var programmed string
	application := sideApp(t, firmwareCapturingRunner(&calls, &programmed))
	content := sideHex("..SIDE=R..")

	events := flashOK(t, application, projectFlashRequest(t, "sided", "R", "fw.hex", content))
	if len(events) < 2 || events[0].Message != "有規則 · R 側：準備燒錄 fw.hex" || events[1].Message != "韌體內容判定為 R 側" || events[1].Level != "info" {
		t.Fatalf("events = %+v", events)
	}
	if programmed != content {
		t.Fatalf("programmed firmware = %q, want %q", programmed, content)
	}
	want := map[string][2]int{"plain": {0, 0}, "sided": {0, 1}}
	if got := projectCountsOf(*events[len(events)-1].State); !reflect.DeepEqual(got, want) {
		t.Fatalf("project counts = %v, want %v", got, want)
	}
}

func TestFlashWithoutRulesIgnoresContent(t *testing.T) {
	calls := 0
	var programmed string
	application := sideApp(t, firmwareCapturingRunner(&calls, &programmed))
	content := "SIDE=R, not a hex file"

	events := flashOK(t, application, projectFlashRequest(t, "plain", "L", "fw.hex", content))
	for _, event := range events {
		if strings.Contains(event.Message, "判定") {
			t.Fatalf("unexpected side event: %+v", event)
		}
	}
	if programmed != content {
		t.Fatalf("programmed firmware = %q, want %q", programmed, content)
	}
	want := map[string][2]int{"plain": {1, 0}, "sided": {0, 0}}
	if got := projectCountsOf(*events[len(events)-1].State); !reflect.DeepEqual(got, want) {
		t.Fatalf("project counts = %v, want %v", got, want)
	}
}
