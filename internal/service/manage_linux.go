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

func query() State {
	if p, err := userUnitPath(); err == nil && fileExists(p) {
		return State{Installed: true, Kind: "systemd user service", Where: p}
	}
	if fileExists(systemUnitPath) {
		return State{Installed: true, Kind: "systemd system service", Where: systemUnitPath, System: true}
	}
	return State{}
}

// systemctl runs one systemctl command for the user or the system manager.
func systemctl(system bool, args ...string) error {
	if !system {
		args = append([]string{"--user"}, args...)
	}
	out, err := exec.Command("systemctl", args...).CombinedOutput() //nolint:gosec // G204: fixed program, arguments are constants and the unit name
	if err != nil {
		msg := strings.TrimSpace(string(bytes.SplitN(bytes.TrimSpace(out), []byte("\n"), 2)[0]))
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("systemctl %s: %s", strings.Join(args, " "), msg)
	}
	return nil
}

func start(*config.Server) error {
	s := query()
	if !s.Installed {
		return ErrNotInstalled
	}
	if err := systemctl(s.System, "daemon-reload"); err != nil {
		return fmt.Errorf("%w (is systemd running here? without it, run the server with: ep server run)", err)
	}
	return systemctl(s.System, "enable", "--now", Name)
}

func stop(*config.Server) error {
	s := query()
	if !s.Installed {
		return ErrNotInstalled
	}
	return systemctl(s.System, "stop", Name)
}

func uninstall(*config.Server) error {
	s := query()
	if !s.Installed {
		return ErrNotInstalled
	}
	_ = systemctl(s.System, "disable", "--now", Name)
	if err := os.Remove(s.Where); err != nil {
		return err
	}
	_ = systemctl(s.System, "daemon-reload")
	return nil
}
