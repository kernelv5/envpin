package app

import (
	"io"
	"os"

	"golang.org/x/term"
)

// isTerminal reports whether w is an interactive terminal. First-run credentials are
// printed only there, never into service-manager journals or redirected log files
// (they are always in the owner-only admin-token.txt).
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}
