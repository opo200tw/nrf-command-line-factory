//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeRelease is a release folder of its own: a copy of the app binary with a
// 3rd/ holding fake package files, so a production run installs with the fake
// launcher and never reaches the shared install directory or the network.
type fakeRelease struct {
	t        *testing.T
	binary   string
	third    string
	state    string
	config   string
	calls    string
	launcher fakeLauncherConfig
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

func newFakeRelease(t *testing.T) *fakeRelease {
	t.Helper()
	skipProcessTestIfShort(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &fakeRelease{
		t:      t,
		binary: filepath.Join(dir, "dist", "nrf-factory"),
		third:  filepath.Join(dir, "dist", "3rd"),
		state:  filepath.Join(dir, "state"),
		config: filepath.Join(dir, "launcher.json"),
		calls:  filepath.Join(dir, "calls.jsonl"),
	}
	copyExecutable(t, buildApp(t), r.binary)
	if err := os.MkdirAll(r.third, 0o755); err != nil {
		t.Fatal(err)
	}
	coreName, deviceName := nrfutilPackageNames(pinnedNRFUtilVersions())
	for name, content := range map[string]string{coreName: testedCoreVersion, deviceName: testedDeviceVersion} {
		if err := os.WriteFile(filepath.Join(r.third, name), []byte(content+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.setLauncher(fakeLauncherConfig{Answers: stationAnswers()})
	return r
}

func (r *fakeRelease) setLauncher(config fakeLauncherConfig) {
	r.t.Helper()
	config.Log = r.calls
	r.launcher = config
	writeFakeLauncherConfig(r.t, r.config, config)
}

// bundle places the fake launcher as the release's own 3rd/nrfutil.
func (r *fakeRelease) bundle() string {
	r.t.Helper()
	path := filepath.Join(r.third, nrfutilBinaryName())
	copyExecutable(r.t, buildFakeLauncher(r.t), path)
	return path
}

// standalone copies the fake launcher outside the release, for pinning.
func (r *fakeRelease) standalone() string {
	r.t.Helper()
	dir, err := filepath.EvalSymlinks(r.t.TempDir())
	if err != nil {
		r.t.Fatal(err)
	}
	path := filepath.Join(dir, nrfutilBinaryName())
	copyExecutable(r.t, buildFakeLauncher(r.t), path)
	return path
}

func (r *fakeRelease) home() string {
	return filepath.Join(r.state, nrfutilHomeDirName, pinnedNRFUtilVersions().dirName())
}

func (r *fakeRelease) marker() string {
	return r.home() + nrfutilReadySuffix
}

func (r *fakeRelease) env(extra ...string) []string {
	return append([]string{
		fakeLauncherConfigEnv + "=" + r.config,
		"NRF_FACTORY_STATE_DIR=" + r.state,
		"PATH=" + fakeJLinkPath(r.t),
		"TMPDIR=" + r.t.TempDir(),
	}, extra...)
}

func (r *fakeRelease) callsStartingWith(prefix string) int {
	r.t.Helper()
	count := 0
	for _, c := range readFakeLauncherCalls(r.t, r.calls) {
		if joined := strings.Join(c.Args, " "); joined == prefix || strings.HasPrefix(joined, prefix+" ") {
			count++
		}
	}
	return count
}

// assertEveryCallDedicated checks that every launcher run saw the dedicated
// home and a bootstrap path, whatever the parent process had set.
func (r *fakeRelease) assertEveryCallDedicated() {
	r.t.Helper()
	calls := readFakeLauncherCalls(r.t, r.calls)
	if len(calls) == 0 {
		r.t.Fatal("the fake launcher never ran")
	}
	for _, c := range calls {
		if c.Home != r.home() || !c.BootstrapSet || c.Bootstrap == "" {
			r.t.Errorf("call %q ran with home %q, bootstrap %q (set %v); want home %q and a bootstrap path", c.Args, c.Home, c.Bootstrap, c.BootstrapSet, r.home())
		}
	}
}

// readyState polls /api/state until the startup check and install have ended.
func (s servingApp) readyState(t *testing.T) snapshot {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		state := s.state(t)
		if state.ToolMessage != nrfutilCheckingText && state.ToolMessage != nrfutilInstallingText {
			return state
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %q after 20s", state.ToolMessage)
		}
	}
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

func (r *fakeRelease) assertNoLauncherLeft() {
	r.t.Helper()
	var pids []int
	for _, c := range readFakeLauncherCalls(r.t, r.calls) {
		pids = append(pids, c.Pid)
	}
	assertProcessesGone(r.t, pids)
}

func (r *fakeRelease) assertNoMarker() {
	r.t.Helper()
	if _, err := os.Stat(r.marker()); err == nil {
		r.t.Error("a completion marker was written by an aborted install")
	}
}

func interruptGroup(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(-pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
}
