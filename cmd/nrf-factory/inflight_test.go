package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

const bareInflightNotice = "上次有一筆燒錄沒有得到結果：程式在燒錄中被結束，請重新燒錄那一片確認"

func testInflightRecord() inflightRecord {
	return inflightRecord{Project: "Demo Board", Side: "R", Firmware: "demo-right.hex", Started: time.Date(2026, 3, 4, 5, 6, 7, 8, time.UTC)}
}

func inflightFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// scanUntilEmpty scans until the directory is empty and returns every notice.
// On Windows an antivirus or indexing service can hold a just-closed file for
// a moment, so a single scan may legitimately skip it.
func scanUntilEmpty(t *testing.T, dir string) []string {
	t.Helper()
	var notices []string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		notices = append(notices, scanInflight(dir)...)
		names := inflightFiles(t, dir)
		if len(names) == 0 {
			return notices
		}
		if time.Now().After(deadline) {
			t.Fatalf("marker still there after scanning for 5s: %v", names)
		}
	}
}

func TestInflightNoticeText(t *testing.T) {
	record := testInflightRecord()
	stamp := record.Started.Local().Format("2006-01-02 15:04:05")
	data, _ := json.Marshal(record)
	want := "上次有一筆燒錄沒有得到結果（Demo Board、R 側、demo-right.hex、" + stamp + "）：程式在燒錄中被結束，目標可能已經寫完也可能沒有，請重新燒錄那一片確認"
	if got := inflightNotice(data); got != want {
		t.Errorf("notice = %q, want %q", got, want)
	}

	record.Project = ""
	data, _ = json.Marshal(record)
	want = "上次有一筆燒錄沒有得到結果（R 側、demo-right.hex、" + stamp + "）：程式在燒錄中被結束，目標可能已經寫完也可能沒有，請重新燒錄那一片確認"
	if got := inflightNotice(data); got != want {
		t.Errorf("notice without project = %q, want %q", got, want)
	}
}

func TestInflightNoticeWriteFailed(t *testing.T) {
	record := testInflightRecord()
	stamp := record.Started.Local().Format("2006-01-02 15:04:05")
	record.WriteFailed = true
	data, _ := json.Marshal(record)
	want := "上次有一筆燒錄執行過寫入命令但沒有成功，程式隨後停止（Demo Board、R 側、demo-right.hex、" + stamp + "）：目標的內容不確定，請重新燒錄那一片確認"
	if got := inflightNotice(data); got != want {
		t.Errorf("notice = %q, want %q", got, want)
	}

	record.Project = ""
	data, _ = json.Marshal(record)
	want = "上次有一筆燒錄執行過寫入命令但沒有成功，程式隨後停止（R 側、demo-right.hex、" + stamp + "）：目標的內容不確定，請重新燒錄那一片確認"
	if got := inflightNotice(data); got != want {
		t.Errorf("notice without project = %q, want %q", got, want)
	}

	older := `{"project":"Demo Board","side":"R","firmware":"demo-right.hex","started":"2026-03-04T05:06:07.000000008Z"}`
	want = "上次有一筆燒錄沒有得到結果（Demo Board、R 側、demo-right.hex、" + stamp + "）：程式在燒錄中被結束，目標可能已經寫完也可能沒有，請重新燒錄那一片確認"
	if got := inflightNotice([]byte(older)); got != want {
		t.Errorf("notice from an older marker = %q, want %q", got, want)
	}
}

// A file name with a newline or ESC must not forge a line in the console or
// the run log.
func TestInflightNoticeStripsControlCharacters(t *testing.T) {
	record := testInflightRecord()
	record.Project = "Demo\x1b[31m"
	record.Firmware = "demo\n2026-01-01 00:00:00.000 燒錄結果：R 側燒錄成功\r.hex"
	data, _ := json.Marshal(record)
	got := inflightNotice(data)
	if strings.ContainsAny(got, "\n\r\x1b") {
		t.Fatalf("notice keeps control characters: %q", got)
	}
	stamp := record.Started.Local().Format("2006-01-02 15:04:05")
	want := "上次有一筆燒錄沒有得到結果（Demo [31m、R 側、demo 2026-01-01 00:00:00.000 燒錄結果：R 側燒錄成功 .hex、" + stamp + "）：程式在燒錄中被結束，目標可能已經寫完也可能沒有，請重新燒錄那一片確認"
	if got != want {
		t.Errorf("notice = %q, want %q", got, want)
	}
}

func TestInflightMarkerContentAndPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), inflightDirName)
	record := testInflightRecord()
	marker, err := writeInflightMarker(dir, record, 4321)
	if err != nil {
		t.Fatal(err)
	}
	defer marker.release()

	if names := inflightFiles(t, dir); !reflect.DeepEqual(names, []string{inflightName(4321, record.Started)}) {
		t.Fatalf("inflight dir = %v", names)
	}
	data, err := os.ReadFile(marker.path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("marker is not JSON: %v: %s", err, data)
	}
	if len(raw) != 4 || raw["project"] != "Demo Board" || raw["side"] != "R" || raw["firmware"] != "demo-right.hex" || raw["started"] == nil {
		t.Errorf("marker content = %s", data)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
			t.Errorf("dir mode = %v, want 0700", info.Mode().Perm())
		}
		if info, _ := os.Stat(marker.path); info.Mode().Perm() != 0o600 {
			t.Errorf("file mode = %v, want 0600", info.Mode().Perm())
		}
	}
}

func TestInflightHeldMarkerIsSkippedAndAbandonedOneReported(t *testing.T) {
	dir := t.TempDir()
	record := testInflightRecord()
	marker, err := writeInflightMarker(dir, record, 4321)
	if err != nil {
		t.Fatal(err)
	}
	defer marker.release()

	if notices := scanInflight(dir); len(notices) != 0 {
		t.Fatalf("held marker reported: %q", notices)
	}
	if _, err := os.Stat(marker.path); err != nil {
		t.Fatalf("held marker touched by the scan: %v", err)
	}

	// Closing without removing is what a killed holder leaves behind.
	if err := marker.file.Close(); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(record)
	want := []string{inflightNotice(data)}
	if notices := scanUntilEmpty(t, dir); !reflect.DeepEqual(notices, want) {
		t.Fatalf("notices = %q, want %q", notices, want)
	}
	if notices := scanInflight(dir); len(notices) != 0 {
		t.Errorf("second scan reported again: %q", notices)
	}
}

func TestInflightReleaseRemovesMarker(t *testing.T) {
	dir := t.TempDir()
	marker, err := writeInflightMarker(dir, testInflightRecord(), 4321)
	if err != nil {
		t.Fatal(err)
	}
	marker.release()
	marker.release()
	if names := inflightFiles(t, dir); len(names) != 0 {
		t.Errorf("released marker left behind: %v", names)
	}
	if notices := scanInflight(dir); len(notices) != 0 {
		t.Errorf("released marker reported: %q", notices)
	}
}

func TestInflightBrokenMarkersGetBareNotice(t *testing.T) {
	cases := map[string][]byte{
		"flash-1-1.json": []byte("{not json"),
		"flash-1-2.json": []byte(`{"project":"","side":"X","firmware":"a.hex","started":"2026-03-04T05:06:07Z"}`),
		"flash-1-3.json": []byte(`{"project":"","side":"L","firmware":"dir/a.hex","started":"2026-03-04T05:06:07Z"}`),
		"flash-1-4.json": []byte(`{"project":"","side":"L","firmware":"a.hex"}`),
		"flash-1-5.json": {},
		"flash-1-6.json": bytes.Repeat([]byte(" "), maxInflightBytes+1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
				t.Fatal(err)
			}
			if notices := scanInflight(dir); !reflect.DeepEqual(notices, []string{bareInflightNotice}) {
				t.Errorf("notices = %q", notices)
			}
			if names := inflightFiles(t, dir); len(names) != 0 {
				t.Errorf("broken marker not removed: %v", names)
			}
		})
	}
}

func TestInflightScanIgnoresForeignFilesAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	valid, _ := json.Marshal(testInflightRecord())
	for _, name := range []string{"notes.json", "flash-1-2.json.bak", "flash-a-2.json", ".flash-1-2.json.tmp"} {
		if err := os.WriteFile(filepath.Join(dir, name), valid, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "flash-1-3.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(outside, valid, 0o600); err != nil {
		t.Fatal(err)
	}
	linked := true
	if err := os.Symlink(outside, filepath.Join(dir, "flash-1-4.json")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		linked = false
	}
	before := inflightFiles(t, dir)

	if notices := scanInflight(dir); len(notices) != 0 {
		t.Errorf("notices = %q, want none", notices)
	}
	if after := inflightFiles(t, dir); !reflect.DeepEqual(after, before) {
		t.Errorf("dir changed: before %v, after %v", before, after)
	}
	if linked {
		if data, err := os.ReadFile(outside); err != nil || !bytes.Equal(data, valid) {
			t.Errorf("symlink target touched: %v %s", err, data)
		}
	}
}

func TestInflightDoneMarkerRemovedWithoutNotice(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flash-1-9.json")
	if err := os.WriteFile(path, inflightDoneContent, 0o600); err != nil {
		t.Fatal(err)
	}
	if notices := scanInflight(dir); len(notices) != 0 {
		t.Errorf("done marker reported: %q", notices)
	}
	if names := inflightFiles(t, dir); len(names) != 0 {
		t.Errorf("done marker not removed: %v", names)
	}
}

func TestInflightClaimAndTempNames(t *testing.T) {
	path := filepath.Join("state", inflightDirName, "flash-12-34.json")
	claim := inflightClaimPath(path, 56, time.Unix(0, 78))
	if want := filepath.Join("state", inflightDirName, ".flash-12-34.json.claim-56-78"); claim != want {
		t.Errorf("claim path = %q, want %q", claim, want)
	}
	temp := inflightTempPath(path)
	if want := filepath.Join("state", inflightDirName, ".flash-12-34.json.tmp"); temp != want {
		t.Errorf("temp path = %q, want %q", temp, want)
	}
	for _, name := range []string{filepath.Base(claim), filepath.Base(temp)} {
		if inflightNameRe.MatchString(name) {
			t.Errorf("%q matches the marker pattern; a scan would claim it again", name)
		}
	}
	if !inflightClaimRe.MatchString(filepath.Base(claim)) || !inflightTempRe.MatchString(filepath.Base(temp)) {
		t.Error("claim or temp name does not match its own leftover pattern")
	}
}

func TestInflightScanRemovesOnlyOldLeftovers(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-inflightLeftoverAge - time.Minute)
	marker := filepath.Join(dir, "flash-1-2.json")
	oldClaim := filepath.Base(inflightClaimPath(marker, 3, old))
	newClaim := filepath.Base(inflightClaimPath(marker, 3, now))
	files := []string{oldClaim, newClaim, ".flash-1-5.json.tmp", ".flash-1-6.json.tmp", ".flash-1-7.json.other", "notes.txt"}
	for _, name := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A claim file keeps the marker's old modification time; only the claim
	// time in its name decides, so give the fresh claim an old mtime too.
	for _, name := range []string{newClaim, ".flash-1-5.json.tmp"} {
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(dir, oldClaim), now, now); err != nil {
		t.Fatal(err)
	}

	if notices := scanInflight(dir); len(notices) != 0 {
		t.Errorf("leftovers produced notices: %q", notices)
	}
	want := []string{newClaim, ".flash-1-6.json.tmp", ".flash-1-7.json.other", "notes.txt"}
	sort.Strings(want)
	if got := inflightFiles(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("files after scan = %v, want %v", got, want)
	}
}

func TestInflightActive(t *testing.T) {
	now := time.Now()
	valid, _ := json.Marshal(testInflightRecord())
	old := now.Add(-inflightActiveAge - time.Minute)
	type file struct {
		name    string
		content []byte
		mtime   time.Time
	}
	marker := func(started time.Time) string { return inflightName(4321, started) }
	cases := []struct {
		name  string
		files []file
		want  bool
	}{
		{"just started", []file{{marker(now), valid, now}}, true},
		{"past the flash timeout but within the kill margin", []file{{marker(now.Add(-flashTimeout - time.Second)), valid, old}}, true},
		{"just under the threshold", []file{{marker(now.Add(-inflightActiveAge + time.Second)), valid, old}}, true},
		{"past the threshold", []file{{marker(now.Add(-inflightActiveAge - time.Second)), valid, now}}, false},
		{"slightly in the future", []file{{marker(now.Add(time.Minute)), valid, now}}, true},
		{"in the future within the threshold", []file{{marker(now.Add(inflightActiveAge - time.Second)), valid, now}}, true},
		{"far in the future", []file{{marker(now.Add(inflightActiveAge + time.Minute)), valid, now}}, false},
		{"done", []file{{marker(now), inflightDoneContent, now}}, false},
		{"unparsable time with a young mtime", []file{{"flash-1-99999999999999999999.json", valid, now}}, false},
		{"young non-marker names", []file{
			{"." + marker(now) + ".tmp", valid, now},
			{filepath.Base(inflightClaimPath(marker(now), 1, now)), valid, now},
			{marker(now) + ".bak", valid, now},
			{"notes.json", valid, now},
		}, false},
		{"old and young", []file{{marker(old), valid, old}, {marker(now), valid, now}}, true},
		{"empty dir", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range tc.files {
				path := filepath.Join(dir, f.name)
				if err := os.WriteFile(path, f.content, 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, f.mtime, f.mtime); err != nil {
					t.Fatal(err)
				}
			}
			if got := inflightActive(dir, now); got != tc.want {
				t.Errorf("inflightActive = %v, want %v", got, tc.want)
			}
		})
	}

	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, marker(now)), 0o700); err != nil {
		t.Fatal(err)
	}
	if inflightActive(dir, now) {
		t.Error("a directory under a marker name counts as a flash")
	}
	if inflightActive(filepath.Join(t.TempDir(), "absent"), now) || inflightActive("", now) {
		t.Error("a missing inflight dir counts as a flash")
	}
}

func TestInflightScanMissingDir(t *testing.T) {
	if notices := scanInflight(filepath.Join(t.TempDir(), "absent")); notices != nil {
		t.Errorf("notices = %q", notices)
	}
}

// markerCheckingLog records whether the marker still existed when the result
// line was written, so the tests prove it is removed only after that line.
type markerCheckingLog struct {
	dir         string
	presentAt   []bool
	resultLines []string
}

func (l *markerCheckingLog) Write(p []byte) (int, error) {
	if line := string(p); strings.HasPrefix(line, "燒錄結果：") {
		entries, _ := os.ReadDir(l.dir)
		l.presentAt = append(l.presentAt, len(entries) == 1)
		l.resultLines = append(l.resultLines, line)
	}
	return len(p), nil
}

// markerCheckingRecorder records whether the marker was already gone when the
// final event reached the client: a slow client must not keep it on disk.
type markerCheckingRecorder struct {
	*httptest.ResponseRecorder
	dir           string
	finalSeen     bool
	goneWhenFinal bool
}

func (r *markerCheckingRecorder) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"done":true`)) {
		entries, _ := os.ReadDir(r.dir)
		r.finalSeen = true
		r.goneWhenFinal = len(entries) == 0
	}
	return r.ResponseRecorder.Write(p)
}

func TestFlashRemovesInflightMarkerAfterEveryResult(t *testing.T) {
	cases := []struct {
		name    string
		program func(ctx context.Context, application *app) error
		result  string
		held    bool
	}{
		{"success", func(context.Context, *app) error { return nil }, "燒錄結果：R 側燒錄成功", false},
		{"failure", func(context.Context, *app) error { return errors.New("exit status 1") }, "燒錄結果：燒錄失敗", true},
		{"aborted", func(ctx context.Context, application *app) error {
			application.abortOperations()
			<-ctx.Done()
			return ctx.Err()
		}, "燒錄結果：燒錄已被強制中止", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateTemp(t)
			dir := filepath.Join(t.TempDir(), inflightDirName)
			var application *app
			var markersDuringProgram []string
			application = newApp("nrfutil", func(ctx context.Context, _ string, args []string, output io.Writer) error {
				if args[1] == "list" {
					_, _ = io.WriteString(output, oneJLink)
					return nil
				}
				markersDuringProgram = inflightFiles(t, dir)
				return tc.program(ctx, application)
			}, true, "ready")
			application.inflightDir = dir
			application.held.period = 50 * time.Millisecond
			releaseHeldOnCleanup(t, application)
			runLog := &markerCheckingLog{dir: dir}
			application.runLog = runLog

			recorder := &markerCheckingRecorder{ResponseRecorder: httptest.NewRecorder(), dir: dir}
			application.handleFlash(recorder, flashRequest(t, "R", "demo-right.hex", ":00000001FF\n"))

			if !recorder.finalSeen {
				t.Fatalf("no final event; body = %s", recorder.Body.String())
			}
			if recorder.goneWhenFinal == tc.held {
				t.Errorf("marker gone when the final event was sent = %v, want %v", recorder.goneWhenFinal, !tc.held)
			}
			if len(markersDuringProgram) != 1 || !inflightNameRe.MatchString(markersDuringProgram[0]) {
				t.Fatalf("markers while programming = %v", markersDuringProgram)
			}
			if len(runLog.resultLines) != 1 || !strings.HasPrefix(runLog.resultLines[0], tc.result) {
				t.Fatalf("result lines = %q, want prefix %q", runLog.resultLines, tc.result)
			}
			if !runLog.presentAt[0] {
				t.Error("marker removed before the result line was written")
			}
			for deadline := time.Now().Add(2 * time.Second); len(inflightFiles(t, dir)) != 0; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("marker left 2s after the flash: %v", inflightFiles(t, dir))
				}
			}
		})
	}
}

func TestFlashPanicRemovesInflightMarker(t *testing.T) {
	isolateTemp(t)
	dir := t.TempDir()
	boom := errors.New("boom")
	application := newApp("nrfutil", func(_ context.Context, _ string, args []string, output io.Writer) error {
		if args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		panic(boom)
	}, true, "ready")
	application.inflightDir = dir
	func() {
		defer func() {
			if recovered := recover(); recovered != boom {
				t.Fatalf("recovered %v, want the injected panic", recovered)
			}
		}()
		application.handleFlash(httptest.NewRecorder(), flashRequest(t, "L", "app.hex", ":00000001FF\n"))
	}()
	if names := inflightFiles(t, dir); len(names) != 0 {
		t.Errorf("marker left after a panic: %v", names)
	}
}

func TestFlashContinuesWhenInflightMarkerFails(t *testing.T) {
	isolateTemp(t)
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	programmed := false
	application := newApp("nrfutil", func(_ context.Context, _ string, args []string, output io.Writer) error {
		if args[1] == "list" {
			_, _ = io.WriteString(output, oneJLink)
			return nil
		}
		programmed = true
		return nil
	}, true, "ready")
	application.inflightDir = filepath.Join(blocker, inflightDirName)
	var console bytes.Buffer
	application.console = &console

	recorder := httptest.NewRecorder()
	application.handleFlash(recorder, flashRequest(t, "L", "app.hex", ":00000001FF\n"))

	if !programmed {
		t.Fatal("flash did not run")
	}
	events := decodeEvents(t, recorder.Body.Bytes())
	if last := events[len(events)-1]; !last.Success || last.State == nil || last.State.LeftCount != 1 {
		t.Errorf("last event = %+v", last)
	}
	if got := console.String(); strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "無法寫入未確認燒錄標記，本次燒錄照常進行：") {
		t.Errorf("console = %q, want one warning line", got)
	}
}

func TestNoticesInSnapshot(t *testing.T) {
	application := newApp("nrfutil", nil, true, "ready")
	recorder := httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest("GET", "/api/state", nil))
	if strings.Contains(recorder.Body.String(), "notices") {
		t.Fatalf("notices must be omitted when empty: %s", recorder.Body.String())
	}

	application.notices = []string{bareInflightNotice}
	recorder = httptest.NewRecorder()
	application.handleState(recorder, httptest.NewRequest("GET", "/api/state", nil))
	var state snapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(state.Notices, []string{bareInflightNotice}) {
		t.Errorf("notices = %q", state.Notices)
	}
}
