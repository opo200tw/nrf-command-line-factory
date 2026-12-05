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
	status := probeNRFUtilCore(passthroughNRFUtilEnv(), script)
	elapsed := time.Since(start)

	if status.coreVersion != "nrfutil 9.9.9-fake" || status.path != script {
		t.Errorf("status = %+v, want the version line and the script path", status)
	}
	if elapsed > probeTimeout {
		t.Errorf("probe returned after %v, want within the %v timeout", elapsed, probeTimeout)
	}
	assertProcessesGone(t, readPIDs(t, pidFile))
}

func TestProbeFindsVersionLinesAfterLauncherNotices(t *testing.T) {
	script := filepath.Join(t.TempDir(), "nrfutil")
	writeScript(t, script, `if [ "$1" = "--version" ]; then
  echo "A new version of nrfutil is available"
  echo ""
  echo "nrfutil-device 2.19.4 (ae7891d 2026-06-30)"
  printf 'nrfutil 8.2.0 (c910332 2026-04-21)\r\n'
  exit 0
fi
if [ "$1" = "device" ] && [ "$2" = "--version" ]; then
  echo "nrfutil 8.2.0 (c910332 2026-04-21)"
  echo "nrfutil-device 2.19.4 (ae7891d 2026-06-30)"
  exit 0
fi
exit 2
`)

	status := probeNRFUtil(passthroughNRFUtilEnv(), script)

	if status.coreVersion != "nrfutil 8.2.0 (c910332 2026-04-21)" || status.deviceVersion != "nrfutil-device 2.19.4 (ae7891d 2026-06-30)" {
		t.Errorf("versions = %q, %q; want the matching lines", status.coreVersion, status.deviceVersion)
	}
	if !status.ready || status.message != status.coreVersion+" · "+status.deviceVersion {
		t.Errorf("status = %+v, want ready with both version lines", status)
	}
}

func TestProbeWithoutVersionLineKeepsExistingMessages(t *testing.T) {
	coreScript := filepath.Join(t.TempDir(), "nrfutil")
	writeScript(t, coreScript, `echo "A new version of nrfutil is available"
`)
	if status := probeNRFUtilCore(passthroughNRFUtilEnv(), coreScript); status.coreVersion != "" || status.message != nrfutilCannotRunText || status.path != coreScript {
		t.Errorf("core status = %+v, want the cannot-run message", status)
	}

	deviceScript := filepath.Join(t.TempDir(), "nrfutil")
	writeScript(t, deviceScript, `if [ "$1" = "--version" ]; then echo "nrfutil 8.2.0"; exit 0; fi
echo "A new version of nrfutil-device is available"
`)
	status := probeNRFUtil(passthroughNRFUtilEnv(), deviceScript)
	want := nrfutilNoDeviceText
	if status.ready || status.deviceVersion != "" || status.coreVersion != "nrfutil 8.2.0" || status.message != want {
		t.Errorf("device status = %+v, want the missing device command message", status)
	}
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
	status := probeNRFUtilCore(passthroughNRFUtilEnv(), script)
	elapsed := time.Since(start)

	if status.coreVersion != "" || status.message != nrfutilCannotRunText {
		t.Errorf("status = %+v, want the candidate reported as not runnable", status)
	}
	if elapsed < probeTimeout || elapsed > probeTimeout+probeWaitDelay+time.Second {
		t.Errorf("probe returned after %v, want about the %v timeout", elapsed, probeTimeout)
	}
	assertProcessesGone(t, readPIDs(t, pidFile))
}
