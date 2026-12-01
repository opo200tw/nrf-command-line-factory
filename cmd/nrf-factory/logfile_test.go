package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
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

func TestPruneLogsKeepsTheNewest(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	var ages []time.Duration
	for i := 0; i < 25; i++ {
		ages = append(ages, time.Duration(i)*time.Hour)
	}
	names := writeRunLogs(t, dir, now, ages)

	pruneLogs(dir, now, keepRunLogs, maxRunLogAge)

	want := append([]string(nil), names[:keepRunLogs]...)
	sort.Strings(want)
	if got := remaining(t, dir); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("kept:\n%v\nwant the %d newest:\n%v", got, keepRunLogs, want)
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

	pruneLogs(dir, now, keepRunLogs, maxRunLogAge)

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
	var ages []time.Duration
	for i := 1; i <= keepRunLogs+3; i++ {
		ages = append(ages, time.Duration(i)*time.Minute)
	}
	writeRunLogs(t, logsDir, now, ages)

	var stdout, stderr bytes.Buffer
	logs := setupRunLog(&stdout, &stderr, now, 4242)
	fmt.Fprintln(logs.stdout, "nRF Factory: http://127.0.0.1:1")
	fmt.Fprintln(logs.stderr, "something failed")

	if stdout.String() != "nRF Factory: http://127.0.0.1:1\n" {
		t.Errorf("stdout = %q, want the line unchanged", stdout.String())
	}
	if stderr.String() != "something failed\n" {
		t.Errorf("stderr = %q, want the line unchanged", stderr.String())
	}
	if got := len(remaining(t, logsDir)); got != keepRunLogs {
		t.Errorf("%d logs after start, want %d including this run's", got, keepRunLogs)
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

func TestRuntimeConsoleOutputReachesTheRunLog(t *testing.T) {
	state := t.TempDir()
	t.Setenv("NRF_FACTORY_STATE_DIR", state)
	var stdout, stderr bytes.Buffer
	now := time.Now()
	logs := setupRunLog(&stdout, &stderr, now, 4343)

	application := newApp("nrfutil", nil, true, "ready")
	application.setProjects([]project{{id: "demo", name: "Demo Board", version: []*regexp.Regexp{fwverPattern}}}, nil)
	application.console = logs.stdout

	for i := 0; i < cap(versionSlots); i++ {
		versionSlots <- struct{}{}
	}
	firmware := sideHex("FWVER=1.2.3")
	application.handleInspect(httptest.NewRecorder(), inspectRequest(t, "demo", &firmware))
	for i := 0; i < cap(versionSlots); i++ {
		<-versionSlots
	}

	const line = "版本判定忙碌中，這次略過"
	if stdout.String() != line+"\n" {
		t.Errorf("console = %q, want %q unchanged", stdout.String(), line+"\n")
	}
	content, err := os.ReadFile(filepath.Join(state, "logs", runLogName(now, 4343)))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}\.\d{3} ` + line + `$`).Match(content) {
		t.Errorf("run log lacks a stamped %q line:\n%s", line, content)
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
