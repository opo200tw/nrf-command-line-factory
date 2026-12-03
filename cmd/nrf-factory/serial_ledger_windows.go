//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
	"unsafe"
)

const (
	moveFileReplaceExisting = 0x1
	moveFileWriteThrough    = 0x8
	// ERROR_ACCESS_DENIED from winerror.h; package syscall does not define it.
	errAccessDenied = syscall.Errno(5)
)

// Antivirus and indexing programs open a freshly written file for a moment,
// which makes the replace or the exclusive open fail with a sharing violation
// or access denied. These bounds ride out such a scan without hiding a real
// second instance for long.
const (
	serialReplaceAttempts = 10
	serialReplaceDelay    = 50 * time.Millisecond
	serialLockWait        = time.Second
	serialLockDelay       = 50 * time.Millisecond
)

var procMoveFileExW = kernel32DLL.NewProc("MoveFileExW")

// os.OpenFile shares read and write access, so it cannot exclude a second
// opener. A share mode of 0 makes every other open of the file, in this or any
// process, fail with a sharing violation until the handle closes, which
// Windows also does when the process dies. It also counts a brief open by
// another program as a holder, hence the short retry.
func lockSerialDir(dir string) (*os.File, error) {
	path := filepath.Join(dir, serialLockName)
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(serialLockWait)
	for {
		handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
			syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
		if err == nil {
			return os.NewFile(uintptr(handle), path), nil
		}
		if !errors.Is(err, errSharingViolation) {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		if time.Now().After(deadline) {
			return nil, errSerialLockHeld
		}
		time.Sleep(serialLockDelay)
	}
}

// MOVEFILE_WRITE_THROUGH returns only after the move is flushed to disk, which
// os.Rename does not ask for.
func replaceSerialLedger(temp, path string) error {
	from, err := syscall.UTF16PtrFromString(temp)
	if err != nil {
		return err
	}
	to, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		r, _, callErr := procMoveFileExW.Call(uintptr(unsafe.Pointer(from)), uintptr(unsafe.Pointer(to)),
			moveFileReplaceExisting|moveFileWriteThrough)
		if r != 0 {
			return nil
		}
		retry := errors.Is(callErr, errSharingViolation) || errors.Is(callErr, errAccessDenied)
		if !retry || attempt == serialReplaceAttempts {
			return &os.LinkError{Op: "rename", Old: temp, New: path, Err: callErr}
		}
		time.Sleep(serialReplaceDelay)
	}
}
