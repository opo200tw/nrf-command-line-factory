//go:build !windows

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func (a *runningApp) notices() []string {
	a.t.Helper()
	response, err := http.Get(a.url + "/api/state")
	if err != nil {
		a.t.Fatal(err)
	}
	defer response.Body.Close()
	var state snapshot
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		a.t.Fatal(err)
	}
	return state.Notices
}

func readInflightMarkers(t *testing.T, stateDir string) []inflightRecord {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(stateDir, inflightDirName, "flash-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var records []inflightRecord
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record inflightRecord
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatalf("marker %s: %v: %s", path, err, data)
		}
		records = append(records, record)
	}
	return records
}

func runLogsContain(t *testing.T, stateDir, text string) bool {
	t.Helper()
	paths, _ := filepath.Glob(filepath.Join(stateDir, "logs", "*.log"))
	for _, path := range paths {
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), text) {
			return true
		}
	}
	return false
}

// SIGKILL stands in for Task Manager, taskkill /F, logoff or a crash: nothing
// in the app runs, so only the marker on disk tells the next start.
func TestKilledDuringFlashReportsOnNextStart(t *testing.T) {
	stateDir := t.TempDir()
	first := startAppWithState(t, "5", stateDir)
	first.startFlash()
	first.waitForWrite()

	markers := readInflightMarkers(t, stateDir)
	if len(markers) != 1 {
		t.Fatalf("markers during the flash = %+v, want one", markers)
	}
	if err := first.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatalf("SIGKILL: %v", err)
	}
	first.waitExit(10 * time.Second)

	want := "上次有一筆燒錄沒有得到結果（L 側、app.hex、" + markers[0].Started.Local().Format("2006-01-02 15:04:05") +
		"）：程式在燒錄中被結束，目標可能已經寫完也可能沒有，請重新燒錄那一片確認"

	second := startAppWithState(t, "1", stateDir)
	if got := second.notices(); len(got) != 1 || got[0] != want {
		t.Errorf("notices after restart = %q, want %q", got, want)
	}
	if got := second.notices(); len(got) != 1 {
		t.Errorf("notices on a second page load = %q, want the same one", got)
	}
	if console := second.console.String(); !strings.Contains(console, want) {
		t.Errorf("console does not show the notice:\n%s", console)
	}
	if !runLogsContain(t, stateDir, want) {
		t.Error("run log does not record the notice")
	}
	if entries, err := os.ReadDir(filepath.Join(stateDir, inflightDirName)); err != nil || len(entries) != 0 {
		t.Errorf("inflight dir after restart = %v, %v; want empty", entries, err)
	}
	second.ctrlC()
	if code := second.waitExit(10 * time.Second); code != 0 {
		t.Fatalf("second run exit code = %d; console:\n%s", code, second.console.String())
	}

	third := startAppWithState(t, "1", stateDir)
	if got := third.notices(); len(got) != 0 {
		t.Errorf("notices on the third start = %q, want none", got)
	}
	if console := third.console.String(); strings.Contains(console, "上次有一筆燒錄沒有得到結果") {
		t.Errorf("third start repeats the notice:\n%s", console)
	}
}
