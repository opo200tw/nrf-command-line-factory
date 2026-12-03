package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("invalid handle") }

func TestTeeWriterKeepsWritingAfterAFailure(t *testing.T) {
	var a, b bytes.Buffer
	tee := teeWriter{failingWriter{}, &a, failingWriter{}, &b}
	for _, line := range []string{"first line\n", "second line\n"} {
		n, err := io.WriteString(tee, line)
		if n != len(line) || err != nil {
			t.Fatalf("Write(%q) = %d, %v; want %d, nil", line, n, err, len(line))
		}
	}
	want := "first line\nsecond line\n"
	if a.String() != want || b.String() != want {
		t.Errorf("writers got %q and %q, want %q each", a.String(), b.String(), want)
	}
}

func TestStampWriterPrefixesEveryLine(t *testing.T) {
	var buf bytes.Buffer
	at := time.Date(2026, 12, 2, 9, 5, 7, 123_000_000, time.Local)
	w := &stampWriter{w: &buf, now: func() time.Time { return at }}
	for _, chunk := range []string{"one\ntwo\n", "par", "tial\n", "\n"} {
		if n, err := io.WriteString(w, chunk); n != len(chunk) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", chunk, n, err)
		}
	}
	const stamp = "2026-12-02 09:05:07.123 "
	want := stamp + "one\n" + stamp + "two\n" + stamp + "partial\n" + stamp + "\n"
	if buf.String() != want {
		t.Errorf("got:\n%q\nwant:\n%q", buf.String(), want)
	}
}

func writeRunLogs(t *testing.T, dir string, now time.Time, ages []time.Duration) []string {
	t.Helper()
	var names []string
	for i, age := range ages {
		name := runLogName(now.Add(-age), 1000+i)
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	return names
}

func remaining(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func TestPruneLogsCapsTheCountFromTheOldest(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	var ages []time.Duration
	for i := 0; i < 8; i++ {
		ages = append(ages, time.Duration(i)*time.Hour)
	}
	names := writeRunLogs(t, dir, now, ages)

	const keep = 5
	pruneLogs(dir, now, keep, maxRunLogAge)

	want := append([]string(nil), names[:keep]...)
	sort.Strings(want)
	if got := remaining(t, dir); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("kept:\n%v\nwant the %d newest:\n%v", got, keep, want)
	}
}

func TestPruneLogsRemovesOldLogs(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	names := writeRunLogs(t, dir, now, []time.Duration{
		time.Hour,
		29 * 24 * time.Hour,
		31 * 24 * time.Hour,
		90 * 24 * time.Hour,
	})

	pruneLogs(dir, now, maxRunLogs, maxRunLogAge)

	want := []string{names[0], names[1]}
	sort.Strings(want)
	if got := remaining(t, dir); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("kept %v, want only the logs younger than 30 days %v", got, want)
	}
}

func TestPruneLogsLeavesOtherFilesAlone(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-365 * 24 * time.Hour)
	others := []string{"notes.txt", "nrf-factory-latest.log", "nrf-factory-20260101-000000-1.log.bak"}
	for _, name := range others {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("keep\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, runLogName(old, 7)), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, runLogName(old, 8))
	symlinked := os.Symlink(target, link) == nil

	pruneLogs(dir, now, 0, maxRunLogAge)

	for _, name := range append(others, runLogName(old, 7)) {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed: %v", name, err)
		}
	}
	if symlinked {
		if _, err := os.Lstat(link); err != nil {
			t.Errorf("symlink %s was removed: %v", link, err)
		}
		if _, err := os.Stat(target); err != nil {
			t.Errorf("symlink target was removed: %v", err)
		}
	}
}

func TestSetupRunLogWritesConsoleAndFile(t *testing.T) {
	state := t.TempDir()
	t.Setenv("NRF_FACTORY_STATE_DIR", state)
	logsDir := filepath.Join(state, "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	const recent = 25
	var ages []time.Duration
	for i := 1; i <= recent; i++ {
		ages = append(ages, time.Duration(i)*time.Minute)
	}
	ages = append(ages, 31*24*time.Hour)
	names := writeRunLogs(t, logsDir, now, ages)

	var stdout, stderr bytes.Buffer
	logs := setupRunLog(&stdout, &stderr, now, 4242)
	t.Cleanup(func() { _ = logs.close() })
	fmt.Fprintln(logs.stdout, "nRF Factory: http://127.0.0.1:1")
	fmt.Fprintln(logs.stderr, "something failed")

	if stdout.String() != "nRF Factory: http://127.0.0.1:1\n" {
		t.Errorf("stdout = %q, want the line unchanged", stdout.String())
	}
	if stderr.String() != "something failed\n" {
		t.Errorf("stderr = %q, want the line unchanged", stderr.String())
	}
	kept := remaining(t, logsDir)
	if len(kept) != recent+1 {
		t.Errorf("%d logs after start, want the %d recent ones plus this run's", len(kept), recent)
	}
	for _, name := range kept {
		if name == names[recent] {
			t.Errorf("the 31-day-old log %s was kept", name)
		}
	}
	path := filepath.Join(logsDir, runLogName(now, 4242))
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stamped := regexp.MustCompile(`(?m)^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3} `)
	for _, line := range []string{"nRF Factory: http://127.0.0.1:1", "something failed"} {
		if !regexp.MustCompile(stamped.String() + regexp.QuoteMeta(line) + `$`).Match(content) {
			t.Errorf("log file lacks a stamped %q line:\n%s", line, content)
		}
	}
}

func TestSetupRunLogWithoutAWritableDirStillWorks(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NRF_FACTORY_STATE_DIR", filepath.Join(blocker, "state"))

	var stdout, stderr bytes.Buffer
	logs := setupRunLog(&stdout, &stderr, time.Now(), 1)
	t.Cleanup(func() { _ = logs.close() })
	if !strings.HasPrefix(stderr.String(), "無法建立記錄檔") || strings.Count(stderr.String(), "\n") != 1 {
		t.Errorf("stderr = %q, want one warning line", stderr.String())
	}
	stderr.Reset()
	fmt.Fprintln(logs.stdout, "out")
	fmt.Fprintln(logs.stderr, "err")
	fmt.Fprintln(logs.file, "file only")
	if stdout.String() != "out\n" || stderr.String() != "err\n" {
		t.Errorf("stdout = %q, stderr = %q; want the console to keep working", stdout.String(), stderr.String())
	}
}

// TestRunLogWiring covers what main connects to the run log: the log
// package, runtime console output and the flash start and result lines.
func TestRunLogWiring(t *testing.T) {
	state := t.TempDir()
	t.Setenv("NRF_FACTORY_STATE_DIR", state)
	oldOutput, oldFlags := log.Writer(), log.Flags()
	t.Cleanup(func() { log.SetOutput(oldOutput); log.SetFlags(oldFlags) })
	var stdout, stderr bytes.Buffer
	now := time.Now()
	logs := startRunLog(&stdout, &stderr, now, 4343)
	t.Cleanup(func() { _ = logs.close() })

	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		if args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
		}
		return nil
	}
	application := newApp("nrfutil", runner, true, "ready")
	application.setProjects([]project{{id: "demo", name: "Demo Board", version: []*regexp.Regexp{fwverPattern}}}, nil)
	application.attachRunLog(logs)

	log.SetFlags(0)
	log.Print("shutdown: fake failure")

	for i := 0; i < cap(versionSlots); i++ {
		versionSlots <- struct{}{}
	}
	firmware := sideHex("FWVER=1.2.3")
	application.handleInspect(httptest.NewRecorder(), inspectRequest(t, "demo", &firmware))
	for i := 0; i < cap(versionSlots); i++ {
		<-versionSlots
	}

	application.handleFlash(httptest.NewRecorder(), projectFlashRequest(t, "demo", "L", "demo-left.hex", ":00000001FF\n"))

	const busyLine = "版本判定忙碌中，這次略過"
	if !strings.HasPrefix(stdout.String(), busyLine+"\n") {
		t.Errorf("console = %q, want it to start with %q unchanged", stdout.String(), busyLine+"\n")
	}
	if stderr.String() != "shutdown: fake failure\n" {
		t.Errorf("stderr = %q, want the log line unchanged", stderr.String())
	}
	content, err := os.ReadFile(filepath.Join(state, "logs", runLogName(now, 4343)))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"shutdown: fake failure",
		busyLine,
		"燒錄開始：Demo Board · L 側：準備燒錄 demo-left.hex",
		"燒錄結果：L 側燒錄成功",
	} {
		if !regexp.MustCompile(`(?m)^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3} ` + regexp.QuoteMeta(line) + `$`).Match(content) {
			t.Errorf("run log lacks a stamped %q line:\n%s", line, content)
		}
	}
}

func TestFlashLogKeepsAFileNameOnOneLine(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for field, value := range map[string]string{"project": "demo", "side": "L"} {
		if err := writer.WriteField(field, value); err != nil {
			t.Fatal(err)
		}
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="firmware"; filename*=UTF-8''demo%0A2026-01-01%2000%3A00%3A00.000%20fake%0D.hex`)
	part, err := writer.CreatePart(header)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(part, ":00000001FF\n")
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/flash", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())

	runner := func(_ context.Context, _ string, args []string, output io.Writer) error {
		if args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
		}
		return nil
	}
	application := newApp("nrfutil", runner, true, "ready")
	application.setProjects([]project{{id: "demo", name: "Demo Board"}}, nil)
	var runLog bytes.Buffer
	application.runLog = &runLog
	recorder := httptest.NewRecorder()

	application.handleFlash(recorder, request)

	lines := strings.Split(strings.TrimSuffix(runLog.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("run log has %d lines, want start and result:\n%q", len(lines), runLog.String())
	}
	if want := "燒錄開始：Demo Board · L 側：準備燒錄 demo 2026-01-01 00:00:00.000 fake .hex"; lines[0] != want {
		t.Errorf("start line = %q, want %q", lines[0], want)
	}
	events := decodeEvents(t, recorder.Body.Bytes())
	if want := "Demo Board · L 側：準備燒錄 demo\n2026-01-01 00:00:00.000 fake\r.hex"; events[0].Message != want {
		t.Errorf("screen start message = %q, want the file name unchanged %q", events[0].Message, want)
	}
}

func TestToolCheckLineFollowsTheStartupStatus(t *testing.T) {
	const path = "/opt/fake/nrfutil"
	const jLinkMissing = "找不到 SEGGER J-Link；請安裝 J-Link Software"
	cases := []struct {
		name   string
		choice nrfutilChoice
		status toolStatus
		want   string
	}{
		{
			name:   "ready",
			choice: nrfutilChoice{command: path, source: toolSourceBundled},
			status: toolStatus{ready: true, deviceReady: true, message: "nrfutil 8.0.0 · nrfutil-device 2.8.0 · SEGGER J-Link V9.24a OK", path: path, coreVersion: "nrfutil 8.0.0", deviceVersion: "nrfutil-device 2.8.0", jLinkReady: true, jLinkDetail: "V9.24a"},
			want:   "工具檢查：nrfutil 來源：內附（3rd/）；nrfutil：/opt/fake/nrfutil · nrfutil 8.0.0；nrfutil device：nrfutil-device 2.8.0；J-Link 軟體：V9.24a；狀態：nrfutil 8.0.0 · nrfutil-device 2.8.0 · SEGGER J-Link V9.24a OK",
		},
		{
			name:   "device command missing",
			choice: nrfutilChoice{command: path, source: toolSourcePinned},
			status: toolStatus{message: "缺少 nrfutil device command；請執行 nrfutil install device=" + testedDeviceVersion, path: path, coreVersion: "nrfutil 8.0.0"},
			want:   "工具檢查：nrfutil 來源：釘選（設定檔）；nrfutil：/opt/fake/nrfutil · nrfutil 8.0.0；J-Link 軟體：未檢查（nrfutil 或 device 命令未就緒）；狀態：缺少 nrfutil device command；請執行 nrfutil install device=" + testedDeviceVersion,
		},
		{
			name:   "nrfutil does not run",
			choice: nrfutilChoice{command: path, source: toolSourceEnv},
			status: toolStatus{message: nrfutilCannotRunText, path: path},
			want:   "工具檢查：nrfutil 來源：NRFUTIL_PATH；nrfutil：/opt/fake/nrfutil；J-Link 軟體：未檢查（nrfutil 或 device 命令未就緒）；狀態：" + nrfutilCannotRunText,
		},
		{
			name:   "J-Link missing",
			choice: nrfutilChoice{command: path, source: toolSourceBundled},
			status: toolStatus{deviceReady: true, message: jLinkMissing, path: path, coreVersion: "nrfutil 8.0.0", deviceVersion: "nrfutil-device 2.8.0", jLinkDetail: jLinkMissing},
			want:   "工具檢查：nrfutil 來源：內附（3rd/）；nrfutil：/opt/fake/nrfutil · nrfutil 8.0.0；nrfutil device：nrfutil-device 2.8.0；J-Link 軟體：未就緒；狀態：" + jLinkMissing,
		},
		{
			name:   "nrfutil not found",
			choice: nrfutilChoice{command: "nrfutil", source: toolSourcePath},
			status: toolStatus{message: nrfutilNotFoundText},
			want:   "工具檢查：nrfutil 來源：PATH；J-Link 軟體：未檢查（nrfutil 或 device 命令未就緒）；狀態：" + nrfutilNotFoundText,
		},
		{
			name:   "blocked",
			choice: nrfutilChoice{block: nrfutilReplacedText},
			want:   "工具檢查：J-Link 軟體：未檢查（nrfutil 或 device 命令未就緒）；狀態：" + nrfutilReplacedText,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			application := startupApp(tc.choice, func(string) toolStatus { return tc.status }, io.Discard)
			if got := application.toolCheckLine("工具檢查："); got != tc.want {
				t.Errorf("line = %q\nwant   %q", got, tc.want)
			}
		})
	}
}

func TestToolCheckLineStaysOnOneLine(t *testing.T) {
	application := startupApp(nrfutilChoice{command: "/opt/fake/nrfutil", source: toolSourceEnv}, func(string) toolStatus {
		return toolStatus{message: "nrfutil 無法執行\r\n2026-01-01 00:00:00.000 fake", path: "/opt/fake/nrfutil"}
	}, io.Discard)
	if got := application.toolCheckLine("工具檢查："); strings.ContainsAny(got, "\r\n") {
		t.Errorf("line = %q, want control characters replaced", got)
	}
}

func TestLogSafeReplacesControlCharacters(t *testing.T) {
	if got, want := logSafe("a\nb\r\tc\x00d·e"), "a b  c d·e"; got != want {
		t.Errorf("logSafe = %q, want %q", got, want)
	}
}

func TestFlashLogsStartAndResult(t *testing.T) {
	const firmware = ":0400000001020304F2\n:00000001FF\n"
	listOK := func(output io.Writer) { _, _ = io.WriteString(output, oneJLink) }
	cases := []struct {
		name    string
		program func(context.Context) error
		abort   bool
		want    string
	}{
		{name: "success", program: func(context.Context) error { return nil }, want: "燒錄結果：L 側燒錄成功"},
		{name: "failure", program: func(context.Context) error { return errors.New("exit status 1") }, want: "燒錄結果：燒錄失敗："},
		{name: "aborted", program: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, abort: true, want: "燒錄結果：燒錄已被強制中止"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := func(ctx context.Context, _ string, args []string, output io.Writer) error {
				if args[1] == "list" {
					listOK(output)
					return nil
				}
				return tc.program(ctx)
			}
			application := newApp("nrfutil", runner, true, "ready")
			application.setProjects([]project{{id: "demo", name: "Demo Board"}}, nil)
			var log bytes.Buffer
			application.runLog = &log
			if tc.abort {
				application.abortOperations()
			}

			application.handleFlash(httptest.NewRecorder(), projectFlashRequest(t, "demo", "L", "demo-left.hex", firmware))

			lines := strings.Split(strings.TrimSuffix(log.String(), "\n"), "\n")
			if len(lines) != 2 {
				t.Fatalf("log has %d lines, want start and result:\n%s", len(lines), log.String())
			}
			if lines[0] != "燒錄開始：Demo Board · L 側：準備燒錄 demo-left.hex" {
				t.Errorf("start line = %q", lines[0])
			}
			if !strings.HasPrefix(lines[1], tc.want) {
				t.Errorf("result line = %q, want prefix %q", lines[1], tc.want)
			}
			if strings.Contains(log.String(), "0102030") {
				t.Errorf("log carries firmware content:\n%s", log.String())
			}
		})
	}
}
