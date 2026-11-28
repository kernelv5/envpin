//go:build !windows

package cli

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const envCaseInsensitive = false

// Signal handling. While the child runs, envpin catches SIGINT, SIGTERM, SIGHUP and
// SIGQUIT so it stays alive to return the child's exit code, and forwards them. It runs the
// child in one of two modes, chosen at start:
//
// With a terminal (an interactive shell): the child stays in envpin's process group, so
// terminal job control works as for any command. A terminal Ctrl-C is delivered by the
// kernel to the whole foreground group, i.e. to envpin and the child, so the child already
// has it and forwarding would deliver a second one (npm, pytest, docker compose treat a
// second Ctrl-C as "force quit" and skip their cleanup). os/signal cannot tell who sent a
// signal, so for SIGINT envpin asks the terminal (shouldForwardSIGINT): in the foreground
// group -> not forwarded; in a background group -> forwarded. SIGTERM, SIGHUP and SIGQUIT
// are forwarded to the child unconditionally, so `kill <envpin pid>` from another shell
// stops the command instead of orphaning it. Limits: a signal sent to the whole foreground
// group (terminal hangup, Ctrl-\ for SIGQUIT, `kill -HUP -- -<pgid>`) reaches the child
// twice, once directly and once forwarded; and `kill -INT <envpin pid>` from another shell
// is not forwarded in this mode.
//
// Without a terminal (an agent harness, systemd, cron, `setsid`): nothing delivers signals
// to the child but envpin, and a group-wide `kill -INT -- -<pgid>` would reach the child
// directly as well as envpin. So the child is started in its OWN process group (Setpgid),
// and envpin forwards all four signals to that whole group (negative pid): the command
// tree stops, and the child gets exactly one signal whether the sender used `kill <pid>` or
// `kill -- -<pgid>`. No terminal means no job control or terminal reads that a separate
// group could break.
//
// If envpin itself is SIGKILLed it cannot forward anything. On Linux both modes set
// Pdeathsig=SIGKILL so the kernel then kills the direct child (see lockChildThread for the
// thread it requires); grandchildren are not covered. On macOS there is no Pdeathsig, so a
// SIGKILLed envpin leaves the command running.
func childGroupMode() (attr *syscall.SysProcAttr, ownGroup bool) {
	attr = &syscall.SysProcAttr{}
	setPdeathsig(attr)
	if _, ok := terminalForegroundPgrp(); ok {
		return attr, false
	}
	attr.Setpgid = true
	return attr, true
}

// signalsToCatch lists the signals envpin intercepts while the child runs.
func signalsToCatch(bool) []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}
}

func forwardSignal(p *os.Process, sig os.Signal, ownGroup bool) {
	if p == nil {
		return
	}
	s, ok := sig.(syscall.Signal)
	if !ok {
		return
	}
	if ownGroup {
		_ = syscall.Kill(-p.Pid, s) // the child is its group's leader: pgid == pid
		return
	}
	if sig == os.Interrupt {
		fg, haveTTY := terminalForegroundPgrp()
		if !shouldForwardSIGINT(fg, haveTTY, syscall.Getpgrp()) {
			return
		}
	}
	_ = p.Signal(sig)
}

// shouldForwardSIGINT is the SIGINT decision in terminal mode: forward unless envpin is in
// the foreground process group (fgPgrp) of the terminal (ownPgrp == fgPgrp), where the
// terminal already signalled the child.
func shouldForwardSIGINT(fgPgrp int, haveTTY bool, ownPgrp int) bool {
	return !haveTTY || fgPgrp != ownPgrp
}

// terminalForegroundPgrp returns the foreground process group of the terminal envpin is
// attached to: the controlling terminal (/dev/tty), else a terminal on stdin/stdout/stderr.
// ok is false when there is none.
func terminalForegroundPgrp() (pgrp int, ok bool) {
	// The ioctl alone is not proof of a terminal: on macOS it reports success on /dev/null
	// (with group 0), so the descriptor must also be a terminal and the group a real one.
	if f, err := os.OpenFile("/dev/tty", os.O_RDONLY|syscall.O_NOCTTY, 0); err == nil {
		defer f.Close()
		if pg, ok := foregroundPgrpOf(int(f.Fd())); ok {
			return pg, true
		}
	}
	for _, fd := range []int{0, 1, 2} {
		if pg, ok := foregroundPgrpOf(fd); ok {
			return pg, true
		}
	}
	return 0, false
}

func foregroundPgrpOf(fd int) (pgrp int, ok bool) {
	if !term.IsTerminal(fd) {
		return 0, false
	}
	pg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	if err != nil || pg <= 0 {
		return 0, false
	}
	return pg, true
}

// exitCodeOf is the child's exit status, or 128+signal when a signal killed it.
func exitCodeOf(st *os.ProcessState) int {
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return st.ExitCode()
}

// isArgTooLong reports E2BIG from exec: the environment or arguments exceed the kernel limits.
func isArgTooLong(err error) bool { return errors.Is(err, syscall.E2BIG) }
