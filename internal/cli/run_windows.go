//go:build windows

package cli

import (
	"os"
	"syscall"
)

const envCaseInsensitive = true

// childGroupMode: on Windows the child stays in envpin's console; Ctrl-C reaches it there.
func childGroupMode() (*syscall.SysProcAttr, bool) { return nil, false }

// signalsToCatch: envpin ignores Ctrl-C while the child runs so it can return the child's
// exit code (the console delivers it to the child itself).
func signalsToCatch(bool) []os.Signal { return []os.Signal{os.Interrupt} }

func forwardSignal(*os.Process, os.Signal, bool) {}
func exitCodeOf(st *os.ProcessState) int         { return st.ExitCode() }

// isArgTooLong: Windows has no per-variable limit that surfaces as a distinct error.
func isArgTooLong(error) bool { return false }
