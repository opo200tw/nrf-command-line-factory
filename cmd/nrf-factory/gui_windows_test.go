//go:build windows

package main

import (
	"context"
	"debug/pe"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func buildGUIApp(t *testing.T, dir string) string {
	t.Helper()
	exe := filepath.Join(dir, "nrf-factory-gui.exe")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "go", "build", "-ldflags", "-H windowsgui", "-o", exe, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return exe
}

func peSubsystem(t *testing.T, path string) uint16 {
	t.Helper()
	f, err := pe.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	header, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		t.Fatalf("%s: optional header %T, want 64-bit", path, f.OptionalHeader)
	}
	return header.Subsystem
}

func waitForLoggedURL(t *testing.T, logs string, exited <-chan struct{}, waitErr *error) (url, content string) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		select {
		case <-exited:
			t.Fatalf("GUI build exited early: %v; log:\n%s", *waitErr, content)
		default:
		}
		entries, _ := os.ReadDir(logs)
		if len(entries) == 1 {
			raw, _ := os.ReadFile(filepath.Join(logs, entries[0].Name()))
			content = string(raw)
			for _, line := range strings.Split(content, "\n") {
				if _, rest, ok := strings.Cut(line, "nRF Factory: "); ok {
					return strings.TrimSpace(rest), content
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("no URL in the run log under %s; entries %v, content:\n%s", logs, entries, content)
		}
	}
}

// A binary linked with only -H windowsgui must carry the GUI subsystem and act
// as the GUI build, which the -no-browser warning in its run log shows. It has
// no console to send Ctrl+C to, so the test ends it the way Task Manager would.
func TestGUIBuildServesWithoutAConsole(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the GUI binary; skipped with -short")
	}
	exe := buildGUIApp(t, t.TempDir())
	if got := peSubsystem(t, exe); got != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI {
		t.Fatalf("PE subsystem = %d, want %d (Windows GUI)", got, pe.IMAGE_SUBSYSTEM_WINDOWS_GUI)
	}

	stateDir := t.TempDir()
	tempDir := t.TempDir()
	cmd := exec.Command(exe, "-dev", "-no-browser", "-addr", "127.0.0.1:0")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(),
		"NRF_FACTORY_STATE_DIR="+stateDir,
		configDirEnv+"="+filepath.Join(tempDir, "config"),
		// A missing nrfutil keeps preflight from running any real tool.
		"NRFUTIL_PATH="+filepath.Join(tempDir, "no-such-nrfutil.exe"),
		"TMP="+tempDir,
		"TEMP="+tempDir,
	)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()
	// Registered after the TempDir calls so it runs first and the log and the
	// executable are no longer open when the directories are removed.
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			t.Error("GUI build still running 10s after the kill")
		}
	})

	url, content := waitForLoggedURL(t, filepath.Join(stateDir, "logs"), exited, &waitErr)
	if !strings.Contains(content, guiNoBrowserWarning) {
		t.Errorf("run log lacks the -no-browser warning %q:\n%s", guiNoBrowserWarning, content)
	}

	response, err := http.Get(url + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Errorf("GET /api/state = %d, want 200", response.StatusCode)
	}

	// The visible-window check stays in tier 3.
	attachedList := consoleProcessList()
	if len(attachedList) == 0 {
		t.Log("no console process list available; console attachment not compared")
	}
	for _, attached := range attachedList {
		if int(attached) == cmd.Process.Pid {
			t.Errorf("GUI build (pid %d) is attached to the test's console", cmd.Process.Pid)
		}
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("GUI build still running 10s after the kill")
	}
}
