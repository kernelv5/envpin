//go:build linux

package cli

import (
	"runtime"
	"syscall"
)

// setPdeathsig makes the kernel SIGKILL the child when the thread that started it dies, so
// SIGKILLing envpin (e.g. `timeout -k`, an OOM kill) cannot leave the command running with
// the secrets in its environment. It reaches only the direct child: grandchildren it has
// started are not signalled by the kernel and may outlive it.
func setPdeathsig(attr *syscall.SysProcAttr) { attr.Pdeathsig = syscall.SIGKILL }

// lockChildThread pins the calling goroutine to its OS thread. Pdeathsig is tied to the
// thread that forked the child, not the process: if the Go runtime let that thread exit
// while the child still runs, the kernel would kill the child early. The caller keeps the
// thread locked from before Start until the child has been waited for.
func lockChildThread() (unlock func()) {
	runtime.LockOSThread()
	return runtime.UnlockOSThread
}
