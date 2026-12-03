//go:build !windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func (a *runningApp) notices() []string {
	a.t.Helper()
	response, err := getWithToken(a.base, a.token, "/api/state")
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

func TestCheckSkipsConnectWhileAnotherInstanceFlashes(t *testing.T) {
	stateDir := t.TempDir()
	app := startAppWithState(t, "8", stateDir)
	flash := app.startFlash()
	app.waitForWrite()

	script, calls := markerNRFUtil(t)
	env := []string{
		"NRFUTIL_PATH=" + script,
		"NRFUTIL_HOME=" + t.TempDir(),
		"NRF_FACTORY_STATE_DIR=" + stateDir,
		"PATH=" + fakeJLinkPath(t),
		"TMPDIR=" + t.TempDir(),
	}
	check := func() (exitedApp, string) {
		t.Helper()
		_ = os.Remove(calls)
		_, result := runAppToExit(t, env, 20*time.Second, "-dev", "-check")
		got := <-result
		ran, _ := os.ReadFile(calls)
		if got.code != 0 || !strings.Contains(got.stdout, "[PASS] J-Link：FAKE0001\n") {
			t.Fatalf("-check exit code = %d; stdout:\n%s\nstderr:\n%s\ncalls:\n%s", got.code, got.stdout, got.stderr, ran)
		}
		return got, string(ran)
	}

	during, ran := check()
	if !strings.Contains(during.stdout, checkConnectSkipped+"\n") {
		t.Errorf("-check during the flash did not skip the connect check; stdout:\n%s", during.stdout)
	}
	if strings.Contains(ran, "device-info") || !strings.Contains(ran, "device list") {
		t.Errorf("-check during the flash ran:\n%s", ran)
	}
	if !runLogsContain(t, stateDir, checkConnectSkipped) {
		t.Error("run log does not record the skipped connect check")
	}
	if len(readInflightMarkers(t, stateDir)) != 1 {
		t.Error("the flashing instance's marker is gone after -check")
	}

	select {
	case body := <-flash:
		if last := lastLine(body); !strings.Contains(last, `"success":true`) {
			t.Fatalf("flash after -check = %s", body)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("flash did not finish")
	}
	if entries, err := os.ReadDir(filepath.Join(stateDir, inflightDirName)); err != nil || len(entries) != 0 {
		t.Errorf("inflight dir after the flash = %v, %v; want empty", entries, err)
	}

	after, ran := check()
	if !strings.Contains(after.stdout, checkConnectNoTarget+"\n") || strings.Contains(after.stdout, checkConnectSkipped) {
		t.Errorf("-check after the flash did not run the connect check; stdout:\n%s", after.stdout)
	}
	if !strings.Contains(ran, "device device-info --serial-number FAKE0001") {
		t.Errorf("-check after the flash did not run device-info; calls:\n%s", ran)
	}

	app.ctrlC()
	if code := app.waitExit(10 * time.Second); code != 0 {
		t.Fatalf("app exit code = %d; console:\n%s", code, app.console.String())
	}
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
