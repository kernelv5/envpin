//go:build !windows

package secfile

import "syscall"

func umaskSet(m int) int { return syscall.Umask(m) }
