//go:build !windows

package main

import (
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// SIGHUP arrives when the terminal that started us is closed; it is left alone
// when already ignored, e.g. under nohup.
func shutdownSignals() []os.Signal {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) {
		signals = append(signals, syscall.SIGHUP)
	}
	return signals
}

func termDeadline(os.Signal) bool {
	return false
}

// Notify, not Ignore: writes to a closed pipe return EPIPE, and nrfutil keeps the default SIGPIPE.
func survivePipeClosedOutput() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
}

// isolateCommand puts the child in its own process group. A terminal Ctrl+C is
// delivered to the whole foreground group; without this nrfutil would receive
// it together with us and die mid-write, even though one Ctrl+C is supposed to
// wait for the flash to finish.
func isolateCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func hideConsole(*exec.Cmd) {}

// killExitedCommandTree kills what is left of the child's process group after
// the child itself has exited. The group id cannot be reused while any member
// is still alive, so this cannot hit an unrelated process.
func killExitedCommandTree(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// killCommandTree kills the child's whole process group, i.e. nrfutil and every
// process it started.
func killCommandTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}
