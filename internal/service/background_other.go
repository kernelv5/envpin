//go:build !windows

package service

import (
	"errors"
	"os"
)

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// BackgroundCommand is the hidden `ep server background` subcommand (Windows only).
const BackgroundCommand = "background"

// StartBackground is only used on Windows, where there is no per-user service manager.
func StartBackground(exe string, flags []string, dataDir string) error {
	return errors.New("background start is only used on Windows; use the service manager")
}
