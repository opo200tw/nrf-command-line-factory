package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

var singletonNames = []string{"SingletonLock", "SingletonCookie", "SingletonSocket"}

func TestClearSingletonLocksRemovesStaleLocks(t *testing.T) {
	profile := t.TempDir()
	for _, name := range singletonNames {
		path := filepath.Join(profile, name)
		// Chromium leaves these as dangling symlinks on Unix; Windows needs
		// privilege for symlinks, so plain files stand in there.
		if runtime.GOOS == "windows" {
			if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Symlink("fake-host-12345", path); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(profile, "Local State")
	if err := os.WriteFile(keep, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	clearSingletonLocks(profile)

	for _, name := range singletonNames {
		if _, err := os.Lstat(filepath.Join(profile, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s still present (lstat err = %v)", name, err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("unrelated profile file was removed: %v", err)
	}
}

func TestClearSingletonLocksToleratesMissingProfile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent-profile")
	clearSingletonLocks(missing)
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("profile dir was created or is unreadable (stat err = %v)", err)
	}
}

func writeFakeBrowser(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestFindBrowser(t *testing.T) {
	switch runtime.GOOS {
	case "darwin":
		// The macOS candidates are fixed /Applications paths with no seam, so
		// only check that any hit is a listed, existing, non-directory candidate.
		got, ok := findBrowser()
		if !ok {
			return
		}
		if indexOf(browserCandidates(), got) < 0 {
			t.Fatalf("findBrowser = %q, not one of %v", got, browserCandidates())
		}
		if info, err := os.Stat(got); err != nil || info.IsDir() {
			t.Fatalf("findBrowser = %q, which is not a regular file (err = %v)", got, err)
		}
	case "windows":
		programFiles, programFilesX86, localAppData := t.TempDir(), t.TempDir(), t.TempDir()
		t.Setenv("ProgramFiles", programFiles)
		t.Setenv("ProgramFiles(x86)", programFilesX86)
		t.Setenv("LocalAppData", localAppData)

		if got, ok := findBrowser(); ok {
			t.Fatalf("findBrowser = %q with empty install dirs, want none", got)
		}
		edge := filepath.Join(programFilesX86, `Microsoft\Edge\Application\msedge.exe`)
		writeFakeBrowser(t, edge)
		if got, ok := findBrowser(); !ok || got != edge {
			t.Fatalf("findBrowser = %q, %v; want %q", got, ok, edge)
		}
		chrome := filepath.Join(localAppData, `Google\Chrome\Application\chrome.exe`)
		writeFakeBrowser(t, chrome)
		if err := os.MkdirAll(filepath.Join(programFiles, `Google\Chrome\Application\chrome.exe`), 0o755); err != nil {
			t.Fatal(err)
		}
		if got, ok := findBrowser(); !ok || got != chrome {
			t.Fatalf("findBrowser = %q, %v; want Chrome %q ahead of Edge, skipping the directory", got, ok, chrome)
		}
	default:
		pathDir := t.TempDir()
		t.Setenv("PATH", pathDir)

		if got, ok := findBrowser(); ok {
			t.Fatalf("findBrowser = %q with an empty PATH, want none", got)
		}
		brave := filepath.Join(pathDir, "brave")
		writeFakeBrowser(t, brave)
		if got, ok := findBrowser(); !ok || got != brave {
			t.Fatalf("findBrowser = %q, %v; want %q", got, ok, brave)
		}
		chromium := filepath.Join(pathDir, "chromium")
		writeFakeBrowser(t, chromium)
		if got, ok := findBrowser(); !ok || got != chromium {
			t.Fatalf("findBrowser = %q, %v; want %q ahead of brave", got, ok, chromium)
		}
	}
}
