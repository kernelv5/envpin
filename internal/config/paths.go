// Package config loads the ep server configuration (default < file < env < flag)
// and the per-user client configuration.
package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func homeDir() string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		return "."
	}
	return h
}

// BaseDir is the per-user envpin directory: ~/.envpin on Linux/macOS,
// %APPDATA%\envpin on Windows.
func BaseDir() string {
	if runtime.GOOS == "windows" {
		appData := os.Getenv("APPDATA")
		if appData == "" {
			appData = filepath.Join(homeDir(), "AppData", "Roaming")
		}
		return filepath.Join(appData, "envpin")
	}
	return filepath.Join(homeDir(), ".envpin")
}

// DefaultServerPath is ENVPIN_CONFIG if set, else BaseDir()/envpin-server.yaml.
func DefaultServerPath() string {
	if p := os.Getenv("ENVPIN_CONFIG"); p != "" {
		return ExpandHome(p)
	}
	return filepath.Join(BaseDir(), "envpin-server.yaml")
}

// ExpandHome expands a leading "~" (alone, or followed by / or \) to the user's home directory.
func ExpandHome(p string) string {
	if p == "~" {
		return homeDir()
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(homeDir(), p[2:])
	}
	return p
}
