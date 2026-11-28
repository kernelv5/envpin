//go:build !linux && !darwin && !windows

package service

import (
	"fmt"
	"runtime"
)

func passwordHint(p *Plan) string { return "" }

// Preflight reports that this OS is unsupported.
func Preflight(system, dryRun bool) error {
	return fmt.Errorf("service installation is not supported on %s (supported: linux, darwin, windows)", runtime.GOOS)
}

func install(o Options, p *Plan) error {
	return fmt.Errorf("service installation is not supported on %s (supported: linux, darwin, windows)", runtime.GOOS)
}
