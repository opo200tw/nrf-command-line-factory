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
	// Match on the entry name only: globbing the joined path would treat
	// metacharacters in the temp directory itself (a Windows user name with
	// brackets, say) as part of the pattern.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	cutoff := now.Add(-olderThan)
	removed := 0
	for _, entry := range entries {
		if ok, _ := filepath.Match("nrf-factory-*.hex", entry.Name()); !ok {
			continue
		}
		path := filepath.Join(dir, entry.Name())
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

// The legacy fixed names are the unsafe location being retired, so they are
// removed on every start. Uploaded tool directories (nrf-factory-tool-*) are
// not swept: one may be another running instance's current tool, and no age
// proves otherwise because a tool stays in use for the life of its instance.
func removeLegacyToolCopies(dir string) int {
	removed := 0
	for _, name := range []string{"nrf-factory-nrfutil", "nrf-factory-nrfutil.exe"} {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if os.Remove(path) == nil {
			removed++
		}
	}
	return removed
}
