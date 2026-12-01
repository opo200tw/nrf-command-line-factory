//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

const windowProbeEnv = "NRF_FACTORY_TEST_WINDOW_PROBE"

// TestHideConsoleWindowProbeHelper is not a test: started by the test below
// with windowProbeEnv set, it prints its console window handle and exits.
func TestHideConsoleWindowProbeHelper(t *testing.T) {
	if os.Getenv(windowProbeEnv) == "" {
		return
	}
	window, _, _ := procGetConsoleWindow.Call()
	fmt.Println(window)
	os.Exit(0)
}

func TestHideConsoleSetsNoWindowFlags(t *testing.T) {
	cmd := exec.Command("tool.exe")
	hideConsole(cmd)
	attr := cmd.SysProcAttr
	if attr == nil {
		t.Fatal("SysProcAttr is nil")
	}
	if attr.CreationFlags&createNoWindow == 0 {
		t.Errorf("CreationFlags = %#x, want CREATE_NO_WINDOW (%#x) set", attr.CreationFlags, createNoWindow)
	}
	if !attr.HideWindow {
		t.Error("HideWindow = false, want true")
	}
	if attr.CreationFlags&syscall.CREATE_NEW_PROCESS_GROUP != 0 {
		t.Errorf("CreationFlags = %#x, a probe needs no process group of its own", attr.CreationFlags)
	}
}

func probeChildConsoleWindow(t *testing.T, hide bool) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestHideConsoleWindowProbeHelper$")
	cmd.Env = append(os.Environ(), windowProbeEnv+"=1")
	if hide {
		hideConsole(cmd)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("probe (hide=%v): %v; output %q", hide, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestHideConsoleChildHasNoConsoleWindow(t *testing.T) {
	if control := probeChildConsoleWindow(t, false); control == "0" {
		t.Skip("a child started without hideConsole has no console window either; this environment cannot show the difference")
	}
	if got := probeChildConsoleWindow(t, true); got != "0" {
		t.Errorf("child console window handle = %q, want 0", got)
	}
}
