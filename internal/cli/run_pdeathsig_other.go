//go:build !linux && !windows

package cli

import "syscall"

// setPdeathsig: only Linux has PR_SET_PDEATHSIG. On macOS a SIGKILLed envpin
// leaves the command running (it keeps its environment, and its output is then no longer
// redacted).
func setPdeathsig(*syscall.SysProcAttr) {}
