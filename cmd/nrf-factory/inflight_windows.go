//go:build windows

package main

import (
	"os"
	"time"
)

// Go opens files without FILE_SHARE_DELETE (syscall.Open), and a rename
// (MoveFileEx) needs delete access, so while the holder keeps the marker open
// no other process can rename it; a successful rename in claimInflight is what
// proves the holder is gone.
func createInflight(path string, data []byte) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return file, nil
}

// The holder's own handle also blocks the delete, so it has to close first.
// Rewriting the marker as done before closing keeps a scan that claims it
// between the close and the delete from reporting a flash that got its result.
// The delete may fail because a scan holds or has already taken the file.
func releaseInflight(file *os.File, path string) {
	_ = markInflightDone(file)
	_ = file.Close()
	_ = os.Remove(path)
}

func markInflightDone(file *os.File) error {
	if err := file.Truncate(0); err != nil {
		return err
	}
	if _, err := file.WriteAt(inflightDoneContent, 0); err != nil {
		return err
	}
	return file.Sync()
}

// A claim file left by a scan that died before the delete is removed by
// removeInflightLeftovers once it is old enough.
func claimInflight(path string) ([]byte, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, false
	}
	claim := inflightClaimPath(path, os.Getpid(), time.Now())
	if os.Rename(path, claim) != nil {
		return nil, false
	}
	data, readErr := readInflightFile(claim)
	_ = os.Remove(claim)
	if readErr != nil {
		return nil, true
	}
	return data, true
}

func readInflightFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readInflight(file)
}
