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

// shutdownSignals are the signals that start a normal stop. Go maps Ctrl+C and
// Ctrl+Break to os.Interrupt, and console close, logoff and shutdown to SIGTERM.
func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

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

// killCommandTree kills nrfutil and every process it started. taskkill /T walks
// the tree; a plain Process.Kill would end only the launcher.
func killCommandTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), taskkillTimeout)
	defer cancel()
	kill := exec.CommandContext(ctx, taskkillPath(), "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
	if err := kill.Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// taskkillPath prefers the system copy so a trimmed PATH cannot turn the tree
// kill into a launcher-only kill.
func taskkillPath() string {
	if root := os.Getenv("SystemRoot"); root != "" {
		return filepath.Join(root, "System32", "taskkill.exe")
	}
	return "taskkill"
}
