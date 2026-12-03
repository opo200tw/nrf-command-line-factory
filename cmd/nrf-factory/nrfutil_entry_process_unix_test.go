//go:build !windows

package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (r *fakeRelease) gateInstall() (started, release string) {
	r.t.Helper()
	dir := r.t.TempDir()
	started, release = filepath.Join(dir, "started"), filepath.Join(dir, "release")
	config := r.launcher
	config.StartedFile = map[string]string{"install": started}
	config.WaitFile = map[string]string{"install": release}
	r.setLauncher(config)
	return started, release
}

func (r *fakeRelease) blockInstall() (started string) {
	r.t.Helper()
	started = filepath.Join(r.t.TempDir(), "started")
	config := r.launcher
	config.StartedFile = map[string]string{"install": started}
	config.Block = map[string]bool{"install": true}
	r.setLauncher(config)
	return started
}

func TestProductionStartupInstallsInTheBackground(t *testing.T) {
	release := newFakeRelease(t)
	release.bundle()
	started, gate := release.gateInstall()
	env := release.env(configDirEnv+"="+t.TempDir(), "NRFUTIL_HOME="+filepath.Join(t.TempDir(), "external"))

	app := serveBinary(t, release.binary, env, "-no-browser", "-addr", "127.0.0.1:0")
	waitForFile(t, started, 10*time.Second)
	state := app.state(t)
	if !state.ToolBlocked || state.ToolReady || state.ToolMessage != nrfutilInstallingText {
		t.Fatalf("while installing: state = %+v", state)
	}
	for _, path := range []string{"/api/flash", "/api/detect"} {
		if code, message := app.post(t, path); code != http.StatusConflict || message != nrfutilInstallingText {
			t.Errorf("POST %s = %d %q, want 409 %q", path, code, message, nrfutilInstallingText)
		}
	}

	touch(t, gate)
	state = app.readyState(t)
	if state.ToolBlocked || !state.ToolReady || state.ToolSource != toolSourceBundled {
		t.Fatalf("after the install: state = %+v", state)
	}
	if !slices.Contains(state.InstallTrace, traceLine{Level: "success", Message: nrfutilInstallResultPrefix + "完成"}) || len(state.Notices) != 0 {
		t.Errorf("installTrace = %+v, notices = %q; want the result line in the trace only", state.InstallTrace, state.Notices)
	}
	if !slices.Contains(state.ToolWarnings, ignoredNRFUtilHome) {
		t.Errorf("toolWarnings = %q, want %q", state.ToolWarnings, ignoredNRFUtilHome)
	}
	if !strings.Contains(app.stdout.String(), ignoredNRFUtilHome+"\n") {
		t.Errorf("console does not report the ignored NRFUTIL_HOME:\n%s", app.stdout.String())
	}
	release.assertEveryCallDedicated()
}

func TestProductionStartupInstallFailureShowsItsMessage(t *testing.T) {
	release := newFakeRelease(t)
	release.bundle()
	config := release.launcher
	config.Fail = map[string]bool{"install": true}
	release.setLauncher(config)

	app := serveBinary(t, release.binary, release.env(configDirEnv+"="+t.TempDir()), "-no-browser", "-addr", "127.0.0.1:0")
	state := app.readyState(t)
	if !state.ToolBlocked || state.ToolReady || state.ToolMessage != nrfutilInstallFailedText {
		t.Fatalf("state = %+v, want blocked with %q", state, nrfutilInstallFailedText)
	}
	for _, path := range []string{"/api/flash", "/api/detect"} {
		if code, message := app.post(t, path); code != http.StatusConflict || message != nrfutilInstallFailedText {
			t.Errorf("POST %s = %d %q, want 409 %q", path, code, message, nrfutilInstallFailedText)
		}
	}
	release.assertNoMarker()
}

func TestCtrlCDuringStartupInstallStopsAtOnce(t *testing.T) {
	release := newFakeRelease(t)
	release.bundle()
	started := release.blockInstall()
	env := release.env(configDirEnv + "=" + t.TempDir())
	app := serveBinary(t, release.binary, env, "-no-browser", "-addr", "127.0.0.1:0")
	waitForFile(t, started, 10*time.Second)

	begin := time.Now()
	interruptGroup(t, app.cmd.Process.Pid)
	exited := make(chan error, 1)
	go func() { exited <- app.cmd.Wait() }()
	select {
	case <-exited:
	case <-time.After(abortGrace):
		t.Fatalf("the app did not exit within %v of Ctrl+C during the install", abortGrace)
	}
	t.Logf("stopped %v after Ctrl+C", time.Since(begin))
	out := app.stdout.String()
	if !strings.Contains(out, nrfutilInstallResultPrefix+"已中止\n") || !strings.Contains(out, nrfutilInstallAbortedText+"\n") || strings.Contains(out, "等待完成後才停止") {
		t.Errorf("stdout:\n%s\nwant the aborted result line, the install-aborted message and no waiting line", out)
	}
	release.assertNoMarker()
	release.assertNoLauncherLeft()

	config := release.launcher
	config.Block, config.StartedFile = nil, nil
	release.setLauncher(config)
	_, result := runBinaryToExit(t, release.binary, env, 20*time.Second, "-check")
	got := <-result
	if got.code != 0 || !strings.Contains(got.stdout, "（"+nrfutilReasonIncomplete+"）") {
		t.Errorf("-check after the aborted install = %d; stdout:\n%s\nwant a pass that finishes the half install", got.code, got.stdout)
	}
}

func TestCtrlCDuringCommandLineInstallExitsOne(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(release *fakeRelease) []string
	}{
		{"-check", func(*fakeRelease) []string { return []string{"-check"} }},
		{"-set-nrfutil", func(r *fakeRelease) []string { return []string{"-set-nrfutil", r.standalone()} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := newFakeRelease(t)
			release.bundle()
			started := release.blockInstall()
			configDir := filepath.Join(t.TempDir(), "cfg")
			cmd, result := runBinaryToExit(t, release.binary, release.env(configDirEnv+"="+configDir), 30*time.Second, tc.args(release)...)
			waitForFile(t, started, 10*time.Second)

			begin := time.Now()
			interruptGroup(t, cmd.Process.Pid)
			got := <-result
			if elapsed := time.Since(begin); elapsed > abortGrace {
				t.Errorf("exited %v after Ctrl+C, want within %v", elapsed, abortGrace)
			}
			if got.code != 1 {
				t.Errorf("exit code = %d, want 1; stdout:\n%s\nstderr:\n%s", got.code, got.stdout, got.stderr)
			}
			if !strings.Contains(got.stdout+got.stderr, nrfutilInstallAbortedText) {
				t.Errorf("output does not say the install was aborted; stdout:\n%s\nstderr:\n%s", got.stdout, got.stderr)
			}
			release.assertNoMarker()
			release.assertNoLauncherLeft()
			if _, err := os.Stat(configDir); err == nil {
				t.Error("the station config was written")
			}
		})
	}
}

// A stop while the installed copy is still being checked has installed
// nothing, so the command line must not promise a reinstall.
func TestCtrlCDuringCommandLineCheckSaysCheckAborted(t *testing.T) {
	for _, tc := range []struct {
		name string
		args func(release *fakeRelease) []string
		want func(stdout, stderr string) bool
	}{
		{"-check", func(*fakeRelease) []string { return []string{"-check"} },
			func(stdout, _ string) bool { return strings.Contains(stdout, nrfutilCheckAbortedText+"\n") }},
		{"-set-nrfutil", func(r *fakeRelease) []string { return []string{"-set-nrfutil", r.standalone()} },
			func(_, stderr string) bool {
				return strings.HasPrefix(stderr, "未設定 nrfutil："+nrfutilCheckAbortedText+"\n")
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := newFakeRelease(t)
			release.bundle()
			env := release.env(configDirEnv + "=" + filepath.Join(t.TempDir(), "cfg"))
			_, first := runBinaryToExit(t, release.binary, env, 20*time.Second, "-check")
			if got := <-first; got.code != 0 {
				t.Fatalf("first -check = %d; stdout:\n%s", got.code, got.stdout)
			}
			started := filepath.Join(t.TempDir(), "started")
			config := release.launcher
			config.StartedFile = map[string]string{"version": started}
			config.Block = map[string]bool{"version": true}
			release.setLauncher(config)

			cmd, result := runBinaryToExit(t, release.binary, env, 30*time.Second, tc.args(release)...)
			waitForFile(t, started, 10*time.Second)
			interruptGroup(t, cmd.Process.Pid)
			got := <-result
			if got.code != 1 || !tc.want(got.stdout, got.stderr) || strings.Contains(got.stdout+got.stderr, nrfutilInstallAbortedText) {
				t.Errorf("exit code = %d; stdout:\n%s\nstderr:\n%s\nwant 1 and %q", got.code, got.stdout, got.stderr, nrfutilCheckAbortedText)
			}
			if _, err := os.Stat(release.marker()); err != nil {
				t.Errorf("the completion marker of the finished install is gone: %v", err)
			}
			release.assertNoLauncherLeft()
		})
	}
}

func TestCommandLineInstallFailure(t *testing.T) {
	release := newFakeRelease(t)
	release.bundle()
	config := release.launcher
	config.Fail = map[string]bool{"install": true}
	release.setLauncher(config)
	configDir := filepath.Join(t.TempDir(), "cfg")
	env := release.env(configDirEnv + "=" + configDir)

	_, result := runBinaryToExit(t, release.binary, env, 20*time.Second, "-check")
	got := <-result
	if got.code != 1 {
		t.Errorf("-check exit code = %d, want 1", got.code)
	}
	for _, line := range []string{
		"[INFO] " + nrfutilHomeLabel + release.home(),
		"[FAIL] nrfutil：" + nrfutilInstallFailedText,
		"[FAIL] nrfutil device：無法檢查（nrfutil 未就緒）",
	} {
		if !strings.Contains(got.stdout, line+"\n") {
			t.Errorf("-check stdout lacks %q:\n%s", line, got.stdout)
		}
	}

	_, result = runBinaryToExit(t, release.binary, env, 20*time.Second, "-set-nrfutil", release.standalone())
	got = <-result
	if got.code != 1 || !strings.HasPrefix(got.stderr, "未設定 nrfutil："+nrfutilInstallFailedText) {
		t.Errorf("-set-nrfutil = %d, stderr %q; want 1 and the install failure", got.code, got.stderr)
	}
	if _, err := os.Stat(configDir); err == nil {
		t.Error("the station config was written after a failed install")
	}
	release.assertNoMarker()
}
