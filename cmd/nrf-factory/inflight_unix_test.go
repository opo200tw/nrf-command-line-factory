//go:build !windows

package main

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO under a marker name must not block startup: without O_NONBLOCK the
// open waits forever for a writer.
func TestInflightClaimDoesNotBlockOnFIFO(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "flash-1-2.json")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	type result struct {
		data []byte
		ok   bool
	}
	done := make(chan result, 1)
	go func() {
		data, ok := claimInflight(path)
		done <- result{data, ok}
	}()
	select {
	case r := <-done:
		if r.ok {
			t.Errorf("FIFO claimed as a marker: %q", r.data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("claimInflight blocked on a FIFO")
	}
	if names := inflightFiles(t, dir); len(names) != 1 {
		t.Errorf("FIFO touched: %v", names)
	}
}
