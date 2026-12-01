//go:build windows

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestProfileInUseWhileLockfileHeldExclusively(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "lockfile")
	content := []byte("held")
	if err := os.WriteFile(lock, content, 0o600); err != nil {
		t.Fatal(err)
	}

	name, err := syscall.UTF16PtrFromString(lock)
	if err != nil {
		t.Fatal(err)
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !profileInUse(dir) {
		syscall.CloseHandle(h)
		t.Fatal("profileInUse = false while lockfile is held, want true")
	}
	if err := syscall.CloseHandle(h); err != nil {
		t.Fatal(err)
	}

	if profileInUse(dir) {
		t.Fatal("profileInUse = true after release, want false")
	}
	got, err := os.ReadFile(lock)
	if err != nil {
		t.Fatalf("lockfile after checks: %v", err)
	}
	if string(got) != string(content) {
		t.Fatalf("lockfile content = %q, want %q", got, content)
	}
}

func TestProfileInUseWithoutLockfile(t *testing.T) {
	dir := t.TempDir()
	if profileInUse(dir) {
		t.Fatal("profileInUse = true without lockfile, want false")
	}
	if _, err := os.Stat(filepath.Join(dir, "lockfile")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("lockfile after check: %v, want not exist", err)
	}
}
