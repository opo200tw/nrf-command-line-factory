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

// The 3rd/ dirs next to the executable come before cwd and belong to the go
// test binary, which the test cannot place; skip if one happens to exist.
func skipIfExecutableHasBundledNRFUtil(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable: %v", err)
	}
	exeDir := filepath.Dir(exe)
	if path, ok := findBundledNRFUtil([]string{filepath.Join(exeDir, "3rd"), filepath.Join(exeDir, "..", "3rd")}); ok {
		t.Skipf("test binary has a bundled nrfutil at %s", path)
	}
}

func TestResolveNRFUtilPrefersEnvironmentVariable(t *testing.T) {
	work := t.TempDir()
	writeBundledNRFUtil(t, work)
	chdirForTest(t, work)
	explicit := filepath.Join(t.TempDir(), "custom", nrfutilBinaryName())
	t.Setenv("NRFUTIL_PATH", "  "+explicit+"\t")

	if got := resolveNRFUtil(); got != explicit {
		t.Fatalf("resolveNRFUtil = %q, want the trimmed NRFUTIL_PATH %q ahead of the bundled copy", got, explicit)
	}
}

func TestResolveNRFUtilFallsBackToBundledCopy(t *testing.T) {
	skipIfExecutableHasBundledNRFUtil(t)
	work := t.TempDir()
	bundled := writeBundledNRFUtil(t, work)
	chdirForTest(t, work)
	t.Setenv("NRFUTIL_PATH", "   ")

	got := resolveNRFUtil()
	gotInfo, err := os.Stat(got)
	if err != nil {
		t.Fatalf("resolveNRFUtil = %q, which does not exist: %v", got, err)
	}
	wantInfo, err := os.Stat(bundled)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(gotInfo, wantInfo) {
		t.Fatalf("resolveNRFUtil = %q, want the bundled %q", got, bundled)
	}
	if runtime.GOOS != "windows" && gotInfo.Mode().Perm()&0o111 == 0 {
		t.Errorf("bundled nrfutil mode = %v, want the exec bit restored", gotInfo.Mode().Perm())
	}
}

func TestResolveNRFUtilFallsBackToPathLookup(t *testing.T) {
	skipIfExecutableHasBundledNRFUtil(t)
	chdirForTest(t, t.TempDir())
	t.Setenv("NRFUTIL_PATH", "")

	if got := resolveNRFUtil(); got != "nrfutil" {
		t.Fatalf("resolveNRFUtil = %q, want plain %q for PATH lookup", got, "nrfutil")
	}
}
