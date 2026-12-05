package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

var readyStatus = toolStatus{
	ready:         true,
	message:       "nrfutil 8.0.0 · nrfutil-device 2.8.0 · SEGGER J-Link V9.24a OK",
	path:          "/opt/nrfutil",
	coreVersion:   "nrfutil 8.0.0",
	deviceVersion: "nrfutil-device 2.8.0",
	jLinkReady:    true,
	jLinkDetail:   "V9.24a",
}

type fakeList struct {
	calls  int
	output string
	err    error
	t      *testing.T

	infoCalls  [][]string
	infoOutput string
	infoErr    error
	infoBlock  bool
}

func (f *fakeList) run(ctx context.Context, _ string, args []string, output io.Writer) error {
	if len(args) > 1 && args[1] == "device-info" {
		f.infoCalls = append(f.infoCalls, args)
		if _, ok := ctx.Deadline(); !ok {
			f.t.Error("device-info ran without a deadline")
		}
		_, _ = io.WriteString(output, f.infoOutput)
		if f.infoBlock {
			<-ctx.Done()
			return errors.New("signal: killed")
		}
		return f.infoErr
	}
	f.calls++
	want := []string{"device", "list", "--traits", "jlink", "--json"}
	if !reflect.DeepEqual(args, want) {
		f.t.Errorf("args = %v, want %v", args, want)
	}
	if _, ok := ctx.Deadline(); !ok {
		f.t.Error("list ran without a deadline")
	}
	_, _ = io.WriteString(output, f.output)
	return f.err
}

func runCheckWith(t *testing.T, status toolStatus, tested string, list *fakeList) (bool, []string) {
	t.Helper()
	return runCheckIn(t, status, tested, list, "")
}

func runCheckIn(t *testing.T, status toolStatus, tested string, list *fakeList, inflightDir string) (bool, []string) {
	t.Helper()
	list.t = t
	var out bytes.Buffer
	ok := runCheck("nrfutil",
		func(string) toolStatus { return status },
		func(string) string { return tested },
		list.run, inflightDir, &out)
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	return ok, lines
}

func assertCheckLines(t *testing.T, lines []string, want []string) {
	t.Helper()
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("output:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	for _, line := range lines[:len(lines)-1] {
		if !strings.HasPrefix(line, "[PASS] ") && !strings.HasPrefix(line, "[FAIL] ") && !strings.HasPrefix(line, "[INFO] ") {
			t.Errorf("line without a level prefix: %q", line)
		}
	}
}

func TestRunCheckAllPass(t *testing.T) {
	list := &fakeList{output: oneJLink}
	ok, lines := runCheckWith(t, readyStatus, "V9.24a", list)
	if !ok {
		t.Fatal("runCheck = false, want true")
	}
	assertCheckLines(t, lines, []string{
		"[PASS] nrfutil：/opt/nrfutil · nrfutil 8.0.0",
		"[PASS] nrfutil device：nrfutil-device 2.8.0",
		"[PASS] J-Link 軟體：V9.24a",
		"[INFO] J-Link 建議版本：V9.24a",
		"[PASS] J-Link：000000000123",
		"[PASS] J-Link 可連線，目標有回應",
		"檢查通過",
	})
	if list.calls != 1 {
		t.Fatalf("list calls = %d, want 1", list.calls)
	}
	want := [][]string{{"device", "device-info", "--serial-number", "000000000123"}}
	if !reflect.DeepEqual(list.infoCalls, want) {
		t.Fatalf("device-info calls = %v, want %v", list.infoCalls, want)
	}
}

func TestRunCheckJLinkConnect(t *testing.T) {
	prev := checkConnectTimeout
	checkConnectTimeout = 50 * time.Millisecond
	t.Cleanup(func() { checkConnectTimeout = prev })
	exit1 := errors.New("exit status 1")
	cases := []struct {
		name   string
		list   fakeList
		wantOK bool
		want   string
	}{
		{"connected", fakeList{infoOutput: "{}\n"}, true, checkConnectOK},
		{"cannot connect", fakeList{infoOutput: "Error: Cannot connect to the probe/programmer\n", infoErr: exit1}, false, checkConnectFailed},
		{"no emulator", fakeList{infoOutput: "Error: No emulator with connection info\n", infoErr: exit1}, false, checkConnectFailed},
		{"serial gone", fakeList{infoOutput: "Error: No devices with requested serial number(s) or trait(s) found\n", infoErr: exit1}, false, checkConnectFailed},
		{"target not identified", fakeList{infoOutput: "Error: Unable to recognize the device: Unknown part number 0x00000000 / Unknown device family (Generic)\n", infoErr: exit1}, false, checkConnectFailed},
		{"timed out", fakeList{infoBlock: true}, false, checkConnectTimedOut},
		{"target unpowered", fakeList{infoOutput: "Error: Failed to configure Coresight (LOW_VOLTAGE)\n", infoErr: exit1}, true, checkConnectNoTarget},
		{"start failure", fakeList{infoErr: errors.New("fork/exec /opt/nrfutil: no such file or directory")}, false, checkConnectError + "fork/exec /opt/nrfutil: no such file or directory"},
		{"unknown message", fakeList{infoOutput: "Error: something new\n  caused by: plugin crashed\n", infoErr: exit1}, false, checkConnectError + "Error: something new caused by: plugin crashed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			list := tc.list
			list.output = oneJLink
			ok, lines := runCheckWith(t, readyStatus, "", &list)
			if ok != tc.wantOK {
				t.Fatalf("runCheck = %v, want %v", ok, tc.wantOK)
			}
			summary := "檢查通過"
			if !tc.wantOK {
				summary = "檢查未通過"
			}
			assertCheckLines(t, lines, []string{
				"[PASS] nrfutil：/opt/nrfutil · nrfutil 8.0.0",
				"[PASS] nrfutil device：nrfutil-device 2.8.0",
				"[PASS] J-Link 軟體：V9.24a",
				"[PASS] J-Link：000000000123",
				tc.want,
				summary,
			})
			if len(list.infoCalls) != 1 {
				t.Fatalf("device-info calls = %d, want 1", len(list.infoCalls))
			}
		})
	}
}

func TestCheckConnectResult(t *testing.T) {
	exit1 := errors.New("exit status 1")
	cases := []struct {
		name     string
		err      error
		timedOut bool
		output   string
		wantOK   bool
		want     string
	}{
		{"success with warning text", nil, false, "Cannot connect to the probe/programmer\n", true, checkConnectOK},
		{"timeout after open failure text", exit1, true, "Cannot connect to the probe/programmer", false, checkConnectTimedOut},
		{"open failure beats target phrase", exit1, false, "Cannot connect to the probe/programmer; coresight", false, checkConnectFailed},
		{"unknown part number", exit1, false, "Error: Unable to recognize the device: Unknown part number 0x00000000 (Generic)", false, checkConnectFailed},
		{"unknown device family", exit1, false, "Error: Unable to recognize the device: Unknown device family (Generic)", false, checkConnectFailed},
		{"debugport read failure", exit1, false, "Error: Failed to read DebugPort register 0x04: Unknown error in the J-Link DLL (error code =-1) (Generic)", false, checkConnectFailed},
		{"unidentified beats target phrase", exit1, false, "Failed to read DebugPort register 0x04; Failed to configure Coresight (LOW_VOLTAGE)", false, checkConnectFailed},
		{"unrelated generic error", exit1, false, "Error: Failed to parse the firmware file (Generic)", false, checkConnectError + "Error: Failed to parse the firmware file (Generic)"},
		{"coresight only", exit1, false, "failed to configure CORESIGHT", true, checkConnectNoTarget},
		{"low voltage only", exit1, false, "status: low_voltage", true, checkConnectNoTarget},
		{"silent failure", exit1, false, "", false, checkConnectError + "exit status 1"},
		{"control characters", exit1, false, "bad\x1b[31m\tline\r\nnext‮", false, checkConnectError + "bad [31m line next"},
		{"long output", exit1, false, strings.Repeat("x", checkConnectDetailMaxRunes+5), false, checkConnectError + strings.Repeat("x", checkConnectDetailMaxRunes) + "…"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, line := checkConnectResult(tc.err, tc.timedOut, []byte(tc.output))
			if ok != tc.wantOK || line != tc.want {
				t.Fatalf("checkConnectResult = (%v, %q), want (%v, %q)", ok, line, tc.wantOK, tc.want)
			}
		})
	}
}

func TestRunCheckOmitsUnknownTestedVersion(t *testing.T) {
	ok, lines := runCheckWith(t, readyStatus, "", &fakeList{output: oneJLink})
	if !ok {
		t.Fatal("runCheck = false, want true")
	}
	for _, line := range lines {
		if strings.Contains(line, "建議版本") {
			t.Fatalf("unexpected tested-version line %q", line)
		}
	}
}

func TestRunCheckNRFUtilMissing(t *testing.T) {
	list := &fakeList{output: oneJLink}
	ok, lines := runCheckWith(t, toolStatus{message: "找不到 nrfutil，請先安裝 Nordic nRF Util 與 device command"}, "V9.24a", list)
	if ok {
		t.Fatal("runCheck = true, want false")
	}
	assertCheckLines(t, lines, []string{
		"[FAIL] nrfutil：找不到 nrfutil，請先安裝 Nordic nRF Util 與 device command",
		"[FAIL] nrfutil device：無法檢查（nrfutil 未就緒）",
		"[FAIL] J-Link 軟體：無法檢查（nrfutil 未就緒）",
		"[FAIL] J-Link：無法檢查（nrfutil 未就緒）",
		"檢查未通過",
	})
	if list.calls != 0 || len(list.infoCalls) != 0 {
		t.Fatalf("list ran %d time(s), device-info %d time(s) although nrfutil is not ready", list.calls, len(list.infoCalls))
	}
}

func TestRunCheckDeviceMissing(t *testing.T) {
	status := toolStatus{
		message:     "缺少 nrfutil device command；請執行 nrfutil install device=" + testedDeviceVersion,
		path:        "/opt/nrfutil",
		coreVersion: "nrfutil 8.0.0",
	}
	list := &fakeList{output: oneJLink}
	ok, lines := runCheckWith(t, status, "V9.24a", list)
	if ok {
		t.Fatal("runCheck = true, want false")
	}
	assertCheckLines(t, lines, []string{
		"[PASS] nrfutil：/opt/nrfutil · nrfutil 8.0.0",
		"[FAIL] nrfutil device：缺少 nrfutil device command；請執行 nrfutil install device=" + testedDeviceVersion,
		"[FAIL] J-Link 軟體：無法檢查（nrfutil 未就緒）",
		"[FAIL] J-Link：無法檢查（nrfutil 未就緒）",
		"檢查未通過",
	})
	if list.calls != 0 || len(list.infoCalls) != 0 {
		t.Fatalf("list ran %d time(s), device-info %d time(s) although the device command is missing", list.calls, len(list.infoCalls))
	}
}

func TestRunCheckJLinkSoftwareMissing(t *testing.T) {
	status := readyStatus
	status.ready = false
	status.jLinkReady = false
	status.jLinkDetail = "找不到 SEGGER J-Link"
	status.message = status.jLinkDetail
	list := &fakeList{output: oneJLink}
	ok, lines := runCheckWith(t, status, "V9.24a", list)
	if ok {
		t.Fatal("runCheck = true, want false")
	}
	assertCheckLines(t, lines, []string{
		"[PASS] nrfutil：/opt/nrfutil · nrfutil 8.0.0",
		"[PASS] nrfutil device：nrfutil-device 2.8.0",
		"[FAIL] J-Link 軟體：找不到 SEGGER J-Link",
		"[INFO] J-Link 建議版本：V9.24a",
		"[PASS] J-Link：000000000123",
		"檢查未通過",
	})
	if len(list.infoCalls) != 0 {
		t.Fatalf("device-info ran %d time(s) although the J-Link software check failed", len(list.infoCalls))
	}
}

func TestRunCheckNamesTheJLinkExecutableWhenTheVersionIsUnreadable(t *testing.T) {
	status := readyStatus
	status.ready = false
	status.jLinkReady = false
	status.jLinkDetail = "偵測到 SEGGER J-Link 但讀不到安裝版本"
	status.jLinkExe = "J-Link 執行檔：/opt/SEGGER/JLink/JLinkExe（來源：安裝目錄）"
	status.message = status.jLinkDetail
	ok, lines := runCheckWith(t, status, "", &fakeList{output: oneJLink})
	if ok {
		t.Fatal("runCheck = true, want false")
	}
	assertCheckLines(t, lines, []string{
		"[PASS] nrfutil：/opt/nrfutil · nrfutil 8.0.0",
		"[PASS] nrfutil device：nrfutil-device 2.8.0",
		"[FAIL] J-Link 軟體：偵測到 SEGGER J-Link 但讀不到安裝版本",
		"[INFO] J-Link 執行檔：/opt/SEGGER/JLink/JLinkExe（來源：安裝目錄）",
		"[PASS] J-Link：000000000123",
		"檢查未通過",
	})
}

func TestRunCheckJLinkEnumeration(t *testing.T) {
	cases := []struct {
		name string
		list fakeList
		want string
	}{
		{"none", fakeList{output: zeroDevices}, "[FAIL] J-Link：找不到 J-Link"},
		{"several", fakeList{output: twoJLinks}, "[FAIL] J-Link：找到多個 J-Link，請只保留一個：AAA, BBB"},
		{"list fails with output", fakeList{output: "Error: probe busy\n  caused by: USB\n", err: errors.New("exit status 1")}, "[FAIL] J-Link：無法列舉 J-Link: Error: probe busy caused by: USB"},
		{"list fails silently", fakeList{err: errors.New("exit status 1")}, "[FAIL] J-Link：無法列舉 J-Link: exit status 1"},
		{"unparsable output", fakeList{output: "not json\n"}, "[FAIL] J-Link：無法列舉 J-Link: nrfutil 未回傳可解析的 JSON Lines"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			list := tc.list
			ok, lines := runCheckWith(t, readyStatus, "", &list)
			if ok {
				t.Fatal("runCheck = true, want false")
			}
			assertCheckLines(t, lines, []string{
				"[PASS] nrfutil：/opt/nrfutil · nrfutil 8.0.0",
				"[PASS] nrfutil device：nrfutil-device 2.8.0",
				"[PASS] J-Link 軟體：V9.24a",
				tc.want,
				"檢查未通過",
			})
			if list.calls != 1 {
				t.Fatalf("list calls = %d, want 1", list.calls)
			}
			if len(list.infoCalls) != 0 {
				t.Fatalf("device-info ran %d time(s) without exactly one J-Link", len(list.infoCalls))
			}
		})
	}
}

func readInflightDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, name := range inflightFiles(t, dir) {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(data)
	}
	return files
}

func TestRunCheckSkipsConnectWhileFlashMayBeRunning(t *testing.T) {
	now := time.Now()
	record := func(started time.Time) inflightRecord {
		r := testInflightRecord()
		r.Started = started
		return r
	}
	abandoned := func(started time.Time) func(t *testing.T, dir string) *inflightMarker {
		return func(t *testing.T, dir string) *inflightMarker {
			marker, err := writeInflightMarker(dir, record(started), 4321)
			if err != nil {
				t.Fatal(err)
			}
			// Closing without removing is what a hard-stopped holder leaves behind.
			if err := marker.file.Close(); err != nil {
				t.Fatal(err)
			}
			return nil
		}
	}
	cases := []struct {
		name       string
		setup      func(t *testing.T, dir string) *inflightMarker
		wantSkip   bool
		wantNotice bool
	}{
		{"held marker", func(t *testing.T, dir string) *inflightMarker {
			marker, err := writeInflightMarker(dir, record(now), 4321)
			if err != nil {
				t.Fatal(err)
			}
			return marker
		}, true, false},
		{"young marker without a holder", abandoned(now.Add(-time.Minute)), true, true},
		{"old marker without a holder", abandoned(now.Add(-inflightActiveAge - time.Minute)), false, true},
		{"done marker", func(t *testing.T, dir string) *inflightMarker {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, inflightName(4321, now)), inflightDoneContent, 0o600); err != nil {
				t.Fatal(err)
			}
			return nil
		}, false, false},
		{"no inflight dir", func(*testing.T, string) *inflightMarker { return nil }, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), inflightDirName)
			marker := tc.setup(t, dir)
			defer marker.release()
			var before map[string]string
			if _, err := os.Stat(dir); err == nil {
				before = readInflightDir(t, dir)
			}

			list := &fakeList{output: oneJLink, infoOutput: "{}\n"}
			ok, lines := runCheckIn(t, readyStatus, "", list, dir)
			if !ok {
				t.Fatalf("runCheck = false, want true; output:\n%s", strings.Join(lines, "\n"))
			}
			connectLine, wantInfo := checkConnectOK, 1
			if tc.wantSkip {
				connectLine, wantInfo = checkConnectSkipped, 0
			}
			assertCheckLines(t, lines, []string{
				"[PASS] nrfutil：/opt/nrfutil · nrfutil 8.0.0",
				"[PASS] nrfutil device：nrfutil-device 2.8.0",
				"[PASS] J-Link 軟體：V9.24a",
				"[PASS] J-Link：000000000123",
				connectLine,
				"檢查通過",
			})
			if len(list.infoCalls) != wantInfo {
				t.Fatalf("device-info calls = %d, want %d", len(list.infoCalls), wantInfo)
			}

			if before == nil {
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("check created the inflight dir: %v", err)
				}
				return
			}
			if after := readInflightDir(t, dir); !reflect.DeepEqual(after, before) {
				t.Fatalf("check changed the inflight dir:\nbefore %q\nafter  %q", before, after)
			}
			if marker != nil {
				marker.release()
				if names := inflightFiles(t, dir); len(names) != 0 {
					t.Fatalf("holder could not remove its marker after the check: %v", names)
				}
				return
			}
			var want []string
			if tc.wantNotice {
				for _, data := range before {
					want = append(want, inflightNotice([]byte(data)))
				}
			}
			if notices := scanUntilEmpty(t, dir); !reflect.DeepEqual(notices, want) {
				t.Fatalf("scan after the check = %q, want %q", notices, want)
			}
		})
	}
}

func TestPreflightFillsCheckFields(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake nrfutil is a /bin/sh script, which Windows cannot execute")
	}
	pathDir := t.TempDir()
	installRoot := t.TempDir()
	t.Setenv("PATH", pathDir)
	prev := jLinkSearchGlobs
	jLinkSearchGlobs = []string{filepath.Join(installRoot, "JLink*", "JLinkExe")}
	t.Cleanup(func() { jLinkSearchGlobs = prev })

	nrfutil := filepath.Join(pathDir, "nrfutil")
	body := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "nrfutil 8.0.0"; exit 0; fi
if [ "$1" = "device" ] && [ "$2" = "--version" ] && [ -z "$3" ]; then echo "nrfutil-device 2.8.0"; exit 0; fi
exit 1
`
	if err := os.WriteFile(nrfutil, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}

	env := passthroughNRFUtilEnv()
	status := preflight(env, "nrfutil")
	if status.ready || status.deviceVersion == "" || status.jLinkReady {
		t.Fatalf("without J-Link: %+v", status)
	}
	if status.path != nrfutil || status.coreVersion != "nrfutil 8.0.0" || status.deviceVersion != "nrfutil-device 2.8.0" {
		t.Fatalf("nrfutil fields: %+v", status)
	}
	if status.message != status.jLinkDetail || !strings.Contains(status.message, "找不到") {
		t.Fatalf("J-Link missing message = %q, detail = %q", status.message, status.jLinkDetail)
	}

	instDir := filepath.Join(installRoot, "JLink_V794")
	if err := os.MkdirAll(instDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(instDir, "JLinkExe"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	status = preflight(env, "nrfutil")
	if !status.ready || status.deviceVersion == "" || !status.jLinkReady || status.jLinkDetail != "V7.94" {
		t.Fatalf("with J-Link: %+v", status)
	}
	if want := "nrfutil 8.0.0 · nrfutil-device 2.8.0 · SEGGER J-Link V7.94 OK"; status.message != want {
		t.Fatalf("message = %q, want %q", status.message, want)
	}

	var out bytes.Buffer
	list := &fakeList{output: oneJLink, t: t}
	if !runCheck("nrfutil", preflightWith(env), suggestedJLinkVersionWith(env), list.run, "", &out) {
		t.Fatalf("runCheck with real preflight failed:\n%s", out.String())
	}
	want := "[PASS] nrfutil：" + nrfutil + " · nrfutil 8.0.0\n" +
		"[PASS] nrfutil device：nrfutil-device 2.8.0\n" +
		"[PASS] J-Link 軟體：V7.94\n" +
		"[PASS] J-Link：000000000123\n" +
		"[PASS] J-Link 可連線，目標有回應\n" +
		"檢查通過\n"
	if out.String() != want {
		t.Fatalf("output:\n%s\nwant:\n%s", out.String(), want)
	}

	if err := os.Remove(nrfutil); err != nil {
		t.Fatal(err)
	}
	status = preflight(env, "nrfutil")
	if status.path != "" || status.coreVersion != "" || status.ready || status.deviceVersion != "" {
		t.Fatalf("missing nrfutil: %+v", status)
	}
}
