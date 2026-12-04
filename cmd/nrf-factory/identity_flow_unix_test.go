//go:build !windows

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const identityKillHelperEnv = "NRF_FACTORY_IDENTITY_KILL_HELPER"

func TestIdentityKillHelper(t *testing.T) {
	state := os.Getenv(identityKillHelperEnv)
	if state == "" {
		return
	}
	spec := mustDemoSpec(t)
	chip := &fakeChip{address: spec.address, mem: bytes.Repeat([]byte{0xFF}, len(spec.template))}
	runner := &eraseRunner{chip: chip, onProgram: func() {
		fmt.Println("programming")
		select {}
	}}
	application := newApp("nrfutil", runner.run, true, "ready")
	application.setProjects([]project{{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, identity: spec}}, nil)
	application.attachSerials(state, nil, os.Stdout)
	if _, err := application.serialProject(identityTestID).setStart(1021, ""); err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	application.handleFlash(httptest.NewRecorder(), projectFlashRequest(t, identityTestID, "L", "shared.hex", identityShared("L")))
	fmt.Println("flash returned")
	os.Exit(1)
}

// A process killed while the program step runs leaves its pending entry on
// disk, and the serial it was flashing is not handed out again.
func TestIdentityKillDuringFlashKeepsPending(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a child process; skipped with -short")
	}
	isolateTemp(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	cmd := exec.Command(self, "-test.run=^TestIdentityKillHelper$", "-test.timeout=60s")
	cmd.Env = append(os.Environ(), identityKillHelperEnv+"="+state)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	})
	lines := make(chan string, 16)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-stop:
			}
		}
		close(lines)
		_, _ = io.Copy(io.Discard, stdout)
		_ = cmd.Wait()
		close(done)
	}()
	timeout := time.After(30 * time.Second)
	var seen []string
wait:
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				t.Fatalf("helper exited early: %q", seen)
			}
			seen = append(seen, line)
			if line == "programming" {
				break wait
			}
		case <-timeout:
			t.Fatalf("helper never reached the program step: %q", seen)
		}
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-done

	store, err := openSerialStore(filepath.Join(state, serialsDirName))
	if err != nil {
		t.Fatalf("reopen after the kill: %v", err)
	}
	l, err := store.load(identityTestID)
	_ = store.close()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := l.Pending["L"]
	if !ok || p.Serial != 1021 || !p.Flashed || l.recorded(1021) {
		t.Fatalf("ledger after the kill = %s", serialMustJSON(t, l))
	}
	if next, err := l.planned("R", serialTestLimit); err != nil || next != 1021 {
		t.Errorf("R would use %d (%v), want 1021: the next serial advanced", next, err)
	}
	if strings.Contains(strings.Join(seen, "\n"), "flash returned") {
		t.Error("the flash finished before the kill")
	}

	spec := mustDemoSpec(t)
	chip := &fakeChip{address: spec.address, mem: bytes.Repeat([]byte{0xFF}, len(spec.template))}
	runner := &eraseRunner{chip: chip}
	restarted := newApp("nrfutil", runner.run, true, "ready")
	restarted.setProjects([]project{{id: identityTestID, name: "示範耳機", side: []sideRule{textRule}, identity: spec}}, nil)
	restarted.attachSerials(state, nil, io.Discard)
	t.Cleanup(func() {
		if restarted.serials != nil && restarted.serials.store != nil {
			_ = restarted.serials.store.close()
		}
	})
	s := restarted.currentSnapshot().Projects[0].Serials
	if s == nil || !s.Ready || len(s.Pending) != 1 || s.Pending[0].Side != "L" || s.Pending[0].Serial != 1021 || !s.Pending[0].Flashed || s.NextR == nil || *s.NextR != 1021 {
		t.Fatalf("summary after the restart = %+v", s)
	}
	recorder := httptest.NewRecorder()
	restarted.handleFlash(recorder, projectFlashRequest(t, identityTestID, "L", "shared.hex", identityShared("L")))
	events := decodeEvents(t, recorder.Body.Bytes())
	if last := events[len(events)-1]; !last.Success || last.Message != "L 側燒錄成功，流水號 1021" {
		t.Errorf("flash after the restart = %+v", last)
	}
}
