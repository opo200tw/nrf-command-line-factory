//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Chromium's SingletonLock is a symlink whose target is "<hostname>-<pid>";
// hostnames may contain '-', so the pid follows the last one.
func profileInUse(profileDir string) bool {
	target, err := os.Readlink(filepath.Join(profileDir, "SingletonLock"))
	if err != nil {
		return false
	}
	i := strings.LastIndex(target, "-")
	if i <= 0 {
		return false
	}
	host, err := os.Hostname()
	if err != nil || target[:i] != host {
		return false
	}
	pid, err := strconv.Atoi(target[i+1:])
	if err != nil || pid <= 0 {
		return false
	}
	err = syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
