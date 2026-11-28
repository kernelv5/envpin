//go:build darwin

package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kernelv5/envpin/internal/secfile"
)

func passwordHint(p *Plan) string {
	return "Add an EnvironmentVariables dict with ENVPIN_MASTER_PASSWORD to the plist (it is then stored in clear text in that file: keep the file owner-only with chmod 600)."
}

// Preflight checks, before anything is loaded or created, that the install can proceed.
func Preflight(system, dryRun bool) error {
	if system {
		return errors.New("--system is only available on Linux; on macOS envpin installs a per-user launchd agent")
	}
	return nil
}

func install(o Options, p *Plan) error {
	if err := Preflight(o.System, o.DryRun); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("cannot determine the home directory: %w", err)
	}
	plistPath := LaunchdPlistPath(home)
	logDir := LaunchdLogDir(home)
	plist := RenderLaunchdPlist(p, home)

	fmt.Fprintf(o.Out, "launchd agent: %s\nLogs:          %s\n", plistPath, logDir)
	if o.DryRun {
		fmt.Fprintf(o.Out, "\nWould create the log directory %s (owner-only) and write:\n\n%s\n", logDir, plist)
		printDarwinNext(o, plistPath, logDir)
		return nil
	}
	// The server prints the first-run admin credentials to stdout, so the log
	// directory is owner-only.
	if err := secfile.MkdirAll(logDir); err != nil {
		return fmt.Errorf("create %s: %w", logDir, err)
	}
	//nolint:gosec // G301: LaunchAgents/LaunchDaemons directories are conventionally 0755 and hold no secrets
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(plistPath), err)
	}
	mode := os.FileMode(0o644)
	if p.UnlockMode == "password" {
		mode = 0o600
	}
	if err := os.WriteFile(plistPath, []byte(plist), mode); err != nil {
		return fmt.Errorf("write %s: %w", plistPath, err)
	}
	fmt.Fprintf(o.Out, "Wrote %s\n\n", plistPath)
	printDarwinNext(o, plistPath, logDir)
	return nil
}

func printDarwinNext(o Options, plistPath, logDir string) {
	verb := "'ep server install' runs the start command for you. The manual equivalents"
	if o.DryRun {
		verb = "A real install then starts the server. The manual equivalents"
	}
	target := "gui/$(id -u)/" + LaunchdLabel
	fmt.Fprintf(o.Out, "%s:\n", verb)
	fmt.Fprintf(o.Out, "  Start (and start at every login):  launchctl bootstrap gui/$(id -u) %s\n", shq(plistPath))
	fmt.Fprintf(o.Out, "  Check status:                      launchctl print %s\n", target)
	fmt.Fprintf(o.Out, "  View logs:                         tail -f %s %s\n", shq(filepath.Join(logDir, "envpin.err.log")), shq(filepath.Join(logDir, "envpin.out.log")))
	fmt.Fprintf(o.Out, "  Restart:                           launchctl kickstart -k %s\n", target)
	fmt.Fprintf(o.Out, "  Remove:                            launchctl bootout %s && rm %s\n", target, shq(plistPath))
	fmt.Fprintf(o.Out, "  If you re-install while it is loaded, run the bootout command first.\n")
	fmt.Fprintf(o.Out, "  First run: the admin token and web password are not logged; they are in <data dir>/admin-token.txt (owner-only; `ep server install` prints them when run in a terminal).\n")
}
