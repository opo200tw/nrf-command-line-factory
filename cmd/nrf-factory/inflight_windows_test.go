//go:build windows

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"testing"
	"time"
)

const inflightHolderEnv = "NRF_FACTORY_TEST_INFLIGHT_HOLDER"

// TestInflightHolderHelper is not a test: started by the test below with
// inflightHolderEnv set to a directory, it writes a marker there, says ready
// and keeps the marker open until it is killed.
func TestInflightHolderHelper(t *testing.T) {
	dir := os.Getenv(inflightHolderEnv)
	if dir == "" {
		return
	}
	marker, err := writeInflightMarker(dir, testInflightRecord(), os.Getpid())
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	// Without this the finalizer could close the handle while the helper waits.
	runtime.KeepAlive(marker)
	os.Exit(0)
}

// A scan that lands between the holder's close and delete finds the marker
// already rewritten as done and must not report it.
func TestInflightRewrittenButNotRemovedIsNotReported(t *testing.T) {
	dir := t.TempDir()
	marker, err := writeInflightMarker(dir, testInflightRecord(), 4321)
	if err != nil {
		t.Fatal(err)
	}
	if err := markInflightDone(marker.file); err != nil {
		t.Fatal(err)
	}

	if notices := scanInflight(dir); len(notices) != 0 {
		t.Fatalf("still-open done marker reported: %q", notices)
	}
	if names := inflightFiles(t, dir); len(names) != 1 {
		t.Fatalf("still-open done marker touched: %v", names)
	}

	if err := marker.file.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(marker.path)
	if err != nil {
		t.Fatal(err)
	}
	if !inflightDone(data) {
		t.Fatalf("rewritten marker = %s, want the done state", data)
	}
	if notices := scanInflight(dir); len(notices) != 0 {
		t.Errorf("done marker reported: %q", notices)
	}
	if names := inflightFiles(t, dir); len(names) != 0 {
		t.Errorf("done marker not removed: %v", names)
	}
}

func TestInflightMarkerHeldByAnotherProcess(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.Command(self, "-test.run=^TestInflightHolderHelper$")
	cmd.Env = append(os.Environ(), inflightHolderEnv+"="+dir, "NRF_FACTORY_STATE_DIR="+t.TempDir())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := false
	defer func() {
		if !exited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		ready <- line
	}()
	select {
	case line := <-ready:
		if line != "ready\n" && line != "ready\r\n" {
			t.Fatalf("helper said %q", line)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("helper did not write its marker")
	}

	if notices := scanInflight(dir); len(notices) != 0 {
		t.Fatalf("marker held by a live process reported: %q", notices)
	}
	if names := inflightFiles(t, dir); len(names) != 1 {
		t.Fatalf("live holder's marker touched: %v", names)
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	exited = true

	data, _ := json.Marshal(testInflightRecord())
	want := []string{inflightNotice(data)}
	var notices []string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if notices = scanInflight(dir); len(notices) > 0 || time.Now().After(deadline) {
			break
		}
	}
	if !reflect.DeepEqual(notices, want) {
		t.Fatalf("notices after the holder died = %q, want %q", notices, want)
	}
	if names := inflightFiles(t, dir); len(names) != 0 {
		t.Errorf("abandoned marker not removed: %v", names)
	}
}
