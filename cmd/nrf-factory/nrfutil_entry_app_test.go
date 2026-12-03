package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// stationJLink puts a J-Link executable first on PATH and hides any installed
// one. It is a copy of the fake launcher, so it runs on every platform; the
// tests take the version from nrfutil and never need it to answer.
func stationJLink(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	name := "JLinkExe"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	copyExecutable(t, buildFakeLauncher(t), filepath.Join(dir, name))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	prev := jLinkSearchGlobs
	jLinkSearchGlobs = nil
	t.Cleanup(func() { jLinkSearchGlobs = prev })
}

func copyExecutable(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

// killLoggedLaunchers ends every fake launcher a failed test left running. They
// may sit in a process group of their own, so only their logged pids reach them.
func killLoggedLaunchers(t *testing.T, calls string) {
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		for _, c := range readFakeLauncherCalls(t, calls) {
			if p, err := os.FindProcess(c.Pid); err == nil {
				_ = p.Kill()
			}
		}
	})
}

func waitForFile(t *testing.T, path string, limit time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(limit); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s did not appear within %v", path, limit)
		}
	}
}

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// dedicatedEnvName spells the variable as Windows may store it, so the
// case-insensitive removal of the inherited value is exercised there.
func dedicatedEnvName(name string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(name[:1]) + strings.ToLower(name[1:])
	}
	return name
}

func TestEveryNRFUtilCallCarriesTheDedicatedEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name     string
		jsonOut  string
		preamble []string
	}{
		{name: "json"},
		{
			name:     "text fallback",
			jsonOut:  "{}\n",
			preamble: []string{"Detected SEGGER J-Link version: JLink_V9.24a"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInstallFixture(t)
			killLoggedLaunchers(t, f.calls)
			answers := stationAnswers()
			answers["device"] = fakeLauncherAnswer{}
			if tc.jsonOut != "" {
				answers["device --version --json"] = fakeLauncherAnswer{Output: tc.jsonOut}
			}
			f.setLauncher(fakeLauncherConfig{Answers: answers, Preamble: tc.preamble})
			result := ensureNRFUtilInstalled(context.Background(), f.opts)
			if !result.ready {
				t.Fatalf("install = %+v", result)
			}
			externalHome := filepath.Join(t.TempDir(), "shared-home")
			externalBootstrap := filepath.Join(t.TempDir(), "external.tar.gz")
			t.Setenv(fakeLauncherConfigEnv, f.config)
			t.Setenv(dedicatedEnvName("NRFUTIL_HOME"), externalHome)
			t.Setenv(dedicatedEnvName("NRFUTIL_BOOTSTRAP_TARBALL_PATH"), externalBootstrap)
			stationJLink(t)
			isolateTemp(t)
			launcher := f.opts.command

			status := preflightInstalled(context.Background(), launcher, result)
			if !status.ready || status.jLinkDetail != "V9.24a" {
				// The text fallback keeps going so the per-call environment
				// check below names the call that ran without it.
				report := t.Fatalf
				if tc.jsonOut != "" {
					report = t.Errorf
				}
				report("tool check after install = %+v", status)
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
		})
	}
}

type installedApp struct {
	*app
	console *lockedBuffer
}

func startFixtureInstall(t *testing.T, f *installFixture) installedApp {
	t.Helper()
	killLoggedLaunchers(t, f.calls)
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
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })
	f.setLauncher(fakeLauncherConfig{
		Answers:     stationAnswers(),
		StartedFile: map[string]string{"install": started},
		WaitFile:    map[string]string{"install": release},
	})
	isolateTemp(t)

	pending := startupInstallApp(nrfutilChoice{command: f.opts.command, source: toolSourceBundled}, io.Discard)
	if state := pending.currentSnapshot(); !state.ToolBlocked || state.ToolReady || !state.ToolPending || state.ToolMessage != nrfutilCheckingText {
		t.Fatalf("before the flow starts: state = %+v", state)
	}
	assertRefused(t, pending, nrfutilCheckingText)

	a := startFixtureInstall(t, f)
	waitForFile(t, started, 10*time.Second)
	if state := a.currentSnapshot(); !state.ToolBlocked || state.ToolReady || !state.ToolPending || state.ToolMessage != nrfutilInstallingText {
		t.Fatalf("while installing: state = %+v", state)
	}
	assertRefused(t, a.app, nrfutilInstallingText)

	touch(t, release)
	a.waitDone(t)
	state := a.currentSnapshot()
	if state.ToolBlocked || state.ToolPending || !state.ToolReady || !strings.Contains(state.ToolMessage, testedCoreVersion) {
		t.Fatalf("after the install: state = %+v", state)
	}
	start := nrfutilInstallStartPrefix + pinnedNRFUtilVersions().label() + "（" + nrfutilReasonFirstInstall + "）"
	result := nrfutilInstallResultPrefix + "完成"
	want := []traceLine{{Level: "info", Message: start}, {Level: "success", Message: result}}
	if !slices.Equal(state.InstallTrace, want) {
		t.Errorf("installTrace = %+v, want %+v", state.InstallTrace, want)
	}
	if len(state.Notices) != 0 {
		t.Errorf("notices = %q, want the install lines kept out of them", state.Notices)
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
	if !state.ToolBlocked || state.ToolReady || state.ToolPending || state.ToolMessage != nrfutilInstallFailedText {
		t.Fatalf("state = %+v, want blocked with %q", state, nrfutilInstallFailedText)
	}
	assertRefused(t, a.app, nrfutilInstallFailedText)
	if n := len(state.InstallTrace); n == 0 || state.InstallTrace[n-1].Level != "error" || !strings.HasPrefix(state.InstallTrace[n-1].Message, nrfutilInstallResultPrefix+"失敗") {
		t.Errorf("installTrace = %+v, want the failure result last as an error", state.InstallTrace)
	}
}

// With the context cancelled, the J-Link check after a ready install cannot
// read the version of a J-Link whose folder name carries none, and must not
// report that as a J-Link fault.
func TestCancelledJLinkCheckAfterInstallSaysCheckAborted(t *testing.T) {
	f := newInstallFixture(t)
	f.setLauncher(fakeLauncherConfig{Answers: stationAnswers()})
	result := f.mustInstall()
	t.Setenv(fakeLauncherConfigEnv, f.config)
	stationJLink(t)
	application := startupInstallApp(nrfutilChoice{command: f.opts.command, source: toolSourceBundled}, io.Discard)
	console, runLog := &lockedBuffer{}, &lockedBuffer{}
	application.console, application.runLog = console, runLog
	application.mu.Lock()
	probe, ready, message := application.toolProbe, application.toolReady, application.toolMessage
	application.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	application.finishNRFUtilInstall(ctx, result)

	application.mu.Lock()
	unchanged := reflect.DeepEqual(application.toolProbe, probe) && application.toolReady == ready && application.toolMessage == message
	application.mu.Unlock()
	if !unchanged {
		t.Errorf("the tool status changed after a cancelled J-Link check: %+v", application.currentSnapshot())
	}
	if state := application.currentSnapshot(); !state.ToolBlocked || state.ToolReady || state.ToolMessage != nrfutilCheckAbortedText {
		t.Errorf("state = %+v, want blocked with %q", state, nrfutilCheckAbortedText)
	}
	if strings.Contains(runLog.String(), "工具檢查：") {
		t.Errorf("run log = %q, want no tool check line", runLog.String())
	}
	if !strings.Contains(console.String(), nrfutilCheckAbortedText+"\n") {
		t.Errorf("console = %q, want the check-aborted line", console.String())
	}
}

// The install deadline bounds the check and install only; a J-Link check still
// running when it passes runs to the end. The J-Link call alone outlasts the
// deadline, so a slow install only makes the overlap larger.
func TestJLinkCheckAfterALongInstallRunsInFull(t *testing.T) {
	f := newInstallFixture(t)
	f.opts.deadline = 3 * time.Second
	f.setLauncher(fakeLauncherConfig{
		Answers: stationAnswers(),
		DelayMs: map[string]int{"install": 500, "other": 3200},
	})
	isolateTemp(t)
	a := startFixtureInstall(t, f)
	a.mu.Lock()
	done := a.installDone
	a.mu.Unlock()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("the install flow did not end")
	}
	state := a.currentSnapshot()
	a.mu.Lock()
	detail := a.toolProbe.jLinkDetail
	a.mu.Unlock()
	if state.ToolBlocked || !state.ToolReady || detail != "V9.24a" {
		t.Fatalf("state = %+v, J-Link detail %q; want ready with V9.24a", state, detail)
	}
	if n := len(state.InstallTrace); n == 0 || state.InstallTrace[n-1].Level != "success" {
		t.Errorf("installTrace = %+v, want a finished install", state.InstallTrace)
	}
}

// A stop while the installed copy is still being checked has installed
// nothing, so it must not promise a reinstall.
func TestStopDuringStartupCheckSaysCheckAborted(t *testing.T) {
	f := newInstallFixture(t)
	f.setLauncher(fakeLauncherConfig{Answers: stationAnswers()})
	f.mustInstall()
	started := filepath.Join(t.TempDir(), "started")
	f.setLauncher(fakeLauncherConfig{
		Answers:     stationAnswers(),
		StartedFile: map[string]string{"version": started},
		Block:       map[string]bool{"version": true},
	})
	isolateTemp(t)
	a := startFixtureInstall(t, f)
	waitForFile(t, started, 10*time.Second)
	if state := a.currentSnapshot(); !state.ToolPending || state.ToolMessage != nrfutilCheckingText {
		t.Fatalf("while checking: state = %+v", state)
	}

	a.abortNRFUtilInstall(abortGrace)
	state := a.currentSnapshot()
	if state.ToolMessage != nrfutilCheckAbortedText || state.ToolPending || !state.ToolBlocked {
		t.Errorf("state = %+v, want blocked with %q", state, nrfutilCheckAbortedText)
	}
	console := a.console.String()
	if !strings.Contains(console, nrfutilCheckAbortedText+"\n") || strings.Contains(console, nrfutilInstallAbortedText) || strings.Contains(console, nrfutilInstallStartPrefix) {
		t.Errorf("console = %q, want the check-aborted line and no install", console)
	}
	if _, err := os.Stat(f.marker()); err != nil {
		t.Errorf("the completion marker of the finished install is gone: %v", err)
	}
}
