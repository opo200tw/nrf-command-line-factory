//go:build !windows

package main

import (
	"os"
	"syscall"
)

// createInflight writes under a name the scan ignores and renames only after
// the lock is held, so a scan never finds an unlocked, still-empty marker.
func createInflight(path string, data []byte) (*os.File, error) {
	temp := inflightTempPath(path)
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		_, err = file.Write(data)
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		_ = os.Remove(temp)
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

// releaseInflight unlinks while the lock is still held, so no scan can claim
// a marker whose flash did get its result.
func releaseInflight(file *os.File, path string) {
	_ = os.Remove(path)
	_ = file.Close()
}

// O_NONBLOCK keeps a FIFO planted under a marker name from blocking the open;
// regular files ignore it, and flock is unaffected.
func claimInflight(path string) ([]byte, bool) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	if syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return nil, false
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) {
		return nil, false
	}
	data, readErr := readInflight(file)
	if os.Remove(path) != nil {
		return nil, false
	}
	if readErr != nil {
		return nil, true
	}
	return data, true
}
