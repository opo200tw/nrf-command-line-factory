//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// flock belongs to the open file description, so a second open in the same
// process is refused too, and the kernel drops the lock when the process dies.
func lockSerialDir(dir string) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(dir, serialLockName), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errSerialLockHeld
		}
		return nil, err
	}
	return file, nil
}

// The rename is only durable once the directory entry is synced. A failed
// sync is not reported: the new content is already in place, and an error
// would make the caller keep the older ledger in memory and later write it
// over the newer one.
func replaceSerialLedger(temp, path string) error {
	if err := os.Rename(temp, path); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}
