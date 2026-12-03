package main

import (
	"bufio"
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
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const oneJLink = `{"type":"info","data":{"devices":[{"serialNumber":"000000000123","traits":{"jlink":true}}]}}` + "\n"
const zeroDevices = `{"type":"info","data":{"devices":[]}}` + "\n"
const twoJLinks = `{"type":"info","data":{"devices":[{"serialNumber":"AAA","traits":{"jlink":true}},{"serialNumber":"BBB","traits":{"jlink":true}}]}}` + "\n"

func TestParseJLinkSerials(t *testing.T) {
	input := strings.Join([]string{
		`{"type":"task_begin","data":{}}`,
		`{"type":"info","data":{"devices":[{"serialNumber":"UART","traits":{"jlink":false}},{"serialNumber":"0002","traits":{"jlink":true}},{"serialNumber":"0001","traits":{"jlink":true}}]}}`,
		`{"type":"task_end","data":{"data":{"devices":[{"serialNumber":"0002","traits":{"jlink":true}}]}}}`,
	}, "\n")

	serials, err := parseJLinkSerials([]byte(input))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"0001", "0002"}
	if !reflect.DeepEqual(serials, want) {
		t.Fatalf("serials = %v, want %v", serials, want)
	}
}

func TestFlashEndpointSuccess(t *testing.T) {
	var programArgs []string
	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		switch args[1] {
		case "list":
			_, _ = io.WriteString(output, oneJLink)
			return nil
		case "program":
			programArgs = append([]string(nil), args...)
			_, _ = io.WriteString(output, "Erasing ranges\r\nProgramming\nVerified\n")
			return nil
		default:
			return errors.New("unexpected command")
		}
	}
	application := newApp("nrfutil", runner, true, "ready")

	request := flashRequest(t, "R", "release build.hex", ":00000001FF\n")
	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if !last.Done || !last.Success || last.Level != "success" {
		t.Fatalf("last event = %+v", last)
	}
	if last.State == nil || last.State.RightCount != 1 || last.State.LeftCount != 0 {
		t.Fatalf("state = %+v", last.State)
	}

	wantOptions := "chip_erase_mode=ERASE_RANGES_TOUCHED_BY_FIRMWARE,verify=VERIFY_READ,reset=RESET_SYSTEM"
	if !containsPair(programArgs, "--serial-number", "000000000123") {
		t.Fatalf("missing serial number in %v", programArgs)
	}
	if !containsPair(programArgs, "--options", wantOptions) {
		t.Fatalf("missing safe program options in %v", programArgs)
	}
	firmwareIndex := indexOf(programArgs, "--firmware")
	if firmwareIndex < 0 || firmwareIndex+1 >= len(programArgs) || !strings.HasSuffix(programArgs[firmwareIndex+1], ".hex") {
		t.Fatalf("missing temporary hex path in %v", programArgs)
	}
}

func TestFlashProgrammingContinuesAfterRequestCancellation(t *testing.T) {
	programStarted := make(chan struct{})
	inspectContext := make(chan struct{})
	waitingForRelease := make(chan struct{})
	releaseProgram := make(chan struct{})
	programResult := make(chan string, 1)
	released := false
	defer func() {
		if !released {
			close(releaseProgram)
		}
	}()

	runner := func(ctx context.Context, _ string, args []string, output io.Writer) error {
		switch args[1] {
		case "list":
			_, _ = io.WriteString(output, oneJLink)
			return nil
		case "program":
			close(programStarted)
			<-inspectContext
			select {
			case <-ctx.Done():
				programResult <- "context canceled"
				return ctx.Err()
			default:
			}
			close(waitingForRelease)
			select {
			case <-ctx.Done():
				programResult <- "context canceled"
				return ctx.Err()
			case <-releaseProgram:
				programResult <- "released"
				return nil
			}
		default:
			return errors.New("unexpected command")
		}
	}
	application := newApp("nrfutil", runner, true, "ready")

	requestContext, cancelRequest := context.WithCancel(context.Background())
	request := flashRequest(t, "L", "app.hex", ":00000001FF\n").WithContext(requestContext)
	recorder := httptest.NewRecorder()
	handlerDone := make(chan struct{})
	go func() {
		application.handleFlash(recorder, request)
		close(handlerDone)
	}()

	select {
	case <-programStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("program stage did not start")
	}

	cancelRequest()
	close(inspectContext)
	select {
	case result := <-programResult:
		t.Fatalf("program stopped before release: %s", result)
	case <-waitingForRelease:
	case <-time.After(2 * time.Second):
		t.Fatal("program did not inspect its context")
	}

	close(releaseProgram)
	released = true
	select {
	case result := <-programResult:
		if result != "released" {
			t.Fatalf("program result = %q, want released", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("program did not finish after release")
	}
	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("flash handler did not return")
	}

	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if !last.Done || !last.Success || last.State == nil || last.State.LeftCount != 1 {
		t.Fatalf("last event = %+v", last)
	}
}

func TestFlashFailureDoesNotIncrement(t *testing.T) {
	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		if args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		_, _ = io.WriteString(output, "LOW_VOLTAGE\n")
		return errors.New("exit status 1")
	}
	application := newApp("nrfutil", runner, true, "ready")

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, flashRequest(t, "L", "app.hex", ":00000001FF\n"))

	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if !last.Done || last.Success || last.Level != "error" {
		t.Fatalf("last event = %+v", last)
	}
	if last.State == nil || last.State.LeftCount != 0 || last.State.Busy {
		t.Fatalf("state = %+v", last.State)
	}
}

func TestFlashRejectsNonHex(t *testing.T) {
	called := false
	application := newApp("nrfutil", func(context.Context, string, []string, io.Writer) error {
		called = true
		return nil
	}, true, "ready")

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, flashRequest(t, "L", "firmware.zip", "data"))

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if called {
		t.Fatal("nrfutil runner was called for invalid firmware")
	}
}

func TestResetCounts(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	gen, ok := application.beginFlash()
	if !ok {
		t.Fatal("could not start flash")
	}
	application.finishProjectFlash(gen, "", "L", true)

	request := httptest.NewRequest(http.MethodPost, "/api/reset", nil)
	recorder := httptest.NewRecorder()
	application.handleReset(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}

	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.LeftCount != 0 || state.RightCount != 0 {
		t.Fatalf("state = %+v", state)
	}
}

func TestNormalizeJLinkVersion(t *testing.T) {
	cases := map[string]string{
		"":             "",
		"JLink_V9.60":  "V9.60",
		"JLink_V9.24a": "V9.24a",
		"V9.60":        "V9.60",
		"9.60":         "V9.60",
		// Compact pack ids (same digits as folder names) must expand, not stay "V960".
		"JLink_V960":  "V9.60",
		"JLink_V924a": "V9.24a",
		"V960":        "V9.60",
		"V924a":       "V9.24a",
		"960":         "V9.60",
	}
	for in, want := range cases {
		if got := normalizeJLinkVersion(in); got != want {
			t.Fatalf("normalizeJLinkVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVersionFromJLinkDir(t *testing.T) {
	// Paths need not exist: we only parse the parent directory name (EvalSymlinks
	// is a no-op when the path is missing).
	root := string(filepath.Separator)
	cases := []struct {
		path string
		want string
	}{
		{filepath.Join(root, "Applications", "SEGGER", "JLink_V960", "JLinkExe"), "V9.60"},
		{filepath.Join(root, "opt", "SEGGER", "JLink_V924a", "JLink.exe"), "V9.24a"},
		{filepath.Join(root, "opt", "SEGGER", "JLink_V948", "JLinkExe"), "V9.48"},
		{filepath.Join(root, "opt", "SEGGER", "JLink_V794e", "JLinkExe"), "V7.94e"},
		{filepath.Join(root, "opt", "SEGGER", "JLink_V794", "JLinkExe"), "V7.94"},
		// Plain "JLink" pointer that does not resolve via symlink → no version in the name.
		// (A real /Applications/SEGGER/JLink symlink is followed by EvalSymlinks.)
		{filepath.Join(t.TempDir(), "SEGGER", "JLink", "JLinkExe"), ""},
		{filepath.Join(t.TempDir(), "bin", "JLinkExe"), ""},
	}
	for _, tc := range cases {
		if got := versionFromJLinkDir(tc.path); got != tc.want {
			t.Fatalf("versionFromJLinkDir(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestJLinkVersionGreater(t *testing.T) {
	// V960 must rank above V924a (not string / path order).
	if !jLinkVersionGreater("V9.60", "V9.24a") {
		t.Fatal("expected V9.60 > V9.24a")
	}
	if jLinkVersionGreater("V9.24a", "V9.60") {
		t.Fatal("expected V9.24a < V9.60")
	}
	if !jLinkVersionGreater("V9.24a", "V9.24") {
		t.Fatal("expected hotfix letter V9.24a > V9.24")
	}
	if !jLinkVersionGreater("V9.48", "V9.24a") {
		t.Fatal("expected V9.48 > V9.24a")
	}
	if !jLinkVersionGreater("V9.60", "") {
		t.Fatal("expected any version > empty")
	}
}

func TestFindJLinkInstallPicksNewest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses unix executable names")
	}
	root := t.TempDir()
	// Create older and newer packs; filesystem order must not win.
	for _, ver := range []string{"JLink_V960", "JLink_V924a", "JLink_V948"} {
		dir := filepath.Join(root, ver)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "JLinkExe"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	prev := jLinkSearchGlobs
	jLinkSearchGlobs = []string{filepath.Join(root, "JLink_*", "JLinkExe")}
	t.Cleanup(func() { jLinkSearchGlobs = prev })

	got, ok := findJLinkInstall()
	if !ok {
		t.Fatal("expected an install")
	}
	if versionFromJLinkDir(got) != "V9.60" {
		t.Fatalf("picked %q (version %q), want newest JLink_V960", got, versionFromJLinkDir(got))
	}
}

func TestJLinkStatusLabel(t *testing.T) {
	if got := jLinkStatusLabel("V9.60"); got != "SEGGER J-Link V9.60 OK" {
		t.Fatalf("version label = %q", got)
	}
}

func TestJLinkInstallHintUsesTestedVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake nrfutil is a /bin/sh script, which Windows cannot execute")
	}
	dir := t.TempDir()
	// Fake nrfutil that only implements `device --version --json` for testedJLinkVersion.
	script := filepath.Join(dir, "nrfutil")
	body := `#!/bin/sh
if [ "$1" = "device" ] && [ "$2" = "--version" ] && [ "$3" = "--json" ]; then
  printf '%s\n' '{"dependencies":[{"expectedVersion":{"version":"JLink_V9.24a"},"name":"JlinkARM","version":"JLink_V9.24a"}]}'
  exit 0
fi
exit 1
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	hint := jLinkInstallHint(script)
	if !strings.Contains(hint, "V9.24a") {
		t.Fatalf("hint %q should include suggested V9.24a", hint)
	}
	msg := jLinkMissingMessage(script)
	if !strings.Contains(msg, "找不到") || !strings.Contains(msg, "V9.24a") {
		t.Fatalf("missing message should name suggested version: %q", msg)
	}
}

func TestProbeJLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("J-Link probe fixture is unix-only")
	}
	pathDir := t.TempDir()
	installRoot := t.TempDir()
	t.Setenv("PATH", pathDir)
	prev := jLinkSearchGlobs
	jLinkSearchGlobs = []string{filepath.Join(installRoot, "JLink*", "JLinkExe")}
	t.Cleanup(func() { jLinkSearchGlobs = prev })

	// nothing on PATH and nothing installed
	ok, msg, found := probeJLink("nonexistent-nrfutil")
	if ok || msg == "" {
		t.Fatalf("expected J-Link missing, got ok=%v msg=%q", ok, msg)
	}
	if !strings.Contains(msg, "找不到") {
		t.Fatalf("missing message = %q", msg)
	}
	if found != "" {
		t.Errorf("found with nothing installed = %q, want empty", found)
	}

	// Binary on PATH but no version readable → fail and ask to reinstall.
	pathFake := filepath.Join(pathDir, "JLinkExe")
	if err := os.WriteFile(pathFake, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ok, msg, found = probeJLink("nonexistent-nrfutil")
	if ok {
		t.Fatal("expected failure when version cannot be read")
	}
	if !strings.Contains(msg, "重新安裝") {
		t.Fatalf("unknown-version message = %q", msg)
	}
	if want := "J-Link 執行檔：" + pathFake + "（來源：PATH）"; found != want {
		t.Errorf("found = %q, want %q", found, want)
	}
	if err := os.Remove(pathFake); err != nil {
		t.Fatal(err)
	}

	// Standard install dir with versioned folder name → OK with that version.
	instDir := filepath.Join(installRoot, "JLink_V794")
	if err := os.MkdirAll(instDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(instDir, "JLinkExe")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ok, ver, found := probeJLink("nonexistent-nrfutil")
	if !ok {
		t.Fatalf("expected J-Link OK via versioned install dir, got %q", ver)
	}
	if ver != "V7.94" {
		t.Fatalf("version from install dir = %q, want V7.94", ver)
	}
	if found != "" {
		t.Errorf("found with a readable version = %q, want empty", found)
	}
}

func TestFindBundledNRFUtil(t *testing.T) {
	root := t.TempDir()
	thirdDir := filepath.Join(root, "3rd")
	if err := os.MkdirAll(thirdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := findBundledNRFUtil([]string{thirdDir}); ok {
		t.Fatal("expected no bundled nrfutil before it exists")
	}
	bin := filepath.Join(thirdDir, nrfutilBinaryName())
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok := findBundledNRFUtil([]string{thirdDir})
	if !ok || got != bin {
		t.Fatalf("findBundledNRFUtil = %q, %v; want %q, true", got, ok, bin)
	}
}

func TestDetectDevice(t *testing.T) {
	cases := []struct {
		name          string
		listOutput    string
		listErr       error
		infoErr       error
		jlinkFound    bool
		mcuFound      bool
		jlinkContains string
	}{
		{"one+mcu", oneJLink, nil, nil, true, true, "000000000123"},
		{"one-no-mcu", oneJLink, nil, errors.New("no core"), true, false, "000000000123"},
		{"none", zeroDevices, nil, nil, false, false, "未偵測到"},
		{"multiple", twoJLinks, nil, nil, false, false, "多個"},
		{"error", "", errors.New("boom"), nil, false, false, "無法列舉"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
				if len(args) < 2 || args[0] != "device" {
					t.Fatalf("unexpected args %v", args)
				}
				switch args[1] {
				case "list":
					_, _ = io.WriteString(output, tc.listOutput)
					return tc.listErr
				case "device-info":
					return tc.infoErr
				default:
					t.Fatalf("unexpected device subcommand %v", args)
					return nil
				}
			}
			application := newApp("nrfutil", runner, true, "ready")

			recorder := httptest.NewRecorder()
			application.handleDetect(recorder, httptest.NewRequest(http.MethodPost, "/api/detect", nil))

			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			var result detectResult
			if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.JLink.Found != tc.jlinkFound {
				t.Fatalf("jlink.found = %v, want %v (message %q)", result.JLink.Found, tc.jlinkFound, result.JLink.Message)
			}
			if result.MCU.Found != tc.mcuFound {
				t.Fatalf("mcu.found = %v, want %v (message %q)", result.MCU.Found, tc.mcuFound, result.MCU.Message)
			}
			if !strings.Contains(result.JLink.Message, tc.jlinkContains) {
				t.Fatalf("jlink message %q does not contain %q", result.JLink.Message, tc.jlinkContains)
			}
		})
	}
}

func TestDetectRejectedWhileBusy(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	if _, ok := application.beginFlash(); !ok {
		t.Fatal("could not start flash")
	}

	recorder := httptest.NewRecorder()
	application.handleDetect(recorder, httptest.NewRequest(http.MethodPost, "/api/detect", nil))

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusConflict)
	}
}

func flashRequest(t *testing.T, side, filename, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("side", side); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("firmware", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/flash", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

func decodeEvents(t *testing.T, output []byte) []apiEvent {
	t.Helper()
	var events []apiEvent
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		var event apiEvent
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			t.Fatalf("decode event %q: %v", scanner.Text(), err)
		}
		events = append(events, event)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatal("no events returned")
	}
	return events
}

func containsPair(values []string, key, value string) bool {
	index := indexOf(values, key)
	return index >= 0 && index+1 < len(values) && values[index+1] == value
}

func indexOf(values []string, target string) int {
	for index, value := range values {
		if value == target {
			return index
		}
	}
	return -1
}

func TestInstallDeviceStreamsAndRefreshes(t *testing.T) {
	var gotArgs []string
	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		gotArgs = append([]string(nil), args...)
		_, _ = io.WriteString(output, "Installing device\nDone\n")
		return nil
	}
	application := newApp("nrfutil", runner, false, "缺 device command")
	application.probe = func(string) toolStatus {
		return toolStatus{ready: true, deviceReady: true, message: "nrfutil ok · device ok", coreVersion: "nrfutil 8.0.0", deviceVersion: "nrfutil-device 2.8.0", path: "nrfutil", jLinkReady: true, jLinkDetail: "V9.24a"}
	}
	var runLog bytes.Buffer
	application.runLog = &runLog

	recorder := httptest.NewRecorder()
	application.handleInstallDevice(recorder, httptest.NewRequest(http.MethodPost, "/api/install-device", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if want := "安裝 device 命令開始：nrfutil-device 2.19.4\n" +
		"工具檢查（更新）：nrfutil：nrfutil · nrfutil 8.0.0；nrfutil device：nrfutil-device 2.8.0；J-Link 軟體：V9.24a；狀態：nrfutil ok · device ok\n" +
		"安裝 device 命令結果：device 命令安裝完成\n"; runLog.String() != want {
		t.Errorf("run log = %q, want %q", runLog.String(), want)
	}
	if !reflect.DeepEqual(gotArgs, []string{"install", "device=2.19.4"}) {
		t.Fatalf("args = %v", gotArgs)
	}
	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if !last.Done || !last.Success || last.Level != "success" {
		t.Fatalf("last event = %+v", last)
	}
	if last.State == nil || !last.State.ToolReady || !last.State.DeviceReady || last.State.Busy {
		t.Fatalf("state = %+v", last.State)
	}
}

func TestInstallDeviceFailureReportsError(t *testing.T) {
	runner := func(_ context.Context, _ string, _ []string, output io.Writer) error {
		_, _ = io.WriteString(output, "network error\n")
		return errors.New("exit status 1")
	}
	application := newApp("nrfutil", runner, false, "缺 device command")
	application.probe = func(string) toolStatus { return toolStatus{message: "仍缺 device command"} }
	var runLog bytes.Buffer
	application.runLog = &runLog

	recorder := httptest.NewRecorder()
	application.handleInstallDevice(recorder, httptest.NewRequest(http.MethodPost, "/api/install-device", nil))

	events := decodeEvents(t, recorder.Body.Bytes())
	last := events[len(events)-1]
	if !last.Done || last.Success || last.Level != "error" {
		t.Fatalf("last event = %+v", last)
	}
	assertInstallLogged(t, runLog.String(), "安裝失敗：exit status 1")
	if last.State == nil || last.State.ToolReady || last.State.DeviceReady || last.State.Busy {
		t.Fatalf("state = %+v", last.State)
	}
}

func assertInstallLogged(t *testing.T, runLog, result string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(runLog, "\n"), "\n")
	if lines[0] != "安裝 device 命令開始：nrfutil-device "+testedDeviceVersion {
		t.Errorf("first run log line = %q", lines[0])
	}
	if want := "安裝 device 命令結果：" + result; lines[len(lines)-1] != want {
		t.Errorf("last run log line = %q, want %q", lines[len(lines)-1], want)
	}
	for _, prefix := range []string{"安裝 device 命令開始：", "安裝 device 命令結果："} {
		count := 0
		for _, line := range lines {
			if strings.HasPrefix(line, prefix) {
				count++
			}
		}
		if count != 1 {
			t.Errorf("run log has %d line(s) starting with %q, want 1:\n%s", count, prefix, runLog)
		}
	}
}

func TestToolUploadSetsCommand(t *testing.T) {
	tempDir := isolateTemp(t)
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	var probed string
	application.probe = func(path string) toolStatus {
		probed = path
		return toolStatus{ready: true, deviceReady: true, message: "工具就緒", path: path, coreVersion: "nrfutil 8.0.0", deviceVersion: "nrfutil-device 2.8.0", jLinkReady: true, jLinkDetail: "V9.24a"}
	}
	var runLog bytes.Buffer
	application.runLog = &runLog

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("tool", "nrfutil.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, fakeToolBinary()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/tool", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	application.handleTool(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.ToolReady {
		t.Fatalf("state = %+v", state)
	}
	assertStoredToolPath(t, tempDir, state.Command)
	if probed != state.Command {
		t.Fatalf("probed %q != command %q", probed, state.Command)
	}
	stored, err := os.ReadFile(state.Command)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, []byte(fakeToolBinary())) {
		t.Errorf("stored tool = %q, want %q", stored, fakeToolBinary())
	}
	if want := "工具檢查（更新）：nrfutil 來源：上傳；nrfutil：" + state.Command + " · nrfutil 8.0.0；nrfutil device：nrfutil-device 2.8.0；J-Link 軟體：V9.24a；狀態：工具就緒\n"; runLog.String() != want {
		t.Errorf("run log = %q, want %q", runLog.String(), want)
	}
}

const unreadableJLinkExe = "J-Link 執行檔：/opt/SEGGER/JLink/JLinkExe（來源：安裝目錄）"

func unreadableJLinkStatus(path string) toolStatus {
	detail := "偵測到 SEGGER J-Link 但讀不到安裝版本"
	return toolStatus{deviceReady: true, message: detail, path: path, coreVersion: "nrfutil 8.0.0", deviceVersion: "nrfutil-device 2.8.0", jLinkDetail: detail, jLinkExe: unreadableJLinkExe}
}

func assertJLinkExeFollowsToolCheck(t *testing.T, runLog string) {
	t.Helper()
	lines := strings.Split(runLog, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "工具檢查（更新）：") {
			if i+1 >= len(lines) || lines[i+1] != unreadableJLinkExe {
				t.Fatalf("run log = %q, want %q right after the tool check line", runLog, unreadableJLinkExe)
			}
			return
		}
	}
	t.Fatalf("run log = %q, want a 工具檢查（更新）： line", runLog)
}

func TestInstallDeviceLogsTheJLinkExecutable(t *testing.T) {
	application := newApp("nrfutil", func(context.Context, string, []string, io.Writer) error { return nil }, false, "缺 device command")
	application.probe = func(string) toolStatus { return unreadableJLinkStatus("nrfutil") }
	var runLog bytes.Buffer
	application.runLog = &runLog

	application.handleInstallDevice(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/install-device", nil))

	assertJLinkExeFollowsToolCheck(t, runLog.String())
}

func TestToolUploadLogsTheJLinkExecutable(t *testing.T) {
	isolateTemp(t)
	application := newApp("nrfutil", nil, false, "找不到 nrfutil")
	application.devMode = true
	application.probe = unreadableJLinkStatus
	var runLog bytes.Buffer
	application.runLog = &runLog

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("tool", "nrfutil.exe")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, fakeToolBinary()); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/tool", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()
	application.handleTool(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	assertJLinkExeFollowsToolCheck(t, runLog.String())
}

// isolateTemp points os.TempDir at a per-test directory so temp-file leaks are
// attributable to the test that made them. TMPDIR covers Unix, TMP Windows.
func isolateTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("TMP", dir)
	return dir
}

func toolRequest(t *testing.T, filename, content string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("tool", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(part, content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/tool", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	return request
}

// While a flash is in its program stage every other mutating endpoint must be
// turned away with 409, without running nrfutil, without touching the counters
// and without releasing the running flash's busy lock.
func TestRunningFlashRejectsEveryOtherRequest(t *testing.T) {
	tempDir := isolateTemp(t)
	programStarted := make(chan struct{})
	releaseProgram := make(chan struct{})
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(releaseProgram) }) })

	var runnerCalls, probeCalls atomic.Int32
	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		runnerCalls.Add(1)
		switch args[1] {
		case "list":
			_, _ = io.WriteString(output, oneJLink)
			return nil
		case "program":
			close(programStarted)
			<-releaseProgram
			return nil
		default:
			return errors.New("unexpected command")
		}
	}
	application := newApp("nrfutil", runner, true, "ready")
	application.devMode = true
	application.probe = func(string) toolStatus {
		probeCalls.Add(1)
		return toolStatus{ready: true, deviceReady: true, message: "probed"}
	}

	flashRecorder := httptest.NewRecorder()
	handlerDone := make(chan struct{})
	go func() {
		application.handleFlash(flashRecorder, flashRequest(t, "R", "app.hex", ":00000001FF\n"))
		close(handlerDone)
	}()
	select {
	case <-programStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("program stage did not start")
	}
	callsWhileRunning := runnerCalls.Load()

	rejected := []struct {
		name    string
		handler http.HandlerFunc
		request *http.Request
	}{
		{"second flash", application.handleFlash, flashRequest(t, "L", "other.hex", ":00000001FF\n")},
		{"reset", application.handleReset, httptest.NewRequest(http.MethodPost, "/api/reset", nil)},
		{"detect", application.handleDetect, httptest.NewRequest(http.MethodPost, "/api/detect", nil)},
		{"install-device", application.handleInstallDevice, httptest.NewRequest(http.MethodPost, "/api/install-device", nil)},
		{"tool", application.handleTool, toolRequest(t, "nrfutil", "fake-binary")},
	}
	for _, tc := range rejected {
		recorder := httptest.NewRecorder()
		tc.handler(recorder, tc.request)
		if recorder.Code != http.StatusConflict {
			t.Errorf("%s: status = %d, want %d, body = %s", tc.name, recorder.Code, http.StatusConflict, recorder.Body.String())
		}
		if !application.isBusy() {
			t.Fatalf("%s: rejected request released the running flash's busy lock", tc.name)
		}
		if got := runnerCalls.Load(); got != callsWhileRunning {
			t.Errorf("%s: nrfutil ran %d extra time(s) while a flash was in progress", tc.name, got-callsWhileRunning)
		}
	}
	if got := probeCalls.Load(); got != 0 {
		t.Errorf("preflight probe ran %d time(s) while a flash was in progress", got)
	}
	if command := application.currentCommand(); command != "nrfutil" {
		t.Errorf("command changed to %q while a flash was in progress", command)
	}
	saved, err := filepath.Glob(filepath.Join(tempDir, "nrf-factory-tool-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 0 {
		t.Errorf("rejected tool upload was still written to disk: %v", saved)
	}

	stateRecorder := httptest.NewRecorder()
	application.handleState(stateRecorder, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	var during snapshot
	if err := json.Unmarshal(stateRecorder.Body.Bytes(), &during); err != nil {
		t.Fatal(err)
	}
	if !during.Busy || during.LeftCount != 0 || during.RightCount != 0 {
		t.Errorf("state during flash = %+v, want busy with both counts 0", during)
	}

	release.Do(func() { close(releaseProgram) })
	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("flash handler did not return")
	}

	events := decodeEvents(t, flashRecorder.Body.Bytes())
	last := events[len(events)-1]
	if !last.Done || !last.Success || last.State == nil ||
		last.State.RightCount != 1 || last.State.LeftCount != 0 || last.State.Busy {
		t.Fatalf("last event = %+v, state = %+v", last, last.State)
	}
	if application.isBusy() {
		t.Fatal("still busy after the flash finished")
	}

	resetRecorder := httptest.NewRecorder()
	application.handleReset(resetRecorder, httptest.NewRequest(http.MethodPost, "/api/reset", nil))
	if resetRecorder.Code != http.StatusOK {
		t.Fatalf("reset after flash: status = %d, body = %s", resetRecorder.Code, resetRecorder.Body.String())
	}
}

// The uploaded firmware is only allowed to exist on disk for the duration of
// the nrfutil call; every exit path of handleFlash must remove it.
func TestFlashRemovesTemporaryFirmware(t *testing.T) {
	const content = ":00000001FF\n"
	cases := []struct {
		name       string
		body       string
		programErr error
		wantStatus int
		wantRun    bool
	}{
		{name: "success", body: content, wantStatus: http.StatusOK, wantRun: true},
		{name: "program failure", body: content, programErr: errors.New("exit status 1"), wantStatus: http.StatusOK, wantRun: true},
		{name: "empty upload", body: "", wantStatus: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tempDir := isolateTemp(t)
			var firmwarePath string
			runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
				if args[1] == "list" {
					_, _ = io.WriteString(output, oneJLink)
					return nil
				}
				firmwarePath = args[indexOf(args, "--firmware")+1]
				onDisk, err := os.ReadFile(firmwarePath)
				if err != nil {
					t.Errorf("temporary firmware unreadable during program: %v", err)
				} else if string(onDisk) != tc.body {
					t.Errorf("temporary firmware = %q, want %q", onDisk, tc.body)
				}
				return tc.programErr
			}
			application := newApp("nrfutil", runner, true, "ready")

			recorder := httptest.NewRecorder()
			application.handleFlash(recorder, flashRequest(t, "L", "app.hex", tc.body))

			if recorder.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d, body = %s", recorder.Code, tc.wantStatus, recorder.Body.String())
			}
			if (firmwarePath != "") != tc.wantRun {
				t.Fatalf("program ran = %v, want %v", firmwarePath != "", tc.wantRun)
			}
			if tc.wantRun && filepath.Dir(firmwarePath) != tempDir && runtime.GOOS != "windows" {
				t.Fatalf("temporary firmware %q is outside the isolated temp dir %q", firmwarePath, tempDir)
			}
			leftovers, err := filepath.Glob(filepath.Join(tempDir, "nrf-factory-*.hex"))
			if err != nil {
				t.Fatal(err)
			}
			if len(leftovers) != 0 {
				t.Fatalf("temporary firmware left behind: %v", leftovers)
			}
			if application.isBusy() {
				t.Fatal("still busy after the handler returned")
			}
		})
	}
}
