//go:build !windows

package main

import (
	"errors"
	"os"
	"syscall"
)

// The lock file is never deleted: unlinking it would let a later process lock a
// new file while an earlier one still holds the old inode.
func tryLockNRFUtilHome(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errNRFUtilLockHeld
		}
		return nil, err
	}
	return file, nil
}

func unlockNRFUtilHome(file *os.File) {
	_ = file.Close()
}
