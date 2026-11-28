//go:build !windows

package service

import (
	"context"
	"errors"
	"io"
)

// RunFunc is the server body run under the Windows service control manager.
type RunFunc func(ctx context.Context, stdout, stderr io.Writer) error

// IsService is true only for processes started by the Windows service control manager.
func IsService() bool { return false }

// RunService is only available on Windows.
func RunService(name string, run RunFunc) error {
	return errors.New("running as a Windows service is only supported on Windows")
}
