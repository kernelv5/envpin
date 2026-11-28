package service

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/kernelv5/envpin/internal/config"
)

func preflightAuto(system, dryRun bool) error { return Preflight(system, dryRun) }

func installAuto(o Options) error { return Install(o) }

func registeredArgs() []string { return nil }

func plistPath() (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	return LaunchdPlistPath(home), true
}

func query() State {
	if p, ok := plistPath(); ok && fileExists(p) {
		return State{Installed: true, Kind: "launchd agent", Where: p}
	}
	return State{}
}

func launchctl(args ...string) error {
	out, err := exec.Command("launchctl", args...).CombinedOutput() //nolint:gosec // G204: fixed program; arguments are the user id, the label and the plist path
	if err != nil {
		msg := strings.TrimSpace(string(bytes.SplitN(bytes.TrimSpace(out), []byte("\n"), 2)[0]))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("launchctl %s: %s", strings.Join(args, " "), msg)
	}
	return nil
}

func guiDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func start(*config.Server) error {
	s := query()
	if !s.Installed {
		return ErrNotInstalled
	}
	// bootstrap loads and starts the agent; if it is already loaded, restart it instead.
	if err := launchctl("bootstrap", guiDomain(), s.Where); err != nil {
		if kerr := launchctl("kickstart", guiDomain()+"/"+LaunchdLabel); kerr != nil {
			return err
		}
	}
	return nil
}

func stop(*config.Server) error {
	if !query().Installed {
		return ErrNotInstalled
	}
	return launchctl("bootout", guiDomain()+"/"+LaunchdLabel)
}

func uninstall(*config.Server) error {
	s := query()
	if !s.Installed {
		return ErrNotInstalled
	}
	_ = launchctl("bootout", guiDomain()+"/"+LaunchdLabel)
	return os.Remove(s.Where)
}
