//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// ERROR_SHARING_VIOLATION from winerror.h; package syscall does not define it.
const errSharingViolation = syscall.Errno(32)

// A running Chromium keeps <profile>\lockfile open without sharing write
// access, so a read-write open fails with a sharing violation.
func profileInUse(profileDir string) bool {
	f, err := os.OpenFile(filepath.Join(profileDir, "lockfile"), os.O_RDWR, 0)
	if err != nil {
		return errors.Is(err, errSharingViolation)
	}
	_ = f.Close()
	return false
}
