//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func shortProbeLimits(t *testing.T, timeout, waitDelay time.Duration) {
	t.Helper()
	previousTimeout, previousDelay := probeTimeout, probeWaitDelay
	probeTimeout, probeWaitDelay = timeout, waitDelay
	t.Cleanup(func() { probeTimeout, probeWaitDelay = previousTimeout, previousDelay })
}

func readPIDs(t *testing.T, path string) []int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for _, field := range strings.Fields(string(data)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			t.Fatal(err)
		}
		pids = append(pids, pid)
	}
	if len(pids) == 0 {
		t.Fatal("the candidate recorded no pid")
	}
	return pids
}

func assertProcessesGone(t *testing.T, pids []int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for _, pid := range pids {
		for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			if time.Now().After(deadline) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Errorf("process %d left behind by the probe", pid)
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
}

// The candidate prints its version and exits, but a background child keeps the
// output pipe open: the probe must still return the version promptly and must
// not leave that child running.
func TestProbeReturnsDespiteDescendantHoldingOutput(t *testing.T) {
	shortProbeLimits(t, 2*time.Second, 300*time.Millisecond)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pids")
	script := filepath.Join(dir, "nrfutil")
	writeScript(t, script, `echo "nrfutil 9.9.9-fake"
sleep 30 &
echo $! >> "`+pidFile+`"
`)

	start := time.Now()
	status := probeNRFUtilCore(script)
	elapsed := time.Since(start)

	if status.coreVersion != "nrfutil 9.9.9-fake" || status.path != script {
		t.Errorf("status = %+v, want the version line and the script path", status)
	}
	if elapsed > probeTimeout {
		t.Errorf("probe returned after %v, want within the %v timeout", elapsed, probeTimeout)
	}
	assertProcessesGone(t, readPIDs(t, pidFile))
}

// A candidate that never exits is stopped at the timeout together with every
// process it started.
func TestProbeStopsHangingCandidateAndItsChildren(t *testing.T) {
	shortProbeLimits(t, time.Second, 300*time.Millisecond)
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pids")
	script := filepath.Join(dir, "nrfutil")
	writeScript(t, script, `echo "nrfutil 9.9.9-fake"
echo $$ >> "`+pidFile+`"
sleep 30 &
echo $! >> "`+pidFile+`"
sleep 30
`)

	start := time.Now()
	status := probeNRFUtilCore(script)
	elapsed := time.Since(start)

	if status.coreVersion != "" || status.message != nrfutilCannotRunText {
		t.Errorf("status = %+v, want the candidate reported as not runnable", status)
	}
	if elapsed < probeTimeout || elapsed > probeTimeout+probeWaitDelay+time.Second {
		t.Errorf("probe returned after %v, want about the %v timeout", elapsed, probeTimeout)
	}
	assertProcessesGone(t, readPIDs(t, pidFile))
}
