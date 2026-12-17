//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// ownSession starts the command as the leader of a session of its own, and returns what ends every program of that session: grade, what it
// started, and what they left running, as the end of the container does on the server. The same ends them when the command is stopped.
func ownSession(command *exec.Cmd) (end func()) {
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	end = func() {
		if command.Process == nil {
			return
		}
		session := command.Process.Pid
		_ = syscall.Kill(-session, syscall.SIGKILL) // grade's process group: all there is where the session cannot be read
		// A program may start another while they are ended.
		for range 20 {
			others := sessionMembers(session)
			if len(others) == 0 {
				return
			}
			for _, pid := range others {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	}
	command.Cancel = func() error {
		end()
		return nil
	}
	return end
}
