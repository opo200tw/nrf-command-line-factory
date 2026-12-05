//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// The Windows counterpart of proc_unix_test.go. The test binary itself stands
// in for nrfutil's launcher chain (nrfutil -> nrfutil -> nrfutil-device): when
// chainDepthEnv is set, TestWindowsProcessChainHelper turns the process into one
// level of the chain instead of running as a test. No shell is involved.
const (
	chainDepthEnv = "NRF_FACTORY_TEST_CHAIN_DEPTH"
	chainDirEnv   = "NRF_FACTORY_TEST_CHAIN_DIR"
	chainEchoEnv  = "NRF_FACTORY_TEST_CHAIN_ECHO"
	chainHelper   = "^TestWindowsProcessChainHelper$"
	chainDepth    = 3
)

// stillActive is STILL_ACTIVE (259), the exit code GetExitCodeProcess reports
// for a process that has not exited.
const stillActive = 259

const (
	processTerminate               = 0x0001 // PROCESS_TERMINATE
	processQueryLimitedInformation = 0x1000 // PROCESS_QUERY_LIMITED_INFORMATION
)

// TestWindowsProcessChainHelper is not a test: it only does something when a
// test below started this binary with the chain environment variables set.
func TestWindowsProcessChainHelper(t *testing.T) {
	if line := os.Getenv(chainEchoEnv); line != "" {
		fmt.Println(line)
		os.Exit(0)
	}
	raw := os.Getenv(chainDepthEnv)
	if raw == "" {
		return
	}
	depth, err := strconv.Atoi(raw)
	if err != nil || depth < 1 {
		fmt.Fprintf(os.Stderr, "bad %s=%q\n", chainDepthEnv, raw)
		os.Exit(2)
	}
	dir := os.Getenv(chainDirEnv)
	pidFile := filepath.Join(dir, chainPidFile(depth))
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write %s: %v\n", pidFile, err)
		os.Exit(2)
	}
	// Record whether this level has a console window, for the console test.
	window, _, _ := procGetConsoleWindow.Call()
	windowFile := filepath.Join(dir, chainWindowFile(depth))
	if err := os.WriteFile(windowFile, []byte(strconv.FormatUint(uint64(window), 10)), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write %s: %v\n", windowFile, err)
		os.Exit(2)
	}
	if depth == 1 {
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "executable: %v\n", err)
		os.Exit(2)
	}
	next := exec.Command(self, "-test.run="+chainHelper)
	next.Stdout = os.Stdout
	next.Stderr = os.Stderr
	next.Env = append(os.Environ(), chainDepthEnv+"="+strconv.Itoa(depth-1))
	if err := next.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "level %d: %v\n", depth-1, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func chainPidFile(depth int) string {
	return "level" + strconv.Itoa(depth) + ".pid"
}

func chainWindowFile(depth int) string {
	return "level" + strconv.Itoa(depth) + ".window"
}

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleWindow      = kernel32.NewProc("GetConsoleWindow")
	procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")
)

// consoleProcessList returns the pids attached to this process's console, or
// nil when the test runs without one (a service, some CI runners).
func consoleProcessList() []uint32 {
	list := make([]uint32, 256)
	n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&list[0])), uintptr(len(list)))
	if n == 0 || int(n) > len(list) {
		return nil
	}
	return list[:n]
}

// chainProcess is one recorded level of the chain. The handle is held for the
// whole test so the pid cannot be reused by an unrelated process while we
// check it or clean it up.
type chainProcess struct {
	level  int
	pid    int
	handle syscall.Handle
}

// processAlive asks Windows whether the process behind h has exited.
// os.FindProcess cannot answer this on Windows: it succeeds for any pid.
func processAlive(h syscall.Handle) bool {
	var code uint32
	if err := syscall.GetExitCodeProcess(h, &code); err != nil {
		// Cannot tell; report alive so the test fails instead of passing.
		return true
	}
	return code == stillActive
}

// The handle cleanup is registered here, before runChain registers its own, so
// that t.Cleanup (last in, first out) waits for the tree kill before touching
// the handles.
func startChain(t *testing.T) (name string, args []string, dir string, procs *[]chainProcess) {
	t.Helper()
	dir = t.TempDir()
	t.Setenv(chainDirEnv, dir)
	t.Setenv(chainDepthEnv, strconv.Itoa(chainDepth))
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	procs = new([]chainProcess)
	// Whatever happens, never leave a 60s sleeper behind.
	t.Cleanup(func() {
		for _, p := range *procs {
			_ = syscall.TerminateProcess(p.handle, 1)
			_ = syscall.CloseHandle(p.handle)
		}
	})
	return self, []string{"-test.run=" + chainHelper}, dir, procs
}

func chainProcesses(t *testing.T, dir string, procs *[]chainProcess) []chainProcess {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for depth := chainDepth; depth >= 1; {
		raw, err := os.ReadFile(filepath.Join(dir, chainPidFile(depth)))
		if err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				h, err := syscall.OpenProcess(processQueryLimitedInformation|processTerminate, false, uint32(pid))
				if err != nil {
					t.Fatalf("level %d (pid %d): OpenProcess: %v", depth, pid, err)
				}
				*procs = append(*procs, chainProcess{level: depth, pid: pid, handle: h})
				depth--
				continue
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("process chain did not come up, have %d of %d levels", len(*procs), chainDepth)
		}
		time.Sleep(20 * time.Millisecond)
	}
	return *procs
}

func assertChainAlive(t *testing.T, procs []chainProcess) {
	t.Helper()
	for _, p := range procs {
		if !processAlive(p.handle) {
			t.Fatalf("level %d (pid %d) exited before the test stopped it", p.level, p.pid)
		}
	}
}

func assertChainGone(t *testing.T, procs []chainProcess) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var survivors []string
		for _, p := range procs {
			if processAlive(p.handle) {
				survivors = append(survivors, fmt.Sprintf("level%d=%d", p.level, p.pid))
			}
		}
		if len(survivors) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("processes still running after the kill: %v", survivors)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func runChain(t *testing.T, ctx context.Context, name string, args []string) <-chan error {
	ctx, cancel := context.WithCancel(ctx)
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var output bytes.Buffer
		result <- execCommand(ctx, passthroughNRFUtilEnv(), name, args, &output)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Errorf("execCommand still running 15s after cleanup cancelled it")
		}
	})
	return result
}

// The kill path can spend up to taskkillTimeout in taskkill before WaitDelay
// (killWaitDelay) starts counting.
const killReturnLimit = taskkillTimeout + killWaitDelay + 5*time.Second

func waitChain(t *testing.T, result <-chan error, limit time.Duration) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(limit):
		t.Fatalf("execCommand did not return within %v after its context ended", limit)
		panic("unreachable")
	}
}

// Forced stop: cancelling the context must take down the launcher AND every
// process it started, through taskkill /T.
func TestExecCommandCancelKillsWholeTreeWindows(t *testing.T) {
	name, args, dir, procList := startChain(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := runChain(t, ctx, name, args)
	procs := chainProcesses(t, dir, procList)
	assertChainAlive(t, procs)

	cancel()
	if err := waitChain(t, result, killReturnLimit); err == nil {
		t.Error("execCommand returned nil for a killed command")
	}
	assertChainGone(t, procs)
}

// Handler timeout: the same path flashTimeout takes, with a short deadline.
func TestExecCommandTimeoutKillsWholeTreeWindows(t *testing.T) {
	name, args, dir, procList := startChain(t)
	const limit = 10 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	result := runChain(t, ctx, name, args)
	procs := chainProcesses(t, dir, procList)
	if ctx.Err() != nil {
		t.Fatalf("process chain came up only after the %v deadline; raise limit", limit)
	}

	if err := waitChain(t, result, limit+killReturnLimit); err == nil {
		t.Error("execCommand returned nil for a timed-out command")
	}
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Errorf("ctx.Err() = %v, want deadline exceeded", ctx.Err())
	}
	assertChainGone(t, procs)
}

// A command started with its own hidden console must still deliver its output
// through the pipe and report success.
func TestExecCommandSucceedsWindows(t *testing.T) {
	const line = "nrf-factory helper ok"
	t.Setenv(chainEchoEnv, line)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := execCommand(context.Background(), passthroughNRFUtilEnv(), self, []string{"-test.run=" + chainHelper}, &output); err != nil {
		t.Fatalf("execCommand = %v, want nil; output %q", err, output.String())
	}
	if !strings.Contains(output.String(), line) {
		t.Errorf("output = %q, want it to contain %q", output.String(), line)
	}
}

// Ctrl+C and closing the console window are delivered to every process on that
// console. nrfutil and everything it starts must stay off ours, or one Ctrl+C
// kills a write in progress, and must not open a window of their own.
func TestExecCommandKeepsChildOffOurConsoleWindows(t *testing.T) {
	name, args, dir, procList := startChain(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := runChain(t, ctx, name, args)
	procs := chainProcesses(t, dir, procList)

	for _, p := range procs {
		// The window file is written right after the pid file; give it a moment.
		var raw []byte
		var err error
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			raw, err = os.ReadFile(filepath.Join(dir, chainWindowFile(p.level)))
			if (err == nil && len(raw) > 0) || time.Now().After(deadline) {
				break
			}
		}
		if err != nil {
			t.Fatalf("level %d: %v", p.level, err)
		}
		if string(raw) != "0" {
			t.Errorf("level %d (pid %d) has a console window (handle %s), want none", p.level, p.pid, raw)
		}
	}
	if ours := consoleProcessList(); ours == nil {
		t.Log("the test has no console; skipped the shared-console check")
	} else {
		for _, attached := range ours {
			for _, p := range procs {
				if int(attached) == p.pid {
					t.Errorf("level %d (pid %d) is attached to our console and would receive our Ctrl+C", p.level, p.pid)
				}
			}
		}
	}

	cancel()
	waitChain(t, result, killReturnLimit)
	assertChainGone(t, procs)
}
