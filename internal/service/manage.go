package service

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/kernelv5/envpin/internal/config"
)

// State describes the auto-start registration of the server on this machine.
type State struct {
	Installed bool
	Kind      string // human-readable, e.g. "systemd user service"
	Where     string // unit file, plist or registry location
	System    bool   // machine-wide (needs root / Administrator to change)
}

// ErrNotInstalled is returned by Start, Stop and Uninstall when there is no registration.
var ErrNotInstalled = errors.New("the server is not installed; run: ep server install")

// PreflightAuto checks that InstallAuto can proceed. On Windows the default install is
// per user and needs no elevation; system selects the Windows service (elevated).
func PreflightAuto(system, dryRun bool) error { return preflightAuto(system, dryRun) }

// InstallAuto registers the server to start automatically: a systemd unit on Linux, a
// launchd agent on macOS, and on Windows a per-user sign-in entry (or, with System, the
// Windows service). It does not start the server; call Start.
func InstallAuto(o Options) error { return installAuto(o) }

// Query reports whether the server is registered to start automatically.
func Query() State { return query() }

// Start starts the registered server now (and enables it where the platform separates
// the two). cfg is the server configuration the registration uses.
func Start(cfg *config.Server) error { return start(cfg) }

// Stop stops the registered server.
func Stop(cfg *config.Server) error { return stop(cfg) }

// Uninstall stops the server and removes the registration. Data is not touched.
func Uninstall(cfg *config.Server) error { return uninstall(cfg) }

// RegisteredArgs returns the server flags stored in the registration (for example
// --config <path>), or nil when the platform's default locations apply.
func RegisteredArgs() []string {
	if a := registeredArgs(); len(a) > 0 {
		return a
	}
	return readInstalledArgs()
}

// installedArgsPath is a small file next to the default config file that records the
// flags of the installed server, so `ep server status` and friends find a server that
// was installed with --config. It holds paths only, nothing secret.
func installedArgsPath() string {
	return filepath.Join(filepath.Dir(config.DefaultServerPath()), "installed-server.json")
}

// RecordInstalledArgs stores the flags the registration for o runs the server with.
func RecordInstalledArgs(o Options) error {
	p, err := Prepare(o)
	if err != nil {
		return err
	}
	b, err := json.Marshal(p.Args()[1:])
	if err != nil {
		return err
	}
	path := installedArgsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644) //nolint:gosec // G306: paths only; must stay readable by the user after a sudo install
}

// ForgetInstalledArgs removes the record written by RecordInstalledArgs.
func ForgetInstalledArgs() { _ = os.Remove(installedArgsPath()) }

func readInstalledArgs() []string {
	b, err := os.ReadFile(installedArgsPath())
	if err != nil {
		return nil
	}
	var args []string
	if json.Unmarshal(b, &args) != nil {
		return nil
	}
	return args
}
