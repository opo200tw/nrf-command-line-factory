package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// chdirForTest switches the process cwd for one test; Go 1.22 has no t.Chdir.
// Call it after t.TempDir so the restore runs before the dir is removed.
func chdirForTest(t *testing.T, dir string) {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(previous); err != nil {
			t.Errorf("restore cwd: %v", err)
		}
	})
}

func setExecutableForTest(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fake nrf-factory, never executed"), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := executablePath
	executablePath = func() (string, error) { return path, nil }
	t.Cleanup(func() { executablePath = previous })
}

func writeBundledNRFUtil(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "3rd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, nrfutilBinaryName())
	if err := os.WriteFile(path, []byte("fake nrfutil, never executed"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertResolvesTo(t *testing.T, got, want string) os.FileInfo {
	t.Helper()
	gotInfo, err := os.Stat(got)
	if err != nil {
		t.Fatalf("resolveNRFUtil = %q, which does not exist: %v", got, err)
	}
	wantInfo, err := os.Stat(want)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(gotInfo, wantInfo) {
		t.Fatalf("resolveNRFUtil = %q, want the bundled %q", got, want)
	}
	return gotInfo
}

func symlinkOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("cannot create symlink (Windows needs Developer Mode or admin rights): %v", err)
	}
}

func resolveForTest(t *testing.T, dev bool) string {
	t.Helper()
	command, ignored := resolveNRFUtil(dev)
	if ignored {
		t.Fatalf("resolveNRFUtil(%v) reported NRFUTIL_PATH as ignored; it is empty or developer mode is on", dev)
	}
	return command
}

func TestResolveNRFUtilPrefersEnvironmentVariableInDevMode(t *testing.T) {
	root := t.TempDir()
	writeBundledNRFUtil(t, filepath.Join(root, "dist"))
	setExecutableForTest(t, filepath.Join(root, "dist", "nrf-factory"))
	explicit := filepath.Join(t.TempDir(), "custom", nrfutilBinaryName())
	t.Setenv("NRFUTIL_PATH", "  "+explicit+"\t")

	if got := resolveForTest(t, true); got != explicit {
		t.Fatalf("resolveNRFUtil = %q, want the trimmed NRFUTIL_PATH %q ahead of the bundled copy", got, explicit)
	}
}

func TestResolveNRFUtilIgnoresEnvironmentVariableOutsideDevMode(t *testing.T) {
	root := t.TempDir()
	bundled := writeBundledNRFUtil(t, filepath.Join(root, "dist"))
	setExecutableForTest(t, filepath.Join(root, "dist", "nrf-factory"))
	t.Setenv("NRFUTIL_PATH", filepath.Join(t.TempDir(), "custom", nrfutilBinaryName()))

	got, ignored := resolveNRFUtil(false)
	if !ignored {
		t.Error("resolveNRFUtil(false) did not report the set NRFUTIL_PATH as ignored")
	}
	assertResolvesTo(t, got, bundled)
}

func TestResolveNRFUtilIgnoredEnvironmentVariableFallsBackToPath(t *testing.T) {
	setExecutableForTest(t, filepath.Join(t.TempDir(), "dist", "nrf-factory"))
	t.Setenv("NRFUTIL_PATH", filepath.Join(t.TempDir(), "custom", nrfutilBinaryName()))

	got, ignored := resolveNRFUtil(false)
	if !ignored || got != "nrfutil" {
		t.Fatalf("resolveNRFUtil(false) = %q, ignored %v; want plain %q, ignored true", got, ignored, "nrfutil")
	}
}

func TestResolveNRFUtilBlankEnvironmentVariableIsNotReportedAsIgnored(t *testing.T) {
	setExecutableForTest(t, filepath.Join(t.TempDir(), "dist", "nrf-factory"))
	t.Setenv("NRFUTIL_PATH", " \t")

	if got := resolveForTest(t, false); got != "nrfutil" {
		t.Fatalf("resolveNRFUtil = %q, want plain %q", got, "nrfutil")
	}
}

func TestResolveNRFUtilUsesBundledCopyNextToExecutable(t *testing.T) {
	root := t.TempDir()
	bundled := writeBundledNRFUtil(t, filepath.Join(root, "dist"))
	setExecutableForTest(t, filepath.Join(root, "dist", "nrf-factory"))
	t.Setenv("NRFUTIL_PATH", "   ")

	for _, dev := range []bool{false, true} {
		info := assertResolvesTo(t, resolveForTest(t, dev), bundled)
		if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
			t.Errorf("bundled nrfutil mode = %v, want the exec bit restored", info.Mode().Perm())
		}
	}
}

func TestResolveNRFUtilUsesBundledCopyOneLevelUp(t *testing.T) {
	root := t.TempDir()
	bundled := writeBundledNRFUtil(t, root)
	setExecutableForTest(t, filepath.Join(root, "dist", "nrf-factory"))
	t.Setenv("NRFUTIL_PATH", "")

	assertResolvesTo(t, resolveForTest(t, false), bundled)
}

func TestResolveNRFUtilPrefersCopyNextToExecutableOverParent(t *testing.T) {
	root := t.TempDir()
	writeBundledNRFUtil(t, root)
	nextToExe := writeBundledNRFUtil(t, filepath.Join(root, "dist"))
	setExecutableForTest(t, filepath.Join(root, "dist", "nrf-factory"))
	t.Setenv("NRFUTIL_PATH", "")

	assertResolvesTo(t, resolveForTest(t, false), nextToExe)
}

func TestResolveNRFUtilFollowsExecutableFileSymlink(t *testing.T) {
	realRoot := t.TempDir()
	bundled := writeBundledNRFUtil(t, filepath.Join(realRoot, "dist"))
	realExe := filepath.Join(realRoot, "dist", "nrf-factory")
	setExecutableForTest(t, realExe)
	linkDir := t.TempDir()
	writeBundledNRFUtil(t, linkDir)
	link := filepath.Join(linkDir, "nrf-factory")
	symlinkOrSkip(t, realExe, link)
	executablePath = func() (string, error) { return link, nil }
	t.Setenv("NRFUTIL_PATH", "")

	assertResolvesTo(t, resolveForTest(t, false), bundled)
}

func TestResolveNRFUtilFollowsExecutableDirectorySymlink(t *testing.T) {
	realRoot := t.TempDir()
	bundled := writeBundledNRFUtil(t, realRoot)
	setExecutableForTest(t, filepath.Join(realRoot, "dist", "nrf-factory"))
	linkParent := t.TempDir()
	writeBundledNRFUtil(t, linkParent)
	linkDir := filepath.Join(linkParent, "app")
	symlinkOrSkip(t, filepath.Join(realRoot, "dist"), linkDir)
	executablePath = func() (string, error) { return filepath.Join(linkDir, "nrf-factory"), nil }
	t.Setenv("NRFUTIL_PATH", "")

	assertResolvesTo(t, resolveForTest(t, false), bundled)
}

func TestResolveNRFUtilIgnoresWorkingDirectoryCopy(t *testing.T) {
	setExecutableForTest(t, filepath.Join(t.TempDir(), "dist", "nrf-factory"))
	work := t.TempDir()
	writeBundledNRFUtil(t, work)
	chdirForTest(t, work)
	t.Setenv("NRFUTIL_PATH", "")

	if got := resolveForTest(t, false); got != "nrfutil" {
		t.Fatalf("resolveNRFUtil = %q, want plain %q: a 3rd/ in the working directory must not be used", got, "nrfutil")
	}
}

func TestResolveNRFUtilFallsBackToPathLookup(t *testing.T) {
	setExecutableForTest(t, filepath.Join(t.TempDir(), "dist", "nrf-factory"))
	t.Setenv("NRFUTIL_PATH", "")

	if got := resolveForTest(t, false); got != "nrfutil" {
		t.Fatalf("resolveNRFUtil = %q, want plain %q for PATH lookup", got, "nrfutil")
	}
}
