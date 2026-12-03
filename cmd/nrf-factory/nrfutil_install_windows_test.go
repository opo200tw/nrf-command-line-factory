//go:build windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestNRFUtilEnvironDropsNamesInAnyCase(t *testing.T) {
	base := []string{"Path=C:\\Windows", "Nrfutil_Home=C:\\external", "nrfutil_bootstrap_tarball_path=C:\\external.tar.gz"}
	got, err := nrfutilEnviron(base, nrfutilEnv{home: "C:\\state\\v", bootstrap: "C:\\3rd\\core.tar.gz"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Path=C:\\Windows", "NRFUTIL_HOME=C:\\state\\v", "NRFUTIL_BOOTSTRAP_TARBALL_PATH=C:\\3rd\\core.tar.gz"}
	if len(got) != len(want) {
		t.Fatalf("environ = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("environ = %q, want %q", got, want)
		}
	}
}

func TestNRFUtilInstallRetriesDeleteOfFileInUse(t *testing.T) {
	f := newInstallFixture(t)
	f.mustInstall()
	if err := os.Remove(f.marker()); err != nil {
		t.Fatal(err)
	}
	held := filepath.Join(f.home(), "bin", "core-version")
	name, err := syscall.UTF16PtrFromString(held)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.resetCalls()
	result := f.run()
	assertFailure(t, result, nrfutilFailDirInUse, nrfutilDirInUseText)
	if f.installs() != 0 {
		t.Fatal("installed into a directory still in use")
	}
	if err := syscall.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	f.resetCalls()
	if result := f.run(); !result.ready || !result.installed {
		t.Fatalf("next start = %+v", result)
	}
}
