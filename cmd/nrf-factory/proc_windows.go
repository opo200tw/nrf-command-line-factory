//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// createNoWindow is the CREATE_NO_WINDOW process creation flag: the child gets
// its own hidden console instead of sharing ours.
const createNoWindow = 0x08000000

// taskkillTimeout bounds the tree kill so a stuck taskkill cannot hold up a
// forced stop.
const taskkillTimeout = 5 * time.Second

// Go maps Ctrl+C and Ctrl+Break to os.Interrupt, and console close, logoff and
// shutdown to SIGTERM.
func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

// Go delivers a console close as SIGTERM; Windows ends the process
// consoleCloseDeadline later.
func termDeadline(s os.Signal) bool {
	return s == syscall.SIGTERM
}

func survivePipeClosedOutput() {}

// isolateCommand keeps console events away from the child. Ctrl+C and closing
// the console window are delivered to every process attached to that console;
// with its own hidden console nrfutil no longer receives ours and is not
// killed mid-write when the operator closes the window.
func isolateCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | createNoWindow,
		HideWindow:    true,
	}
}

// hideConsole keeps a console tool from opening a visible console window when
// our own process has none, as in a GUI build.
func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
}

// killCommandTree kills nrfutil and every process it started. taskkill /T walks
// the tree; a plain Process.Kill would end only the launcher.
func killCommandTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), taskkillTimeout)
	defer cancel()
	kill := exec.CommandContext(ctx, taskkillPath(), "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	hideConsole(kill)
	if err := kill.Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// killExitedCommandTree does nothing on Windows: once the child has exited its
// PID may already belong to an unrelated process, and taskkill /T would walk
// that process's tree instead.
func killExitedCommandTree(*exec.Cmd) {}

// taskkillPath prefers the system copy so a trimmed PATH cannot turn the tree
// kill into a launcher-only kill.
func taskkillPath() string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return filepath.Join(root, "System32", "taskkill.exe")
	}
	return "taskkill"
}
