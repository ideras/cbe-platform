//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the command and what it starts in a process group of their own, which is ended whole when the command is stopped. It returns
// what ends the programs that the command left running, as the end of the container does on the server.
func ownGroup(command *exec.Cmd) (end func()) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	return func() {
		if command.Process != nil {
			_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
	}
}
