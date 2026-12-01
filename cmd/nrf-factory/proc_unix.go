//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// isolateCommand puts the child in its own process group. A terminal Ctrl+C is
// delivered to the whole foreground group; without this nrfutil would receive
// it together with us and die mid-write, even though one Ctrl+C is supposed to
// wait for the flash to finish.
func isolateCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
