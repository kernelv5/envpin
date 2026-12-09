// Package cli implements the envpin command line.
//
// Each command group lives in its own file and registers itself from init()
// with register(newXxxCmd), so root.go never needs editing.
package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/kernelv5/envpin/internal/version"
	"github.com/spf13/cobra"
)

// Global flags shared by every command.
type globalFlags struct {
	JSON      bool
	Workspace string
	Verbose   bool
}

var global globalFlags

var registry []func() *cobra.Command

// register adds a top-level command constructor. Call it from init().
func register(fn func() *cobra.Command) { registry = append(registry, fn) }

// exitError carries a specific process exit code (e.g. from `ep run`).
type exitError struct{ code int }

func (e *exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// NewRootCmd builds the full command tree.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "ep",
		Short:         "Your local vault for env vars, AI agent credentials and private notes",
		Long:          "envpin is a self-hosted secrets service: one encrypted store that loads credentials\ninto terminals, hands them to AI agents safely, and keeps personal notes.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().BoolVar(&global.JSON, "json", false, "machine-readable JSON output")
	root.PersistentFlags().StringVarP(&global.Workspace, "workspace", "w", "", "workspace to use for this call (overrides the selected one)")
	root.PersistentFlags().BoolVar(&global.Verbose, "verbose", false, "more detail (never prints secret values)")
	root.CompletionOptions.HiddenDefaultCmd = true
	// `ep --version` prints this program's version only; `ep show version` also asks the server.
	root.Version = version.Version
	root.SetVersionTemplate("envpin {{.Version}} (" + runtime.GOOS + "/" + runtime.GOARCH + ")\n")
	for _, fn := range registry {
		root.AddCommand(fn())
	}
	return root
}

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	global = globalFlags{}
	cleanupOldBinary()
	root := NewRootCmd()
	if err := root.Execute(); err != nil {
		var ee *exitError
		if errors.As(err, &ee) {
			return ee.code
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}
