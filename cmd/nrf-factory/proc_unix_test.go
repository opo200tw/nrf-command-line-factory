//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// processTree is a shell stand-in for nrfutil's launcher chain
// (nrfutil -> nrfutil -> nrfutil-device): three processes, each started in the
// foreground by the previous one, the last one "writing" for a long time.
// Each records its pid in dir. It never touches hardware.
const processTreeScript = `#!/bin/sh
case "$1" in
  device) echo $$ > "$TREE_DIR/device.pid"; exec sleep 60 ;;
  core)   echo $$ > "$TREE_DIR/core.pid"; "$0" device ;;
  *)      echo $$ > "$TREE_DIR/launcher.pid"; echo started; "$0" core ;;
esac
`

var treeLevels = []string{"launcher", "core", "device"}

func writeProcessTree(t *testing.T) (script, dir string) {
	t.Helper()
	dir = t.TempDir()
	script = filepath.Join(dir, "fake-nrfutil")
	if err := os.WriteFile(script, []byte(processTreeScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TREE_DIR", dir)
	return script, dir
}

// treePids waits until every level of the chain has recorded its pid.
func treePids(t *testing.T, dir string) map[string]int {
	t.Helper()
	pids := map[string]int{}
	deadline := time.Now().Add(5 * time.Second)
	for len(pids) < len(treeLevels) {
		if time.Now().After(deadline) {
			t.Fatalf("process tree did not come up, have %v", pids)
		}
		for _, level := range treeLevels {
			raw, err := os.ReadFile(filepath.Join(dir, level+".pid"))
			if err != nil {
				continue
			}
			if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
				pids[level] = pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Make sure a failed assertion never leaves a 60s sleep behind. Only the
	// launcher's own process group is signalled, and only while one of the
	// recorded processes is still running, so a recycled pid is never hit.
	t.Cleanup(func() {
		for _, pid := range pids {
			if alive(pid) {
				_ = syscall.Kill(-pids["launcher"], syscall.SIGKILL)
				return
			}
		}
	})
	return pids
}

func alive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func assertTreeGone(t *testing.T, pids map[string]int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var survivors []string
		for _, level := range treeLevels {
			if alive(pids[level]) {
				survivors = append(survivors, level+"="+strconv.Itoa(pids[level]))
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

type runResult struct {
	err     error
	elapsed time.Duration
}

func runTree(ctx context.Context, script string) <-chan runResult {
	result := make(chan runResult, 1)
	go func() {
		begin := time.Now()
		var output bytes.Buffer
		err := execCommand(ctx, script, nil, &output)
		result <- runResult{err: err, elapsed: time.Since(begin)}
	}()
	return result
}

func waitRun(t *testing.T, result <-chan runResult) runResult {
	t.Helper()
	select {
	case r := <-result:
		return r
	case <-time.After(killWaitDelay + 5*time.Second):
		t.Fatal("execCommand did not return after its context ended")
		panic("unreachable")
	}
}

// A terminal Ctrl+C goes to the whole foreground process group. nrfutil must
// not be in ours, or a single Ctrl+C kills it in the middle of a write.
func TestExecCommandRunsInItsOwnProcessGroup(t *testing.T) {
	script, dir := writeProcessTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := runTree(ctx, script)
	pids := treePids(t, dir)

	ours, err := syscall.Getpgid(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	for _, level := range treeLevels {
		pgid, err := syscall.Getpgid(pids[level])
		if err != nil {
			t.Fatalf("%s: getpgid: %v", level, err)
		}
		if pgid == ours {
			t.Errorf("%s (pid %d) shares our process group %d", level, pids[level], ours)
		}
		if pgid != pids["launcher"] {
			t.Errorf("%s (pid %d) is in group %d, want the launcher's group %d", level, pids[level], pgid, pids["launcher"])
		}
	}

	cancel()
	waitRun(t, result)
	assertTreeGone(t, pids)
}

// Forced stop: cancelling the context must take down the launcher AND every
// process it started. Killing only the launcher would pass a single-process
// test while nrfutil-device keeps writing.
func TestExecCommandCancelKillsWholeTree(t *testing.T) {
	script, dir := writeProcessTree(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := runTree(ctx, script)
	pids := treePids(t, dir)

	cancel()
	r := waitRun(t, result)
	if r.err == nil {
		t.Error("execCommand returned nil for a killed command")
	}
	assertTreeGone(t, pids)
}

// Handler timeout: the same path flashTimeout takes, with a short deadline.
func TestExecCommandTimeoutKillsWholeTree(t *testing.T) {
	script, dir := writeProcessTree(t)
	// Long enough for the three processes to come up on a loaded machine; the
	// tree normally starts in a few tens of milliseconds.
	const limit = 2 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	result := runTree(ctx, script)
	pids := treePids(t, dir)

	r := waitRun(t, result)
	if r.err == nil {
		t.Error("execCommand returned nil for a timed-out command")
	}
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Errorf("ctx.Err() = %v, want deadline exceeded", ctx.Err())
	}
	if r.elapsed < limit || r.elapsed > limit+killWaitDelay {
		t.Errorf("execCommand returned after %v, want between %v and %v", r.elapsed, limit, limit+killWaitDelay)
	}
	assertTreeGone(t, pids)
}

// nrfutil can exit successfully while something it started still holds the
// output pipe. That must be reported as a success, after at most killWaitDelay,
// not as a failed flash.
func TestExecCommandSucceedsWhenDescendantKeepsPipeOpen(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-nrfutil")
	body := "#!/bin/sh\necho done\nsleep 30 &\necho $! > \"" + filepath.Join(dir, "bg.pid") + "\"\nexit 0\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		raw, err := os.ReadFile(filepath.Join(dir, "bg.pid"))
		if err != nil {
			return
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil && alive(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})

	var output bytes.Buffer
	begin := time.Now()
	err := execCommand(context.Background(), script, nil, &output)
	elapsed := time.Since(begin)

	if err != nil {
		t.Fatalf("execCommand = %v, want nil for a command that exited 0", err)
	}
	if !strings.Contains(output.String(), "done") {
		t.Errorf("output = %q, want it to contain the command's output", output.String())
	}
	if elapsed < killWaitDelay-500*time.Millisecond || elapsed > killWaitDelay+3*time.Second {
		t.Errorf("returned after %v, want about killWaitDelay (%v): the pipe was held open", elapsed, killWaitDelay)
	}
}
