//go:build !windows

package cli

import (
	"os/exec"
	"syscall"
)

// hideWindow is only needed on Windows.
func hideWindow(*exec.Cmd) {}

// detach lets cmd outlive this process and its terminal (new session, no controlling tty).
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
