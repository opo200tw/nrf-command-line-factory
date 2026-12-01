package main

import (
	"os"
	"path/filepath"
	"time"
)

// removeStaleFirmware deletes temporary firmware files (nrf-factory-*.hex) in
// dir that a previous run left behind, for example when the process was killed
// mid-flash before the handler could delete its upload. It returns the number
// of files removed.
//
// Only regular files whose modification time is older than now-olderThan are
// removed. The age threshold matters because another instance may be flashing
// right now: every in-progress flash is bounded by flashTimeout, so a file older
// than that cannot still be in use by any running instance. Symlinks and
// directories are skipped, and removal errors are ignored.
func removeStaleFirmware(dir string, olderThan time.Duration, now time.Time) int {
	matches, err := filepath.Glob(filepath.Join(dir, "nrf-factory-*.hex"))
	if err != nil {
		return 0
	}
	cutoff := now.Add(-olderThan)
	removed := 0
	for _, path := range matches {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if !info.ModTime().Before(cutoff) {
			continue
		}
		if os.Remove(path) == nil {
			removed++
		}
	}
	return removed
}
