package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type installFixture struct {
	t      *testing.T
	state  string
	third  string
	config string
	calls  string
	log    *lockedBuffer
	opts   nrfutilInstallOptions
}

func newInstallFixture(t *testing.T) *installFixture {
	t.Helper()
	if testing.Short() {
		t.Skip("builds and runs the fake launcher; skipped with -short")
	}
	launcher := buildFakeLauncher(t)
	dir := t.TempDir()
	f := &installFixture{
		t:      t,
		state:  filepath.Join(dir, "state"),
		third:  filepath.Join(dir, "3rd"),
		config: filepath.Join(dir, "launcher.json"),
		calls:  filepath.Join(dir, "calls.jsonl"),
		log:    &lockedBuffer{},
	}
	f.writePackages(pinnedNRFUtilVersions(), testedCoreVersion, testedDeviceVersion)
	f.setLauncher(fakeLauncherConfig{})
	state := f.state
	f.opts = nrfutilInstallOptions{
		command:        launcher,
		baseEnv:        append(os.Environ(), fakeLauncherConfigEnv+"="+f.config),
		stateDir:       func() (string, error) { return state, nil },
		packageDirs:    []string{f.third},
		versions:       pinnedNRFUtilVersions(),
		flashActive:    func() bool { return false },
		log:            f.log,
		deadline:       time.Minute,
		probeTimeout:   10 * time.Second,
		verifyTimeout:  10 * time.Second,
		lockPoll:       time.Millisecond,
		removeAll:      os.RemoveAll,
		removeAttempts: 3,
		removeDelay:    time.Millisecond,
		syncTree:       syncNRFUtilTree,
		syncWait:       200 * time.Millisecond,
		syncDelay:      time.Millisecond,
	}
	return f
}

func (f *installFixture) setLauncher(config fakeLauncherConfig) {
	f.t.Helper()
	config.Log = f.calls
	writeFakeLauncherConfig(f.t, f.config, config)
}

// writePackages names the files after v but fills them with the versions the
// fake launcher will install, so a package can carry a version it is not named for.
func (f *installFixture) writePackages(v nrfutilVersions, coreContent, deviceContent string) {
	f.t.Helper()
	if err := os.MkdirAll(f.third, 0o700); err != nil {
		f.t.Fatal(err)
	}
	coreName, deviceName := nrfutilPackageNames(v)
	for name, content := range map[string]string{coreName: coreContent, deviceName: deviceContent} {
		if err := os.WriteFile(filepath.Join(f.third, name), []byte(content+"\n"), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *installFixture) root() string { return filepath.Join(f.state, nrfutilHomeDirName) }

func (f *installFixture) home() string {
	return filepath.Join(f.root(), f.opts.versions.dirName())
}

func (f *installFixture) marker() string { return f.home() + nrfutilReadySuffix }

func (f *installFixture) run() nrfutilInstallResult {
	f.t.Helper()
	return ensureNRFUtilInstalled(context.Background(), f.opts)
}

func (f *installFixture) installs() int {
	f.t.Helper()
	count := 0
	for _, c := range readFakeLauncherCalls(f.t, f.calls) {
		if len(c.Args) > 0 && c.Args[0] == "install" {
			count++
		}
	}
	return count
}

func (f *installFixture) mustInstall() nrfutilInstallResult {
	f.t.Helper()
	result := f.run()
	if !result.ready || !result.installed {
		f.t.Fatalf("first install: %+v\nlog:\n%s", result, f.log.String())
	}
	return result
}

func (f *installFixture) resetCallsOnly() {
	f.t.Helper()
	if err := os.Remove(f.calls); err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal(err)
	}
}

func (f *installFixture) resetCalls() {
	f.t.Helper()
	f.resetCallsOnly()
	f.log = &lockedBuffer{}
	f.opts.log = f.log
}

func assertFailure(t *testing.T, result nrfutilInstallResult, failure nrfutilInstallFailure, message string) {
	t.Helper()
	if result.ready || result.failure != failure || result.message != message {
		t.Fatalf("result = %+v, want failure %d with message %q", result, failure, message)
	}
}

func assertNoMarker(t *testing.T, f *installFixture) {
	t.Helper()
	if pathExists(f.marker()) {
		t.Fatalf("completion marker %s exists", f.marker())
	}
}

func TestNRFUtilVersionDirAndPackageNamesFollowConstants(t *testing.T) {
	v := pinnedNRFUtilVersions()
	if v.core != testedCoreVersion || v.device != testedDeviceVersion {
		t.Fatalf("pinned versions = %+v", v)
	}
	if got := v.dirName(); got != "core-"+testedCoreVersion+"-device-"+testedDeviceVersion {
		t.Errorf("dirName = %q", got)
	}
	for _, tc := range []struct{ goos, goarch, want string }{
		{"windows", "amd64", "x86_64-pc-windows-msvc"},
		{"darwin", "arm64", "aarch64-apple-darwin"},
		{"linux", "amd64", "x86_64-unknown-linux-gnu"},
		{"freebsd", "riscv64", "riscv64-unknown-freebsd"},
	} {
		if got := nrfutilTargetTriple(tc.goos, tc.goarch); got != tc.want {
			t.Errorf("triple(%s, %s) = %q, want %q", tc.goos, tc.goarch, got, tc.want)
		}
	}
	core, device := nrfutilPackageNames(v)
	if !strings.HasPrefix(core, "nrfutil-") || !strings.HasSuffix(core, "-"+testedCoreVersion+".tar.gz") {
		t.Errorf("core package name = %q", core)
	}
	if !strings.HasPrefix(device, "nrfutil-device-") || !strings.HasSuffix(device, "-"+testedDeviceVersion+".tar.gz") {
		t.Errorf("device package name = %q", device)
	}
	mismatch := nrfutilVersionMismatchText(nrfutilVersions{core: "9.0.0", device: "2.19.4"}, v)
	want := "nRF Util 版本不符（core 9.0.0、device 2.19.4；應為 core " + testedCoreVersion + "、device " + testedDeviceVersion + "），請聯絡工程人員"
	if mismatch != want {
		t.Errorf("mismatch text = %q, want %q", mismatch, want)
	}
}

func TestClassifyNRFUtilVersion(t *testing.T) {
	exit1 := errors.New("exit status 1")
	for _, tc := range []struct {
		name    string
		run     nrfutilRun
		pattern *regexp.Regexp
		device  bool
		want    nrfutilVersionClass
		line    string
	}{
		{"first line is a notice", nrfutilRun{output: "A new version is available\nnrfutil 8.2.0 (c910332 2026-04-21)\ncommit-hash: x\n"}, coreVersionLine, false, nrfutilVersionMatch, "nrfutil 8.2.0 (c910332 2026-04-21)"},
		{"version line between notices", nrfutilRun{output: "notice\r\nnrfutil-device 2.19.4 (ae7891d 2026-06-30)\r\nnotice\r\n"}, deviceVersionLine, true, nrfutilVersionMatch, "nrfutil-device 2.19.4 (ae7891d 2026-06-30)"},
		{"newer version", nrfutilRun{output: "nrfutil 9.0.0 (abc 2026-11-01)\n"}, coreVersionLine, false, nrfutilVersionMismatch, "nrfutil 9.0.0 (abc 2026-11-01)"},
		{"pre-release suffix", nrfutilRun{output: "nrfutil 8.2.0-rc1 (abc 2026-04-01)\n"}, coreVersionLine, false, nrfutilVersionMismatch, "nrfutil 8.2.0-rc1 (abc 2026-04-01)"},
		{"longer last number", nrfutilRun{output: "nrfutil 8.2.01\n"}, coreVersionLine, false, nrfutilVersionMismatch, "nrfutil 8.2.01"},
		{"version at end of line", nrfutilRun{output: "nrfutil-device 2.19.4\n"}, deviceVersionLine, true, nrfutilVersionMatch, "nrfutil-device 2.19.4"},
		{"device missing after a notice line", nrfutilRun{output: "A new version of nRF Util is available\n  " + nrfutilDeviceMissingText + " See `nrfutil list`.\n", err: exit1, exitCode: 1}, deviceVersionLine, true, nrfutilDeviceMissing, ""},
		{"device missing text in the middle of a line", nrfutilRun{output: "Warning: " + nrfutilDeviceMissingText + "\n", err: exit1, exitCode: 1}, deviceVersionLine, true, nrfutilVersionCannotRun, ""},
		{"device missing after blank lines", nrfutilRun{output: "\r\n  \n" + nrfutilDeviceMissingText + " See `nrfutil list`.\n", err: exit1, exitCode: 1}, deviceVersionLine, true, nrfutilDeviceMissing, ""},
		{"empty output", nrfutilRun{}, coreVersionLine, false, nrfutilVersionCannotRun, ""},
		{"timeout", nrfutilRun{output: "nrfutil 8.2.0\n", err: context.DeadlineExceeded, ctxErr: context.DeadlineExceeded}, coreVersionLine, false, nrfutilVersionCannotRun, ""},
		{"device missing", nrfutilRun{output: nrfutilDeviceMissingText + "\nhint\n", err: exit1, exitCode: 1}, deviceVersionLine, true, nrfutilDeviceMissing, ""},
		{"device missing text on the core query", nrfutilRun{output: nrfutilDeviceMissingText + "\n", err: exit1, exitCode: 1}, coreVersionLine, false, nrfutilVersionCannotRun, ""},
		{"device missing text with exit 0", nrfutilRun{output: nrfutilDeviceMissingText + "\n"}, deviceVersionLine, true, nrfutilVersionCannotRun, ""},
		{"device missing text after a timeout", nrfutilRun{output: nrfutilDeviceMissingText + "\n", err: exit1, exitCode: 1, ctxErr: context.DeadlineExceeded}, deviceVersionLine, true, nrfutilVersionCannotRun, ""},
		{"other error", nrfutilRun{output: "Error: something else\n", err: exit1, exitCode: 1}, deviceVersionLine, true, nrfutilVersionCannotRun, ""},
		{"version printed with a failing exit", nrfutilRun{output: "nrfutil 8.2.0\n", err: exit1, exitCode: 1}, coreVersionLine, false, nrfutilVersionCannotRun, ""},
		{"start failure", nrfutilRun{err: os.ErrNotExist, exitCode: 0}, coreVersionLine, false, nrfutilVersionCannotRun, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := testedCoreVersion
			if tc.device {
				want = testedDeviceVersion
			}
			got := classifyNRFUtilVersion(tc.run, tc.pattern, want, tc.device)
			if got.class != tc.want || got.line != tc.line {
				t.Fatalf("got %+v, want class %d line %q", got, tc.want, tc.line)
			}
		})
	}
}

func TestReadyMarkerRoundTripAndMatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "core-1.0.0-device-2.0.0.ready")
	v := nrfutilVersions{core: "1.0.0", device: "2.0.0"}
	marker := nrfutilReadyMarker{Core: "1.0.0", Device: "2.0.0", CorePackageSHA256: "c", DevicePackageSHA256: "d"}
	if err := writeReadyMarker(path, marker); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("temporary file left behind: %v", entries)
	}
	got, err := readReadyMarker(path)
	if err != nil || got != marker {
		t.Fatalf("read = %+v, %v", got, err)
	}
	ok := func(sum string) nrfutilPackage { return nrfutilPackage{state: nrfutilPackageOK, sha256: sum} }
	for _, tc := range []struct {
		name     string
		versions nrfutilVersions
		packages nrfutilPackages
		want     bool
	}{
		{"same versions and hashes", v, nrfutilPackages{core: ok("c"), device: ok("d")}, true},
		{"packages missing compare versions only", v, nrfutilPackages{}, true},
		{"one package missing", v, nrfutilPackages{core: ok("c")}, true},
		{"core package changed", v, nrfutilPackages{core: ok("x"), device: ok("d")}, false},
		{"device package changed", v, nrfutilPackages{device: ok("x")}, false},
		{"other version", nrfutilVersions{core: "1.0.1", device: "2.0.0"}, nrfutilPackages{}, false},
	} {
		if got := marker.matches(tc.versions, tc.packages); got != tc.want {
			t.Errorf("%s: matches = %v, want %v", tc.name, got, tc.want)
		}
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readReadyMarker(path); err == nil {
		t.Error("truncated marker read without error")
	}
}

func TestFindNRFUtilPackages(t *testing.T) {
	v := pinnedNRFUtilVersions()
	coreName, deviceName := nrfutilPackageNames(v)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	write := func(dir, name, content string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	secondCore := write(second, coreName, "core")
	secondDevice := write(second, deviceName, "device")
	coreSum, _ := hashFile(secondCore)
	deviceSum, _ := hashFile(secondDevice)

	got := findNRFUtilPackages([]string{first, second}, v, coreSum, deviceSum)
	if !got.bothOK() || got.core.path != secondCore || got.device.path != secondDevice || got.core.sha256 != coreSum {
		t.Fatalf("hashed lookup = %+v", got)
	}
	got = findNRFUtilPackages([]string{first, second}, v, "", "")
	if !got.bothOK() || got.device.sha256 != deviceSum {
		t.Fatalf("development build lookup = %+v", got)
	}
	got = findNRFUtilPackages([]string{first, second}, v, coreSum, strings.Repeat("0", 64))
	if got.core.state != nrfutilPackageOK || got.device.state != nrfutilPackageRejected {
		t.Fatalf("one mismatched = %+v", got)
	}
	if paths := got.rejectedPaths(); len(paths) != 1 || paths[0] != secondDevice {
		t.Fatalf("rejected paths = %v", paths)
	}

	firstCore := write(first, coreName, "core")
	got = findNRFUtilPackages([]string{first, second}, v, "", "")
	if got.core.path != firstCore || got.core.state != nrfutilPackageOK || got.device.state != nrfutilPackageMissing || got.device.path != filepath.Join(first, deviceName) {
		t.Fatalf("first 3rd with only the core package = %+v", got)
	}
	if !got.anyMissing() || got.bothOK() {
		t.Fatalf("anyMissing/bothOK = %v/%v", got.anyMissing(), got.bothOK())
	}
	if got := findNRFUtilPackages([]string{filepath.Join(dir, "none")}, v, "", ""); got.core.state != nrfutilPackageMissing || got.device.state != nrfutilPackageMissing {
		t.Fatalf("no 3rd = %+v", got)
	}
	third := filepath.Join(dir, "c")
	if err := os.MkdirAll(filepath.Join(third, deviceName), 0o700); err != nil {
		t.Fatal(err)
	}
	write(third, coreName, "core")
	got = findNRFUtilPackages([]string{third}, v, "", "")
	if got.core.state != nrfutilPackageOK || got.device.state != nrfutilPackageMissing || len(got.rejectedPaths()) != 0 {
		t.Fatalf("device package that is a directory = %+v", got)
	}
}

func TestNRFUtilEnvironOverridesExternalValues(t *testing.T) {
	base := []string{"PATH=/bin", "NRFUTIL_HOME=/external/home", "NRFUTIL_BOOTSTRAP_TARBALL_PATH=/external/core.tar.gz", "OTHER=1"}
	got, err := nrfutilEnviron(base, nrfutilEnv{home: "/state/nrfutil-home/v", bootstrap: "/3rd/core.tar.gz"})
	want := []string{"PATH=/bin", "OTHER=1", "NRFUTIL_HOME=/state/nrfutil-home/v", "NRFUTIL_BOOTSTRAP_TARBALL_PATH=/3rd/core.tar.gz"}
	if err != nil || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("environ = %q, %v, want %q", got, err, want)
	}
}

func TestNRFUtilEnvironPassthroughKeepsBase(t *testing.T) {
	base := []string{"PATH=/bin", "NRFUTIL_HOME=/external/home", "NRFUTIL_BOOTSTRAP_TARBALL_PATH=/external/core.tar.gz"}
	got, err := nrfutilEnviron(base, passthroughNRFUtilEnv())
	if err != nil || strings.Join(got, "\n") != strings.Join(base, "\n") {
		t.Fatalf("passthrough environ = %q, %v, want the base unchanged", got, err)
	}
}

func TestNRFUtilEnvironRejectsUnsetValues(t *testing.T) {
	base := []string{"PATH=/bin"}
	for _, tc := range []struct {
		name string
		env  nrfutilEnv
	}{
		{"zero value", nrfutilEnv{}},
		{"home without bootstrap", nrfutilEnv{home: "/state/nrfutil-home/v"}},
		{"bootstrap without home", nrfutilEnv{bootstrap: "/3rd/core.tar.gz"}},
		{"passthrough with a home", nrfutilEnv{home: "/state/nrfutil-home/v", bootstrap: "/3rd/core.tar.gz", passthrough: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := nrfutilEnviron(base, tc.env); !errors.Is(err, errNRFUtilEnvInvalid) || got != nil {
				t.Fatalf("environ = %q, %v, want errNRFUtilEnvInvalid", got, err)
			}
			if cmd, err := nrfutilCommand(context.Background(), "nrfutil", base, tc.env, "--version"); !errors.Is(err, errNRFUtilEnvInvalid) || cmd != nil {
				t.Fatalf("command = %v, %v, want no command", cmd, err)
			}
			run := runNRFUtil(context.Background(), time.Second, "nrfutil", base, tc.env, "--version")
			if !errors.Is(run.err, errNRFUtilEnvInvalid) {
				t.Fatalf("run = %+v", run)
			}
		})
	}
}

func TestNRFUtilFailedResultEnvIsUnusable(t *testing.T) {
	f := newInstallFixture(t)
	f.opts.stateDir = func() (string, error) { return "", errors.New("no cache directory") }
	result := f.run()
	if _, err := nrfutilEnviron(os.Environ(), result.env); !errors.Is(err, errNRFUtilEnvInvalid) {
		t.Fatalf("failed result env %+v accepted: %v", result.env, err)
	}
	f.opts.stateDir = func() (string, error) { return f.state, nil }
	_, deviceName := nrfutilPackageNames(f.opts.versions)
	_ = os.Remove(filepath.Join(f.third, deviceName))
	result = f.run()
	if result.ready {
		t.Fatalf("result = %+v", result)
	}
	if _, err := nrfutilEnviron(os.Environ(), result.env); !errors.Is(err, errNRFUtilEnvInvalid) {
		t.Fatalf("failed result env %+v accepted: %v", result.env, err)
	}
}

func TestNewNRFUtilEnvNeverLeavesBootstrapEmpty(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "v")
	core := nrfutilPackage{path: filepath.Join(root, "core.tar.gz"), state: nrfutilPackageOK}
	env, err := newNRFUtilEnv(root, home, core)
	if err != nil || env.home != home || env.bootstrap != core.path {
		t.Fatalf("verified package env = %+v, %v", env, err)
	}
	absent := filepath.Join(root, nrfutilAbsentBootstrapName)
	if err := os.MkdirAll(filepath.Join(absent, "planted"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []nrfutilPackage{{}, {path: core.path, state: nrfutilPackageRejected}} {
		env, err := newNRFUtilEnv(root, home, pkg)
		if err != nil || env.home != home || env.bootstrap != absent {
			t.Fatalf("env without a verified package = %+v, %v", env, err)
		}
		if pathExists(absent) {
			t.Fatalf("%s still exists", absent)
		}
	}
}

func TestNRFUtilInstallFromEmptyStateDir(t *testing.T) {
	f := newInstallFixture(t)
	f.opts.baseEnv = append(f.opts.baseEnv, "NRFUTIL_HOME="+filepath.Join(t.TempDir(), "external"), "NRFUTIL_BOOTSTRAP_TARBALL_PATH="+filepath.Join(t.TempDir(), "external.tar.gz"))
	f.setLauncher(fakeLauncherConfig{Preamble: []string{"A new version of nRF Util is available"}})
	result := f.mustInstall()
	if result.home != f.home() || result.env.home != f.home() {
		t.Fatalf("home = %q / env %+v, want %q", result.home, result.env, f.home())
	}
	coreName, _ := nrfutilPackageNames(f.opts.versions)
	if result.env.bootstrap != filepath.Join(f.third, coreName) {
		t.Fatalf("bootstrap = %q", result.env.bootstrap)
	}
	if !strings.HasPrefix(result.coreVersion, "nrfutil "+testedCoreVersion) || !strings.HasPrefix(result.deviceVersion, "nrfutil-device "+testedDeviceVersion) {
		t.Fatalf("versions = %q / %q", result.coreVersion, result.deviceVersion)
	}
	calls := readFakeLauncherCalls(t, f.calls)
	var steps []string
	for _, c := range calls {
		steps = append(steps, strings.Join(c.Args, " "))
		if c.Home != f.home() || !c.BootstrapSet || c.Bootstrap != result.env.bootstrap {
			t.Errorf("call %q ran with home %q bootstrap %q (set %v)", c.Args, c.Home, c.Bootstrap, c.BootstrapSet)
		}
	}
	_, deviceName := nrfutilPackageNames(f.opts.versions)
	wantSteps := []string{"--version", "install --tarball " + filepath.Join(f.third, deviceName), "--version", "device --version"}
	if strings.Join(steps, "|") != strings.Join(wantSteps, "|") {
		t.Fatalf("steps = %q, want %q", steps, wantSteps)
	}
	marker, err := readReadyMarker(f.marker())
	if err != nil || !marker.versionsMatch(f.opts.versions) || marker.CorePackageSHA256 == "" || marker.DevicePackageSHA256 == "" {
		t.Fatalf("marker = %+v, %v", marker, err)
	}
	log := f.log.String()
	want := nrfutilInstallStartPrefix + f.opts.versions.label() + "（" + nrfutilReasonFirstInstall + "）"
	if !strings.Contains(log, want) || !strings.Contains(log, nrfutilInstallResultPrefix+"完成") {
		t.Fatalf("log = %q, want start %q and result lines", log, want)
	}
}

func TestNRFUtilInstallAlreadyInstalledDoesNotReinstall(t *testing.T) {
	f := newInstallFixture(t)
	f.mustInstall()
	f.resetCalls()
	result := f.run()
	if !result.ready || result.installed {
		t.Fatalf("second run = %+v", result)
	}
	if n := f.installs(); n != 0 {
		t.Fatalf("installs = %d, want 0", n)
	}
	if log := f.log.String(); strings.Contains(log, nrfutilInstallStartPrefix) || strings.Contains(log, nrfutilInstallResultPrefix) {
		t.Fatalf("confirm-only run wrote install lines: %q", log)
	}
	if len(readFakeLauncherCalls(t, f.calls)) != 2 {
		t.Fatalf("confirm ran %d nrfutil calls, want the two version queries", len(readFakeLauncherCalls(t, f.calls)))
	}
}

func TestNRFUtilInstallSignalsInstallStartOnce(t *testing.T) {
	f := newInstallFixture(t)
	starts := 0
	f.opts.onInstallStart = func() {
		starts++
		if !strings.Contains(f.log.String(), nrfutilInstallStartPrefix) {
			t.Error("onInstallStart ran before the start line was written")
		}
		if n := len(readFakeLauncherCalls(t, f.calls)); n != 0 {
			t.Errorf("onInstallStart ran after %d nrfutil calls, want before the install steps", n)
		}
	}
	f.mustInstall()
	if starts != 1 {
		t.Fatalf("onInstallStart ran %d times during install, want 1", starts)
	}
	f.resetCalls()
	if result := f.run(); !result.ready || result.installed {
		t.Fatalf("confirm = %+v", result)
	}
	if starts != 1 {
		t.Fatalf("onInstallStart ran during a confirm-only start")
	}
	f.opts.flashActive = func() bool { return true }
	if err := os.Remove(f.marker()); err != nil {
		t.Fatal(err)
	}
	if result := f.run(); result.failure != nrfutilFailFlashActive || starts != 1 {
		t.Fatalf("blocked before install: result %+v, starts %d", result, starts)
	}
}

func TestNRFUtilInstallResultsCarryHome(t *testing.T) {
	f := newInstallFixture(t)
	check := func(name string, result nrfutilInstallResult) {
		t.Helper()
		if result.home != f.home() {
			t.Errorf("%s: home = %q, want %q (result %+v)", name, result.home, f.home(), result)
		}
	}
	_, deviceName := nrfutilPackageNames(f.opts.versions)
	device := filepath.Join(f.third, deviceName)
	if err := os.Rename(device, device+".away"); err != nil {
		t.Fatal(err)
	}
	check("package missing", f.run())
	if err := os.Rename(device+".away", device); err != nil {
		t.Fatal(err)
	}
	f.opts.devicePackageSHA256 = strings.Repeat("0", 64)
	check("package replaced", f.run())
	f.opts.devicePackageSHA256 = ""

	lock := holdNRFUtilLock(t, f.root())
	deadline := f.opts.deadline
	f.opts.deadline = 50 * time.Millisecond
	check("lock timeout", f.run())
	ctx, cancel := context.WithCancel(context.Background())
	f.opts.onWait = cancel
	aborted := ensureNRFUtilInstalled(ctx, f.opts)
	if aborted.failure != nrfutilFailAborted {
		t.Fatalf("aborted = %+v", aborted)
	}
	check("aborted", aborted)
	f.opts.onWait = nil
	f.opts.deadline = deadline
	unlockNRFUtilHome(lock)

	f.setLauncher(fakeLauncherConfig{Fail: map[string]bool{"install": true}})
	check("install failed", f.run())
	f.setLauncher(fakeLauncherConfig{})
	check("installed", f.mustInstall())
	check("confirmed", f.run())
	f.setLauncher(fakeLauncherConfig{Fail: map[string]bool{"version": true}})
	check("cannot run", f.run())
	f.setLauncher(fakeLauncherConfig{})

	f.opts.stateDir = func() (string, error) { return "", errors.New("no cache directory") }
	if result := f.run(); result.home != "" {
		t.Fatalf("state dir unavailable: home = %q, want empty", result.home)
	}
}

func TestNRFUtilInstallStateDirUnavailable(t *testing.T) {
	f := newInstallFixture(t)
	f.opts.stateDir = func() (string, error) { return "", errors.New("no cache directory") }
	result := f.run()
	assertFailure(t, result, nrfutilFailStateDir, nrfutilStateDirUnavailableText+"no cache directory")
}

func TestNRFUtilInstallPackagesMissing(t *testing.T) {
	for _, keep := range []string{"none", "core only"} {
		t.Run(keep, func(t *testing.T) {
			f := newInstallFixture(t)
			coreName, deviceName := nrfutilPackageNames(f.opts.versions)
			_ = os.Remove(filepath.Join(f.third, deviceName))
			if keep == "none" {
				_ = os.Remove(filepath.Join(f.third, coreName))
			}
			result := f.run()
			assertFailure(t, result, nrfutilFailPackageMissing, nrfutilPackageMissingText)
			if len(readFakeLauncherCalls(t, f.calls)) != 0 {
				t.Fatal("nrfutil ran without packages")
			}
		})
	}
}

func TestNRFUtilInstallReadyWithoutPackagesWhenInstalled(t *testing.T) {
	f := newInstallFixture(t)
	f.mustInstall()
	if err := os.RemoveAll(f.third); err != nil {
		t.Fatal(err)
	}
	f.resetCalls()
	result := f.run()
	if !result.ready || result.installed {
		t.Fatalf("result = %+v", result)
	}
	absent := filepath.Join(f.root(), nrfutilAbsentBootstrapName)
	if result.env.bootstrap != absent || pathExists(absent) {
		t.Fatalf("bootstrap = %q (exists %v), want the never-created %q", result.env.bootstrap, pathExists(absent), absent)
	}
	if !strings.Contains(f.log.String(), "找不到內附的 nRF Util 套件檔") {
		t.Fatalf("log = %q", f.log.String())
	}
	if err := os.Remove(filepath.Join(f.home(), "bin", "core-version")); err != nil {
		t.Fatal(err)
	}
	run := runNRFUtil(context.Background(), 10*time.Second, f.opts.command, f.opts.baseEnv, result.env, "--version")
	if run.err == nil || !strings.Contains(run.output, "Failed to extract bootstrap tarball") {
		t.Fatalf("launcher without core = %+v, want the bootstrap failure", run)
	}
}

func TestNRFUtilInstallRejectsReplacedPackage(t *testing.T) {
	for _, installed := range []bool{false, true} {
		t.Run(map[bool]string{false: "not installed", true: "installed"}[installed], func(t *testing.T) {
			f := newInstallFixture(t)
			if installed {
				f.mustInstall()
				f.resetCalls()
			}
			coreName, deviceName := nrfutilPackageNames(f.opts.versions)
			f.opts.corePackageSHA256, _ = hashFile(filepath.Join(f.third, coreName))
			f.opts.devicePackageSHA256 = strings.Repeat("0", 64)
			result := f.run()
			assertFailure(t, result, nrfutilFailPackageReplaced, nrfutilPackageReplacedText)
			device := filepath.Join(f.third, deviceName)
			if len(result.rejectedPaths) != 1 || result.rejectedPaths[0] != device {
				t.Fatalf("rejected = %v", result.rejectedPaths)
			}
			if !strings.Contains(f.log.String(), nrfutilPackageRejectedPrefix+device) {
				t.Fatalf("log = %q", f.log.String())
			}
			if len(readFakeLauncherCalls(t, f.calls)) != 0 {
				t.Fatal("nrfutil ran with a replaced package")
			}
		})
	}
}

func TestNRFUtilInstallVerifiesHashesWhenGiven(t *testing.T) {
	f := newInstallFixture(t)
	coreName, deviceName := nrfutilPackageNames(f.opts.versions)
	f.opts.corePackageSHA256, _ = hashFile(filepath.Join(f.third, coreName))
	f.opts.devicePackageSHA256, _ = hashFile(filepath.Join(f.third, deviceName))
	f.mustInstall()
}

func TestNRFUtilInstallBlocksWhileFlashActive(t *testing.T) {
	f := newInstallFixture(t)
	f.opts.flashActive = func() bool { return true }
	f.mustInstall()

	if err := os.Remove(f.marker()); err != nil {
		t.Fatal(err)
	}
	f.resetCalls()
	result := f.run()
	assertFailure(t, result, nrfutilFailFlashActive, nrfutilFlashActiveText)
	if !pathExists(filepath.Join(f.home(), "bin", "core-version")) {
		t.Fatal("version directory was touched")
	}
	if len(readFakeLauncherCalls(t, f.calls)) != 0 || strings.Contains(f.log.String(), nrfutilInstallStartPrefix) {
		t.Fatal("install started while a flash was active")
	}
}

func TestNRFUtilInstallDirectoryInUse(t *testing.T) {
	f := newInstallFixture(t)
	f.mustInstall()
	if err := os.Remove(f.marker()); err != nil {
		t.Fatal(err)
	}
	f.resetCalls()
	attempts := 0
	f.opts.removeAll = func(path string) error {
		if path == f.home() {
			attempts++
			return errors.New("file in use")
		}
		return os.RemoveAll(path)
	}
	result := f.run()
	assertFailure(t, result, nrfutilFailDirInUse, nrfutilDirInUseText)
	if attempts != f.opts.removeAttempts {
		t.Fatalf("remove attempts = %d, want %d", attempts, f.opts.removeAttempts)
	}
	if !strings.Contains(f.log.String(), nrfutilInstallResultPrefix+"失敗："+nrfutilDirInUseText) {
		t.Fatalf("log = %q", f.log.String())
	}
	f.opts.removeAll = os.RemoveAll
	f.resetCalls()
	if result := f.run(); !result.ready || !result.installed {
		t.Fatalf("next start = %+v", result)
	}
}

func TestNRFUtilInstallConfirmCannotRunLeavesDirectory(t *testing.T) {
	for _, mode := range []string{"fails", "times out", "no version line"} {
		t.Run(mode, func(t *testing.T) {
			f := newInstallFixture(t)
			f.mustInstall()
			before, _ := os.ReadFile(f.marker())
			f.resetCalls()
			switch mode {
			case "fails":
				f.setLauncher(fakeLauncherConfig{Fail: map[string]bool{"device-version": true}})
			case "times out":
				f.opts.probeTimeout = 200 * time.Millisecond
				f.setLauncher(fakeLauncherConfig{Block: map[string]bool{"version": true}})
			case "no version line":
				if err := os.WriteFile(filepath.Join(f.home(), "bin", "core-version"), []byte("garbled\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			result := f.run()
			assertFailure(t, result, nrfutilFailCannotRun, nrfutilCannotRunText)
			after, err := os.ReadFile(f.marker())
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("marker changed: %v", err)
			}
			if f.installs() != 0 || strings.Contains(f.log.String(), nrfutilInstallStartPrefix) {
				t.Fatal("cannot-run reinstalled")
			}
		})
	}
}

func TestNRFUtilInstallStepFailures(t *testing.T) {
	for _, step := range []string{"bootstrap", "install"} {
		t.Run(step, func(t *testing.T) {
			f := newInstallFixture(t)
			f.setLauncher(fakeLauncherConfig{Fail: map[string]bool{step: true}})
			result := f.run()
			assertFailure(t, result, nrfutilFailInstall, nrfutilInstallFailedText)
			assertNoMarker(t, f)
			log := f.log.String()
			if !strings.Contains(log, "fake launcher: "+step+" failed") || !strings.Contains(log, nrfutilInstallResultPrefix+"失敗："+nrfutilInstallFailedText) {
				t.Fatalf("log = %q", log)
			}
			f.setLauncher(fakeLauncherConfig{})
			f.resetCalls()
			if result := f.run(); !result.ready || !result.installed {
				t.Fatalf("next start = %+v", result)
			}
		})
	}
}

func TestNRFUtilInstallDeadline(t *testing.T) {
	f := newInstallFixture(t)
	f.opts.deadline = 500 * time.Millisecond
	f.setLauncher(fakeLauncherConfig{Block: map[string]bool{"install": true}})
	start := time.Now()
	result := f.run()
	if elapsed := time.Since(start); elapsed > 30*time.Second {
		t.Fatalf("took %v", elapsed)
	}
	assertFailure(t, result, nrfutilFailInstall, nrfutilInstallFailedText)
	assertNoMarker(t, f)
	if !strings.Contains(f.log.String(), nrfutilInstallResultPrefix+"逾時") {
		t.Fatalf("log = %q", f.log.String())
	}
}

func TestNRFUtilInstallVerifyVersionMismatch(t *testing.T) {
	f := newInstallFixture(t)
	f.writePackages(f.opts.versions, "9.0.0", testedDeviceVersion)
	result := f.run()
	assertFailure(t, result, nrfutilFailVersionMismatch, nrfutilVersionMismatchText(nrfutilVersions{core: "9.0.0", device: testedDeviceVersion}, f.opts.versions))
	if !result.versionMismatch() {
		t.Fatal("versionMismatch() = false")
	}
	assertNoMarker(t, f)
	if f.installs() != 1 {
		t.Fatalf("installs = %d, want exactly one per start", f.installs())
	}
}

func TestNRFUtilInstallVerifyCannotRun(t *testing.T) {
	for _, mode := range []string{"fails", "times out"} {
		t.Run(mode, func(t *testing.T) {
			f := newInstallFixture(t)
			if mode == "fails" {
				f.setLauncher(fakeLauncherConfig{Fail: map[string]bool{"device-version": true}})
			} else {
				f.opts.verifyTimeout = 200 * time.Millisecond
				f.setLauncher(fakeLauncherConfig{Block: map[string]bool{"device-version": true}})
			}
			result := f.run()
			assertFailure(t, result, nrfutilFailCannotRun, nrfutilCannotRunText)
			assertNoMarker(t, f)
		})
	}
}

func TestNRFUtilInstallMarkerWriteFailure(t *testing.T) {
	f := newInstallFixture(t)
	f.setLauncher(fakeLauncherConfig{MakeDirs: map[string]string{"install": f.marker()}})
	result := f.run()
	assertFailure(t, result, nrfutilFailInstall, nrfutilInstallFailedText)
	if !strings.Contains(f.log.String(), "無法寫入完成標記") {
		t.Fatalf("log = %q", f.log.String())
	}
	f.setLauncher(fakeLauncherConfig{})
	f.resetCalls()
	if result := f.run(); !result.ready || !result.installed {
		t.Fatalf("next start = %+v", result)
	}
}

func TestSyncNRFUtilTree(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	readOnly := filepath.Join(bin, "nrfutil")
	if err := os.WriteFile(readOnly, []byte("x"), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o700) })
	if err := os.WriteFile(filepath.Join(bin, "nrfutil-device"), []byte("y"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syncNRFUtilTree(root); err != nil {
		t.Fatalf("sync = %v", err)
	}
	info, err := os.Stat(readOnly)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o200 != 0 {
		t.Fatalf("mode after sync = %v, want the file still read-only", info.Mode())
	}
	if err := syncNRFUtilTree(filepath.Join(root, "missing")); err == nil {
		t.Fatal("sync of a missing directory succeeded")
	}
}

func TestNRFUtilInstallSyncFailureWritesNoMarker(t *testing.T) {
	f := newInstallFixture(t)
	synced := ""
	f.opts.syncTree = func(dir string) error {
		synced = dir
		if !pathExists(filepath.Join(dir, "bin", "device-version")) {
			t.Error("sync ran before the install steps finished")
		}
		return errors.New("disk full")
	}
	result := f.run()
	assertFailure(t, result, nrfutilFailInstall, nrfutilInstallFailedText)
	assertNoMarker(t, f)
	if synced != f.home() {
		t.Fatalf("synced %q, want %q", synced, f.home())
	}
	if !strings.Contains(f.log.String(), "disk full") {
		t.Fatalf("log = %q", f.log.String())
	}
}

func TestNRFUtilInstallCanceledBeforeMarkerWritesNone(t *testing.T) {
	f := newInstallFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.opts.syncTree = func(string) error {
		cancel()
		return nil
	}
	result := ensureNRFUtilInstalled(ctx, f.opts)
	assertFailure(t, result, nrfutilFailAborted, nrfutilInstallAbortedText)
	assertNoMarker(t, f)
	if !strings.Contains(f.log.String(), nrfutilInstallResultPrefix+"已中止") {
		t.Fatalf("log = %q", f.log.String())
	}
}

func TestNRFUtilInstallSyncRetriesUntilFileIsReleased(t *testing.T) {
	f := newInstallFixture(t)
	f.opts.syncWait = time.Minute
	const failures = 3
	calls := 0
	f.opts.syncTree = func(dir string) error {
		calls++
		if calls <= failures {
			return errors.New("being used by another process")
		}
		return syncNRFUtilTree(dir)
	}
	result := f.run()
	if !result.ready || !result.installed {
		t.Fatalf("result = %+v\nlog:\n%s", result, f.log.String())
	}
	if !pathExists(f.marker()) {
		t.Fatalf("completion marker %s missing", f.marker())
	}
	if calls != failures+1 {
		t.Fatalf("sync calls = %d, want %d", calls, failures+1)
	}
	log := f.log.String()
	success := fmt.Sprintf("磁碟同步在第 %d 次嘗試成功", failures+1)
	if strings.Count(log, success) != 1 || strings.Count(log, "磁碟同步在第") != 1 || !strings.Contains(log, "；最後一次被擋：being used by another process") || strings.Contains(log, "無法把") {
		t.Fatalf("log = %q", log)
	}
	for _, line := range strings.Split(log, "\n") {
		if strings.Contains(line, success) {
			if _, ok := installTraceLevel(line); ok {
				t.Fatalf("sync line reaches the page trace: %q", line)
			}
		}
	}
}

func TestNRFUtilInstallSyncFirstTrySuccessLogsNoSyncLine(t *testing.T) {
	f := newInstallFixture(t)
	calls := 0
	f.opts.syncTree = func(dir string) error {
		calls++
		return syncNRFUtilTree(dir)
	}
	result := f.run()
	if !result.ready || !result.installed {
		t.Fatalf("result = %+v\nlog:\n%s", result, f.log.String())
	}
	if calls != 1 {
		t.Fatalf("sync calls = %d, want 1", calls)
	}
	log := f.log.String()
	if strings.Contains(log, "磁碟同步") || strings.Contains(log, "同步到磁碟") {
		t.Fatalf("log = %q", log)
	}
}

func TestNRFUtilInstallSyncGivesUpAfterWait(t *testing.T) {
	f := newInstallFixture(t)
	calls := 0
	f.opts.syncTree = func(string) error {
		calls++
		return fmt.Errorf("being used by another process (attempt %d)", calls)
	}
	result := f.run()
	assertFailure(t, result, nrfutilFailInstall, nrfutilInstallFailedText)
	assertNoMarker(t, f)
	if calls <= 1 {
		t.Fatalf("sync calls = %d, want more than 1", calls)
	}
	log := f.log.String()
	if !strings.Contains(log, fmt.Sprintf("(attempt %d)", calls)) || strings.Count(log, "同步到磁碟") != 1 || !strings.Contains(log, fmt.Sprintf("（嘗試 %d 次，共", calls)) || !strings.Contains(log, nrfutilInstallResultPrefix+"失敗") || strings.Contains(log, "已中止") {
		t.Fatalf("log = %q", log)
	}
}

func TestNRFUtilInstallCanceledWhileWaitingToSyncWritesNone(t *testing.T) {
	f := newInstallFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.opts.syncDelay = time.Hour
	calls := 0
	f.opts.syncTree = func(string) error {
		calls++
		cancel()
		return errors.New("being used by another process")
	}
	result := ensureNRFUtilInstalled(ctx, f.opts)
	assertFailure(t, result, nrfutilFailAborted, nrfutilInstallAbortedText)
	assertNoMarker(t, f)
	if calls != 1 {
		t.Fatalf("sync calls = %d, want 1", calls)
	}
	if !strings.Contains(f.log.String(), nrfutilInstallResultPrefix+"已中止") {
		t.Fatalf("log = %q", f.log.String())
	}
}

func TestNRFUtilInstallReinstallsWhenDeviceMissingFollowsNotices(t *testing.T) {
	f := newInstallFixture(t)
	f.mustInstall()
	if err := os.Remove(filepath.Join(f.home(), "bin", "device-version")); err != nil {
		t.Fatal(err)
	}
	f.setLauncher(fakeLauncherConfig{Preamble: []string{"A new version of nRF Util is available", "Run nrfutil self-upgrade to update"}})
	f.resetCalls()
	result := f.run()
	if !result.ready || !result.installed || f.installs() != 1 {
		t.Fatalf("result = %+v, installs %d\nlog:\n%s", result, f.installs(), f.log.String())
	}
	if !strings.Contains(f.log.String(), "（"+nrfutilReasonDamaged+"）") {
		t.Fatalf("log = %q", f.log.String())
	}
}

func TestNRFUtilInstallVerifyDeviceMissingIsInstallFailure(t *testing.T) {
	f := newInstallFixture(t)
	f.setLauncher(fakeLauncherConfig{SkipInstall: true})
	result := f.run()
	assertFailure(t, result, nrfutilFailInstall, nrfutilInstallFailedText)
	assertNoMarker(t, f)
}

func TestNRFUtilInstallVerifyNoVersionLine(t *testing.T) {
	f := newInstallFixture(t)
	f.writePackages(f.opts.versions, "garbled", testedDeviceVersion)
	result := f.run()
	assertFailure(t, result, nrfutilFailCannotRun, nrfutilCannotRunText)
	assertNoMarker(t, f)
}

func TestNRFUtilInstallVerifyDeviceOnlyMismatch(t *testing.T) {
	f := newInstallFixture(t)
	f.writePackages(f.opts.versions, testedCoreVersion, "2.19.3")
	result := f.run()
	assertFailure(t, result, nrfutilFailVersionMismatch, nrfutilVersionMismatchText(nrfutilVersions{core: testedCoreVersion, device: "2.19.3"}, f.opts.versions))
	assertNoMarker(t, f)
}

func TestNRFUtilInstallReinstallPathsBlockedWhileFlashActive(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(f *installFixture)
	}{
		{"version mismatch", func(f *installFixture) {
			_ = os.WriteFile(filepath.Join(f.home(), "bin", "core-version"), []byte("9.0.0\n"), 0o600)
		}},
		{"package changed", func(f *installFixture) {
			f.writePackages(f.opts.versions, testedCoreVersion+"\n# rebuilt", testedDeviceVersion)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInstallFixture(t)
			f.mustInstall()
			tc.damage(f)
			before, _ := os.ReadFile(filepath.Join(f.home(), "bin", "core-version"))
			marker, _ := os.ReadFile(f.marker())
			f.opts.flashActive = func() bool { return true }
			f.resetCalls()
			result := f.run()
			assertFailure(t, result, nrfutilFailFlashActive, nrfutilFlashActiveText)
			after, _ := os.ReadFile(filepath.Join(f.home(), "bin", "core-version"))
			markerAfter, _ := os.ReadFile(f.marker())
			if !bytes.Equal(before, after) || !bytes.Equal(marker, markerAfter) {
				t.Fatal("version directory or marker changed while a flash was active")
			}
			if f.installs() != 0 || strings.Contains(f.log.String(), nrfutilInstallStartPrefix) {
				t.Fatal("install started while a flash was active")
			}
		})
	}
}

func TestNRFUtilInstallPackageIsDirectory(t *testing.T) {
	f := newInstallFixture(t)
	_, deviceName := nrfutilPackageNames(f.opts.versions)
	device := filepath.Join(f.third, deviceName)
	if err := os.Remove(device); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(device, 0o700); err != nil {
		t.Fatal(err)
	}
	result := f.run()
	assertFailure(t, result, nrfutilFailPackageMissing, nrfutilPackageMissingText)
}

func TestNRFUtilInstallAbortsOnCancel(t *testing.T) {
	f := newInstallFixture(t)
	started := filepath.Join(t.TempDir(), "install-started")
	f.setLauncher(fakeLauncherConfig{Block: map[string]bool{"install": true}, StartedFile: map[string]string{"install": started}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan nrfutilInstallResult, 1)
	go func() { done <- ensureNRFUtilInstalled(ctx, f.opts) }()
	waitForPath(t, started, done)
	cancel()
	select {
	case result := <-done:
		assertFailure(t, result, nrfutilFailAborted, nrfutilInstallAbortedText)
	case <-time.After(30 * time.Second):
		t.Fatal("install did not stop after cancel")
	}
	assertNoMarker(t, f)
	if !strings.Contains(f.log.String(), nrfutilInstallResultPrefix+"已中止") {
		t.Fatalf("log = %q", f.log.String())
	}
	f.setLauncher(fakeLauncherConfig{})
	f.resetCalls()
	result := f.run()
	if !result.ready || !result.installed || !strings.Contains(f.log.String(), nrfutilReasonIncomplete) {
		t.Fatalf("next start = %+v, log %q", result, f.log.String())
	}
}

// waitForPath waits for an event the fake launcher signals; the bound only
// catches a hung test.
func waitForPath(t *testing.T, path string, done <-chan nrfutilInstallResult) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !pathExists(path) {
		select {
		case result := <-done:
			t.Fatalf("flow ended before %s: %+v", path, result)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", path)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestNRFUtilInstallConvergesFromDamagedStates(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(f *installFixture)
		reason string
	}{
		{"no marker", func(f *installFixture) { _ = os.Remove(f.marker()) }, nrfutilReasonIncomplete},
		{"marker for other versions", func(f *installFixture) {
			if err := writeReadyMarker(f.marker(), nrfutilReadyMarker{Core: "1.0.0", Device: "1.0.0"}); err != nil {
				f.t.Fatal(err)
			}
		}, nrfutilReasonIncomplete},
		{"unreadable marker", func(f *installFixture) { _ = os.WriteFile(f.marker(), []byte("{"), 0o600) }, nrfutilReasonIncomplete},
		{"marker without directory", func(f *installFixture) { _ = os.RemoveAll(f.home()) }, nrfutilReasonFirstInstall},
		{"device command missing", func(f *installFixture) { _ = os.Remove(filepath.Join(f.home(), "bin", "device-version")) }, nrfutilReasonDamaged},
		{"core reports another version", func(f *installFixture) {
			_ = os.WriteFile(filepath.Join(f.home(), "bin", "core-version"), []byte("9.0.0\n"), 0o600)
		}, nrfutilReasonDamaged},
		{"device reports another version", func(f *installFixture) {
			_ = os.WriteFile(filepath.Join(f.home(), "bin", "device-version"), []byte("2.19.1\n"), 0o600)
		}, nrfutilReasonDamaged},
		{"package changed in a development build", func(f *installFixture) {
			f.writePackages(f.opts.versions, testedCoreVersion+"\n# rebuilt", testedDeviceVersion)
		}, nrfutilReasonPackageChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInstallFixture(t)
			f.mustInstall()
			tc.damage(f)
			f.resetCalls()
			result := f.run()
			if !result.ready || !result.installed {
				t.Fatalf("result = %+v\nlog:\n%s", result, f.log.String())
			}
			if f.installs() != 1 {
				t.Fatalf("installs = %d", f.installs())
			}
			if want := "（" + tc.reason + "）"; !strings.Contains(f.log.String(), want) {
				t.Fatalf("log = %q, want reason %q", f.log.String(), want)
			}
			if _, err := readReadyMarker(f.marker()); err != nil {
				t.Fatal(err)
			}
			f.resetCalls()
			if result := f.run(); !result.ready || result.installed {
				t.Fatalf("run after repair = %+v", result)
			}
		})
	}
}

func TestNRFUtilInstallVersionSetsKeepSeparateDirectories(t *testing.T) {
	f := newInstallFixture(t)
	other := nrfutilVersions{core: "9.0.0", device: "2.19.4"}
	f.writePackages(other, other.core, other.device)
	pinned := f.opts.versions
	f.mustInstall()
	f.opts.versions = other
	f.mustInstall()
	for _, v := range []nrfutilVersions{pinned, other, pinned, other} {
		f.opts.versions = v
		f.resetCalls()
		result := f.run()
		if !result.ready || result.installed || f.installs() != 0 {
			t.Fatalf("%+v: result %+v, installs %d", v, result, f.installs())
		}
		if !strings.Contains(result.coreVersion, v.core) {
			t.Fatalf("%+v: core %q", v, result.coreVersion)
		}
	}
}
