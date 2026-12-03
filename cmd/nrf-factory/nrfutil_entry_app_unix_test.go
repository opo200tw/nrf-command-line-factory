//go:build !windows

package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// stationJLink puts a fake JLinkExe first on PATH and hides any installed one.
func stationJLink(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	writeScript(t, filepath.Join(dir, "JLinkExe"), "exit 0\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	prev := jLinkSearchGlobs
	jLinkSearchGlobs = nil
	t.Cleanup(func() { jLinkSearchGlobs = prev })
}

func TestEveryNRFUtilCallCarriesTheDedicatedEnvironment(t *testing.T) {
	f := newInstallFixture(t)
	answers := stationAnswers()
	answers["device"] = fakeLauncherAnswer{}
	f.setLauncher(fakeLauncherConfig{Answers: answers})
	result := ensureNRFUtilInstalled(context.Background(), f.opts)
	if !result.ready {
		t.Fatalf("install = %+v", result)
	}
	externalHome := filepath.Join(t.TempDir(), "shared-home")
	externalBootstrap := filepath.Join(t.TempDir(), "external.tar.gz")
	t.Setenv(fakeLauncherConfigEnv, f.config)
	t.Setenv("NRFUTIL_HOME", externalHome)
	t.Setenv("NRFUTIL_BOOTSTRAP_TARBALL_PATH", externalBootstrap)
	stationJLink(t)
	isolateTemp(t)
	launcher := f.opts.command

	status := preflightInstalled(launcher, result)
	if !status.ready {
		t.Fatalf("tool check after install = %+v", status)
	}
	if got := probeNRFUtilCore(result.env, launcher); got.coreVersion == "" {
		t.Errorf("-set-nrfutil verification = %+v", got)
	}
	if !runCheck(launcher, func(string) toolStatus { return status }, suggestedJLinkVersionWith(result.env), nrfutilRunner(result.env), "", io.Discard) {
		t.Error("-check failed with the installed fake launcher")
	}

	application := newApp(launcher, nil, true, "ready")
	application.env = result.env
	application.setToolStatus(status)
	application.handleDetect(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/detect", nil))
	application.handleFlash(httptest.NewRecorder(), flashRequest(t, "L", "app.hex", ":00000001FF\n"))
	_, _ = readChipBytes(context.Background(), application.run, launcher, "000000000123", 0x1000, 4)

	seen := map[string]bool{}
	for _, c := range readFakeLauncherCalls(t, f.calls) {
		if c.Home != result.home || !c.BootstrapSet || c.Bootstrap == "" || c.Bootstrap == externalBootstrap {
			t.Errorf("call %q ran with home %q and bootstrap %q; want %q and the flow's bootstrap path", c.Args, c.Home, c.Bootstrap, result.home)
		}
		key := c.Args[0]
		if len(c.Args) > 1 {
			key += " " + c.Args[1]
		}
		seen[key] = true
	}
	for _, kind := range []string{"--version", "device --version", "device list", "device device-info", "device program", "device read"} {
		if !seen[kind] {
			t.Errorf("no %q call was made, so its environment is unchecked; seen %v", kind, seen)
		}
	}
	if _, err := os.Stat(externalHome); err == nil {
		t.Error("the external NRFUTIL_HOME was written")
	}
}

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
	application.finishNRFUtilInstall(failed)
	assertRefused(t, application, nrfutilInstallFailedText)
	if calls := readFakeLauncherCalls(t, f.calls); len(calls) != 0 {
		t.Errorf("nrfutil ran without a ready install: %+v", calls)
	}
}

type installedApp struct {
	*app
	console *lockedBuffer
}

func startFixtureInstall(t *testing.T, f *installFixture) installedApp {
	t.Helper()
	t.Setenv(fakeLauncherConfigEnv, f.config)
	stationJLink(t)
	application := startupInstallApp(nrfutilChoice{command: f.opts.command, source: toolSourceBundled}, io.Discard)
	console := &lockedBuffer{}
	application.console = console
	opts := f.opts
	opts.log = installTraceWriter{application, console}
	application.startNRFUtilInstall(opts)
	return installedApp{application, console}
}

func (a installedApp) waitDone(t *testing.T) {
	t.Helper()
	a.mu.Lock()
	done := a.installDone
	a.mu.Unlock()
	waitFor(t, done, "the install flow to end")
}

func assertRefused(t *testing.T, a *app, want string) {
	t.Helper()
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		request *http.Request
	}{
		{"flash", a.handleFlash, flashRequest(t, "L", "app.hex", ":00000001FF\n")},
		{"detect", a.handleDetect, httptest.NewRequest(http.MethodPost, "/api/detect", nil)},
	} {
		recorder := httptest.NewRecorder()
		tc.handler(recorder, tc.request)
		if recorder.Code != http.StatusConflict || decodeAPIError(t, recorder) != want {
			t.Errorf("%s = %d %q, want 409 %q", tc.name, recorder.Code, recorder.Body.String(), want)
		}
	}
	if a.isBusy() {
		t.Error("a refused request left the app busy")
	}
}

func TestStartupInstallStateBlocksThenClears(t *testing.T) {
	f := newInstallFixture(t)
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	f.setLauncher(fakeLauncherConfig{
		Answers:     stationAnswers(),
		StartedFile: map[string]string{"install": started},
		WaitFile:    map[string]string{"install": release},
	})
	isolateTemp(t)

	pending := startupInstallApp(nrfutilChoice{command: f.opts.command, source: toolSourceBundled}, io.Discard)
	if state := pending.currentSnapshot(); !state.ToolBlocked || state.ToolReady || state.ToolMessage != nrfutilCheckingText {
		t.Fatalf("before the flow starts: state = %+v", state)
	}
	assertRefused(t, pending, nrfutilCheckingText)

	a := startFixtureInstall(t, f)
	waitForFile(t, started, 10*time.Second)
	if state := a.currentSnapshot(); !state.ToolBlocked || state.ToolReady || state.ToolMessage != nrfutilInstallingText {
		t.Fatalf("while installing: state = %+v", state)
	}
	assertRefused(t, a.app, nrfutilInstallingText)

	touch(t, release)
	a.waitDone(t)
	state := a.currentSnapshot()
	if state.ToolBlocked || !state.ToolReady || !strings.Contains(state.ToolMessage, testedCoreVersion) {
		t.Fatalf("after the install: state = %+v", state)
	}
	start := nrfutilInstallStartPrefix + pinnedNRFUtilVersions().label() + "（" + nrfutilReasonFirstInstall + "）"
	result := nrfutilInstallResultPrefix + "完成"
	if !slices.Contains(state.Notices, start) || !slices.Contains(state.Notices, result) {
		t.Errorf("notices = %q, want the start and result lines in the trace", state.Notices)
	}
	if !strings.Contains(a.console.String(), start+"\n") {
		t.Errorf("console = %q, want the start line", a.console.String())
	}
}

func TestStartupInstallFailureKeepsHandlersRefused(t *testing.T) {
	f := newInstallFixture(t)
	f.setLauncher(fakeLauncherConfig{Answers: stationAnswers(), Fail: map[string]bool{"install": true}})
	isolateTemp(t)
	a := startFixtureInstall(t, f)
	a.waitDone(t)
	state := a.currentSnapshot()
	if !state.ToolBlocked || state.ToolReady || state.ToolMessage != nrfutilInstallFailedText {
		t.Fatalf("state = %+v, want blocked with %q", state, nrfutilInstallFailedText)
	}
	assertRefused(t, a.app, nrfutilInstallFailedText)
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

func TestRunStopAbortsTheStartupInstallAtOnce(t *testing.T) {
	f := newInstallFixture(t)
	started := filepath.Join(t.TempDir(), "started")
	f.setLauncher(fakeLauncherConfig{
		Answers:     stationAnswers(),
		StartedFile: map[string]string{"install": started},
		Block:       map[string]bool{"install": true},
	})
	a := startFixtureInstall(t, f)
	waitForFile(t, started, 10*time.Second)

	begin := time.Now()
	r := startRunStop(t, a.app, nil, nil, time.Minute)
	r.send(t, os.Interrupt)
	r.finish(t, 0, "收到 "+os.Interrupt.String()+"，停止服務\n")
	if elapsed := time.Since(begin); elapsed > abortGrace {
		t.Errorf("stop took %v, want the install aborted within %v", elapsed, abortGrace)
	}
	if !strings.Contains(a.console.String(), nrfutilInstallResultPrefix+"已中止\n") {
		t.Errorf("console = %q, want the aborted result line", a.console.String())
	}
	if _, err := os.Stat(filepath.Join(f.root(), pinnedNRFUtilVersions().dirName()+nrfutilReadySuffix)); err == nil {
		t.Error("an aborted install wrote its completion marker")
	}
	var pids []int
	for _, c := range readFakeLauncherCalls(t, f.calls) {
		pids = append(pids, c.Pid)
	}
	assertProcessesGone(t, pids)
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
