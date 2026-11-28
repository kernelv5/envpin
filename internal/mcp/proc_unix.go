//go:build !windows

package mcp

import (
	"os/exec"
	"syscall"
)

// prepare puts the child in its own process group so a timeout can kill its
// descendants too.
func prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// afterStart returns a function that kills the child's whole process group, and a
// cleanup to call once the child has been waited for.
func afterStart(cmd *exec.Cmd) (kill func(), cleanup func()) {
	pid := cmd.Process.Pid
	kill = func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_ = cmd.Process.Kill()
	}
	return kill, func() {}
}
