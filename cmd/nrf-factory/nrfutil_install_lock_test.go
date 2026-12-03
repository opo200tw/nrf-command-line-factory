package main

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const nrfutilLockHelperEnv = "NRF_FACTORY_NRFUTIL_LOCK_HELPER"

// flock and LockFileEx both lock per open handle, so a second open in the same
// process contends exactly like another process would.
func holdNRFUtilLock(t *testing.T, root string) *os.File {
	t.Helper()
	if err := makePrivateDir(root); err != nil {
		t.Fatal(err)
	}
	file, err := tryLockNRFUtilHome(filepath.Join(root, nrfutilLockName))
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestNRFUtilLockIsExclusive(t *testing.T) {
	path := filepath.Join(t.TempDir(), nrfutilLockName)
	first, err := tryLockNRFUtilHome(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tryLockNRFUtilHome(path); !errors.Is(err, errNRFUtilLockHeld) {
		t.Fatalf("second lock = %v, want errNRFUtilLockHeld", err)
	}
	unlockNRFUtilHome(first)
	second, err := tryLockNRFUtilHome(path)
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	unlockNRFUtilHome(second)
}

// startWaitingInstall runs the flow against a lock the test holds and returns
// once the flow has printed its waiting line, so no step depends on timing.
func startWaitingInstall(t *testing.T, f *installFixture) <-chan nrfutilInstallResult {
	t.Helper()
	waiting := make(chan struct{})
	f.opts.onWait = func() { close(waiting) }
	done := make(chan nrfutilInstallResult, 1)
	opts := f.opts
	go func() { done <- ensureNRFUtilInstalled(context.Background(), opts) }()
	select {
	case <-waiting:
	case result := <-done:
		t.Fatalf("flow ended without waiting: %+v", result)
	case <-time.After(30 * time.Second):
		t.Fatal("flow never waited for the lock")
	}
	if !strings.Contains(f.log.String(), nrfutilWaitingText) {
		t.Fatalf("log = %q, want the waiting line first", f.log.String())
	}
	return done
}

func receiveResult(t *testing.T, done <-chan nrfutilInstallResult) nrfutilInstallResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(30 * time.Second):
		t.Fatal("flow did not finish after the lock was released")
	}
	return nrfutilInstallResult{}
}

func TestNRFUtilInstallWaitsForOtherInstallThenConfirms(t *testing.T) {
	f := newInstallFixture(t)
	lock := holdNRFUtilLock(t, f.root())
	done := startWaitingInstall(t, f)

	other := f.opts
	other.log = nil
	if result := other.checkAndInstall(context.Background(), f.root()); !result.ready || !result.installed {
		t.Fatalf("other process install = %+v", result)
	}
	f.resetCallsOnly()
	unlockNRFUtilHome(lock)

	result := receiveResult(t, done)
	if !result.ready || result.installed {
		t.Fatalf("waiting process = %+v", result)
	}
	if f.installs() != 0 {
		t.Fatalf("waiting process installed %d times", f.installs())
	}
}

func TestNRFUtilInstallTakesOverFailedInstall(t *testing.T) {
	f := newInstallFixture(t)
	lock := holdNRFUtilLock(t, f.root())
	done := startWaitingInstall(t, f)

	if err := os.MkdirAll(filepath.Join(f.home(), "bootstrap"), 0o700); err != nil {
		t.Fatal(err)
	}
	unlockNRFUtilHome(lock)

	result := receiveResult(t, done)
	if !result.ready || !result.installed {
		t.Fatalf("takeover = %+v\nlog:\n%s", result, f.log.String())
	}
	if f.installs() != 1 {
		t.Fatalf("installs = %d, want 1", f.installs())
	}
	if !strings.Contains(f.log.String(), "（"+nrfutilReasonIncomplete+"）") {
		t.Fatalf("log = %q", f.log.String())
	}
}

func TestNRFUtilInstallLockTimeout(t *testing.T) {
	f := newInstallFixture(t)
	lock := holdNRFUtilLock(t, f.root())
	defer unlockNRFUtilHome(lock)
	f.opts.deadline = 100 * time.Millisecond
	result := f.run()
	assertFailure(t, result, nrfutilFailLockTimeout, nrfutilLockTimeoutText)
	if !strings.Contains(f.log.String(), nrfutilWaitingText) {
		t.Fatalf("log = %q", f.log.String())
	}
	if len(readFakeLauncherCalls(t, f.calls)) != 0 {
		t.Fatal("nrfutil ran without the lock")
	}
}

func TestNRFUtilInstallLockWaitAbortsOnCancel(t *testing.T) {
	f := newInstallFixture(t)
	lock := holdNRFUtilLock(t, f.root())
	defer unlockNRFUtilHome(lock)
	ctx, cancel := context.WithCancel(context.Background())
	f.opts.onWait = cancel
	result := ensureNRFUtilInstalled(ctx, f.opts)
	assertFailure(t, result, nrfutilFailAborted, nrfutilInstallAbortedText)
}

func TestNRFUtilInstallConcurrentFirstStartsInstallOnce(t *testing.T) {
	f := newInstallFixture(t)
	const starts = 4
	results := make(chan nrfutilInstallResult, starts)
	for i := 0; i < starts; i++ {
		opts := f.opts
		go func() { results <- ensureNRFUtilInstalled(context.Background(), opts) }()
	}
	installed := 0
	for i := 0; i < starts; i++ {
		result := receiveResult(t, results)
		if !result.ready {
			t.Fatalf("start %d = %+v", i, result)
		}
		if result.installed {
			installed++
		}
	}
	if installed != 1 || f.installs() != 1 {
		t.Fatalf("installed results = %d, install calls = %d, want 1", installed, f.installs())
	}
}

func TestNRFUtilLockHelperProcess(t *testing.T) {
	path := os.Getenv(nrfutilLockHelperEnv)
	if path == "" {
		t.Skip("helper process for TestNRFUtilInstallWaitsForAnotherProcess")
	}
	file, err := tryLockNRFUtilHome(path)
	if err != nil {
		os.Stdout.WriteString("error: " + err.Error() + "\n")
		os.Exit(3)
	}
	os.Stdout.WriteString("locked\n")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	unlockNRFUtilHome(file)
	os.Exit(0)
}

func TestNRFUtilInstallWaitsForAnotherProcess(t *testing.T) {
	f := newInstallFixture(t)
	f.mustInstall()
	f.resetCalls()

	helper := exec.Command(os.Args[0], "-test.run=^TestNRFUtilLockHelperProcess$", "-test.count=1")
	helper.Env = append(os.Environ(), nrfutilLockHelperEnv+"="+filepath.Join(f.root(), nrfutilLockName))
	stdin, err := helper.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = stdin.Close()
		_ = helper.Wait()
	}()
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "locked\n" {
		t.Fatalf("helper said %q, %v", line, err)
	}

	done := startWaitingInstall(t, f)
	if _, err := stdin.Write([]byte("release\n")); err != nil {
		t.Fatal(err)
	}
	result := receiveResult(t, done)
	if !result.ready || result.installed || f.installs() != 0 {
		t.Fatalf("result = %+v, installs %d", result, f.installs())
	}
}
