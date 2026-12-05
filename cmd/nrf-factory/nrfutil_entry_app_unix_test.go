//go:build !windows

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNoNRFUtilRunsWithoutAReadyResult(t *testing.T) {
	f := newInstallFixture(t)
	t.Setenv(fakeLauncherConfigEnv, f.config)
	stationJLink(t)
	launcher := f.opts.command

	if err := execCommand(context.Background(), nrfutilEnv{}, launcher, []string{"device", "list"}, io.Discard); err == nil {
		t.Error("execCommand ran with the zero environment")
	}
	if status := preflight(nrfutilEnv{}, launcher); status.ready || status.coreVersion != "" {
		t.Errorf("preflight with the zero environment = %+v", status)
	}
	failed := nrfutilFailed(nrfutilFailInstall, nrfutilInstallFailedText)
	if reportStationCheck(launcher, failed, "", io.Discard) {
		t.Error("-check passed after a failed install")
	}
	isolateTemp(t)
	application := startupInstallApp(nrfutilChoice{command: launcher, source: toolSourceBundled}, io.Discard)
	application.finishNRFUtilInstall(context.Background(), failed)
	assertRefused(t, application, nrfutilInstallFailedText)
	if calls := readFakeLauncherCalls(t, f.calls); len(calls) != 0 {
		t.Errorf("nrfutil ran without a ready install: %+v", calls)
	}
}

// Another running instance is flashing while this one would have to reinstall:
// the operator sees why, and nothing is deleted.
func TestStartupWaitsForAnotherInstanceFlashing(t *testing.T) {
	f := newInstallFixture(t)
	f.setLauncher(fakeLauncherConfig{Answers: stationAnswers()})
	if result := ensureNRFUtilInstalled(context.Background(), f.opts); !result.ready {
		t.Fatalf("first install = %+v", result)
	}
	f.writePackages(pinnedNRFUtilVersions(), testedCoreVersion+"-rebuilt", testedDeviceVersion)
	f.opts.flashActive = func() bool { return true }
	isolateTemp(t)
	a := startFixtureInstall(t, f)
	a.waitDone(t)
	if state := a.currentSnapshot(); !state.ToolBlocked || state.ToolMessage != nrfutilFlashActiveText {
		t.Fatalf("state = %+v, want blocked with %q", state, nrfutilFlashActiveText)
	}
	assertRefused(t, a.app, nrfutilFlashActiveText)
	if _, err := os.Stat(filepath.Join(f.root(), pinnedNRFUtilVersions().dirName())); err != nil {
		t.Errorf("the installed directory was touched while another instance flashed: %v", err)
	}
}

func TestStationFlashActiveReadsTheStateDir(t *testing.T) {
	state := t.TempDir()
	t.Setenv("NRF_FACTORY_STATE_DIR", state)
	active := stationFlashActive()
	if active() {
		t.Fatal("flash reported active with no marker")
	}
	dir := filepath.Join(state, inflightDirName)
	marker, err := writeInflightMarker(dir, inflightRecord{Project: "fake", Side: "L", Firmware: "app.hex", Started: time.Now()}, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(marker.release)
	if !active() {
		t.Error("a fresh unconfirmed-flash marker in the state dir was not seen")
	}
}

func blockedFixtureInstall(t *testing.T) (*installFixture, installedApp) {
	t.Helper()
	f := newInstallFixture(t)
	started := filepath.Join(t.TempDir(), "started")
	f.setLauncher(fakeLauncherConfig{
		Answers:     stationAnswers(),
		StartedFile: map[string]string{"install": started},
		Block:       map[string]bool{"install": true},
	})
	a := startFixtureInstall(t, f)
	waitForFile(t, started, 10*time.Second)
	return f, a
}

func (f *installFixture) assertAbortedInstallGone() {
	f.t.Helper()
	if _, err := os.Stat(f.marker()); err == nil {
		f.t.Error("an aborted install wrote its completion marker")
	}
	var pids []int
	for _, c := range readFakeLauncherCalls(f.t, f.calls) {
		pids = append(pids, c.Pid)
	}
	assertProcessesGone(f.t, pids)
}

func TestRunStopAbortsTheStartupInstallAtOnce(t *testing.T) {
	f, a := blockedFixtureInstall(t)

	begin := time.Now()
	r := startRunStop(t, a.app, nil, nil, time.Minute)
	r.send(t, os.Interrupt)
	r.finish(t, 0, "收到 "+os.Interrupt.String()+"，停止服務\n")
	if elapsed := time.Since(begin); elapsed > abortGrace {
		t.Errorf("stop took %v, want the install aborted within %v", elapsed, abortGrace)
	}
	if !strings.Contains(a.console.String(), nrfutilInstallResultPrefix+"已中止\n") || !strings.Contains(a.console.String(), nrfutilInstallAbortedText+"\n") {
		t.Errorf("console = %q, want the aborted result line and the install-aborted message", a.console.String())
	}
	f.assertAbortedInstallGone()
}

// The window failing to open exits through fail, which does not return: the
// install must be ended first, or nrfutil outlives the program.
func TestWindowFailureAbortsTheStartupInstall(t *testing.T) {
	f, a := blockedFixtureInstall(t)
	a.mu.Lock()
	a.notices = []string{"上次有一筆燒錄沒有得到結果：A"}
	a.mu.Unlock()

	var got []string
	code := serveWindow(a.app, true,
		func() (*browserSession, string) { return nil, guiNoBrowserMessage },
		func(*browserSession) int { t.Error("stop ran after the window failed"); return 0 },
		func(code int, message string, notices ...string) { got = append([]string{message}, notices...) })
	if code != 1 || len(got) != 2 || got[0] != guiNoBrowserMessage || got[1] != "上次有一筆燒錄沒有得到結果：A" {
		t.Errorf("serveWindow = %d, fail got %q", code, got)
	}
	f.assertAbortedInstallGone()
}

func TestBuildWithoutPackageHashesRefusesToInstall(t *testing.T) {
	f := newInstallFixture(t)
	prev := bundledNRFUtilSHA256
	bundledNRFUtilSHA256 = strings.Repeat("a", 64)
	t.Cleanup(func() { bundledNRFUtilSHA256 = prev })
	var log bytes.Buffer
	f.opts.log = &log
	result := ensureStationNRFUtil(context.Background(), f.opts)
	if result.ready || result.failure != nrfutilFailBuildIncomplete || result.message != nrfutilBuildIncompleteText {
		t.Fatalf("result = %+v", result)
	}
	if calls := readFakeLauncherCalls(t, f.calls); len(calls) != 0 {
		t.Errorf("nrfutil ran in an incomplete build: %+v", calls)
	}
	if !strings.Contains(log.String(), nrfutilBuildIncompleteText) {
		t.Errorf("log = %q", log.String())
	}
}
