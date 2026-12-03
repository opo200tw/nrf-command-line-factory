package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type manifestEntry struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

// realLauncherPackages skips only when 3rd has no MANIFEST.json or the manifest
// lists no package for this platform; anything else missing or unreadable
// fails, so CI cannot pass by silently skipping.
func realLauncherPackages(t *testing.T) (third, launcher string, core, device manifestEntry) {
	t.Helper()
	if testing.Short() {
		t.Skip("runs the real launcher; skipped with -short")
	}
	third, err := filepath.Abs(filepath.Join("..", "..", "3rd"))
	if err != nil {
		t.Fatal(err)
	}
	launcher = filepath.Join(third, nrfutilBinaryName())
	data, err := os.ReadFile(filepath.Join(third, "MANIFEST.json"))
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("3rd has no MANIFEST.json")
	}
	if err != nil {
		t.Fatalf("MANIFEST.json: %v", err)
	}
	var manifest struct {
		Files []manifestEntry `json:"files"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("MANIFEST.json: %v", err)
	}
	coreName, deviceName := nrfutilPackageNames(pinnedNRFUtilVersions())
	for _, entry := range manifest.Files {
		switch entry.File {
		case coreName:
			core = entry
		case deviceName:
			device = entry
		}
	}
	if core.File == "" && device.File == "" {
		t.Skipf("MANIFEST.json lists neither %s nor %s", coreName, deviceName)
	}
	if info, err := os.Stat(launcher); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("MANIFEST.json lists packages for this platform but 3rd has no launcher %s: %v", launcher, err)
	}
	for _, entry := range []struct {
		name  string
		entry manifestEntry
	}{{coreName, core}, {deviceName, device}} {
		if entry.entry.File == "" {
			t.Fatalf("MANIFEST.json lists only one of the two packages; %s is missing", entry.name)
		}
		info, err := os.Stat(filepath.Join(third, entry.name))
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("MANIFEST.json lists %s but 3rd does not hold it: %v", entry.name, err)
		}
	}
	return third, launcher, core, device
}

func dirSize(t *testing.T, dir string) int64 {
	t.Helper()
	var size int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}

func TestRealLauncherInstallsFromPackages(t *testing.T) {
	third, launcher, core, device := realLauncherPackages(t)
	for _, key := range []string{"HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY"} {
		t.Setenv(key, "http://127.0.0.1:9")
		if runtime.GOOS != "windows" {
			t.Setenv(strings.ToLower(key), "http://127.0.0.1:9")
		}
	}
	state := filepath.Join(t.TempDir(), "state 狀態 dir")
	log := &lockedBuffer{}
	opts := defaultNRFUtilInstallOptions(launcher, core.SHA256, device.SHA256, func() bool { return false }, log)
	opts.stateDir = func() (string, error) { return state, nil }
	opts.packageDirs = []string{third}
	ctx := context.Background()
	pinned := pinnedNRFUtilVersions()

	start := time.Now()
	result := ensureNRFUtilInstalled(ctx, opts)
	t.Logf("first install: %v, %d bytes", time.Since(start), dirSize(t, result.home))
	if !result.ready || !result.installed {
		t.Fatalf("first install = %+v\nlog:\n%s", result, log.String())
	}
	if nrfutilVersionToken(result.coreVersion) != pinned.core || nrfutilVersionToken(result.deviceVersion) != pinned.device {
		t.Fatalf("installed %q / %q, want %s", result.coreVersion, result.deviceVersion, pinned.label())
	}

	start = time.Now()
	again := ensureNRFUtilInstalled(ctx, opts)
	t.Logf("confirm: %v", time.Since(start))
	if !again.ready || again.installed {
		t.Fatalf("confirm = %+v\nlog:\n%s", again, log.String())
	}

	if err := os.Remove(result.home + nrfutilReadySuffix); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if reinstall := ensureNRFUtilInstalled(ctx, opts); !reinstall.ready || !reinstall.installed {
		t.Fatalf("reinstall without marker = %+v\nlog:\n%s", reinstall, log.String())
	}
	t.Logf("reinstall: %v", time.Since(start))

	root := filepath.Dir(result.home)
	absent, err := newNRFUtilEnv(root, result.home, nrfutilPackage{})
	if err != nil {
		t.Fatal(err)
	}
	run := func(env nrfutilEnv, args ...string) nrfutilRun {
		t.Helper()
		return runNRFUtil(ctx, nrfutilVerifyTimeout, launcher, os.Environ(), env, args...)
	}

	empty := filepath.Join(t.TempDir(), "empty 空")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	failed := run(nrfutilEnv{home: empty, bootstrap: absent.bootstrap}, "--version")
	t.Logf("empty home, absent bootstrap: exit %d, %q", failed.exitCode, failed.output)
	if failed.err == nil || failed.ctxErr != nil || !strings.Contains(failed.output, "Failed to extract bootstrap tarball") {
		t.Fatalf("empty home with an absent bootstrap path = %+v", failed)
	}
	if !dirExists(filepath.Join(empty, "bootstrap")) {
		t.Error("no bootstrap directory left in the empty home")
	}

	if got := classifyNRFUtilVersion(run(absent, "--version"), coreVersionLine, pinned.core, false); got.class != nrfutilVersionMatch {
		t.Fatalf("installed home, absent bootstrap: core = %+v", got)
	}
	if got := classifyNRFUtilVersion(run(absent, "device", "--version"), deviceVersionLine, pinned.device, true); got.class != nrfutilVersionMatch {
		t.Fatalf("installed home, absent bootstrap: device = %+v", got)
	}

	moved := filepath.Join(t.TempDir(), "moved 搬移")
	if err := os.Rename(result.home, moved); err != nil {
		t.Fatal(err)
	}
	movedEnv := nrfutilEnv{home: moved, bootstrap: absent.bootstrap}
	if got := classifyNRFUtilVersion(run(movedEnv, "--version"), coreVersionLine, pinned.core, false); got.class != nrfutilVersionMatch {
		t.Fatalf("renamed home: core = %+v", got)
	}
	if got := classifyNRFUtilVersion(run(movedEnv, "device", "--version"), deviceVersionLine, pinned.device, true); got.class != nrfutilVersionMatch {
		t.Fatalf("renamed home: device = %+v", got)
	}
	if err := os.Rename(moved, result.home); err != nil {
		t.Fatal(err)
	}

	coreOnly := filepath.Join(t.TempDir(), "core only")
	coreEnv := nrfutilEnv{home: coreOnly, bootstrap: filepath.Join(third, core.File)}
	if got := classifyNRFUtilVersion(run(coreEnv, "--version"), coreVersionLine, pinned.core, false); got.class != nrfutilVersionMatch {
		t.Fatalf("bootstrap from the core package = %+v", got)
	}
	missing := run(coreEnv, "device", "--version")
	t.Logf("no device command: exit %d, %q", missing.exitCode, missing.output)
	if got := classifyNRFUtilVersion(missing, deviceVersionLine, pinned.device, true); got.class != nrfutilDeviceMissing {
		t.Fatalf("no device command classified as %+v", got)
	}
	if first, _, _ := strings.Cut(strings.TrimSpace(missing.output), "\n"); !strings.HasPrefix(first, nrfutilDeviceMissingText) {
		t.Fatalf("first line %q does not start with %q", first, nrfutilDeviceMissingText)
	}

	if err := os.Remove(filepath.Join(result.home, "bin", nrfutilBinaryName())); err != nil {
		t.Fatal(err)
	}
	noCore := run(absent, "--version")
	t.Logf("core removed, absent bootstrap: exit %d, %q", noCore.exitCode, noCore.output)
	if noCore.err == nil || noCore.ctxErr != nil || !strings.Contains(noCore.output, "Failed to extract bootstrap tarball") {
		t.Fatalf("launcher without core and an absent bootstrap path = %+v", noCore)
	}

	rebootstrap := nrfutilEnv{home: result.home, bootstrap: filepath.Join(third, core.File)}
	if got := classifyNRFUtilVersion(run(rebootstrap, "--version"), coreVersionLine, pinned.core, false); got.class != nrfutilVersionMatch {
		t.Fatalf("re-bootstrap from the core package = %+v", got)
	}
	if got := classifyNRFUtilVersion(run(rebootstrap, "device", "--version"), deviceVersionLine, pinned.device, true); got.class != nrfutilVersionMatch {
		t.Fatalf("device command after re-bootstrap = %+v", got)
	}
}
